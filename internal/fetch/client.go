package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// defaultUserAgent is the User-Agent of a Client whose caller gave none.
	defaultUserAgent = "spork"

	// maxRedirects is the number of redirects that one request follows.
	maxRedirects = 10

	// stallTimeout is how long a download waits for the next bytes of a body
	// before it ends the attempt and tries again.
	stallTimeout = 60 * time.Second

	// syncEvery is how often a download flushes the part file to the disk,
	// records how far it got, and measures the free space again.
	syncEvery = 5 * time.Second

	// defaultSpaceMargin is the free space that must remain after a
	// download or an extraction when the caller names no other margin. The
	// system and the programs of the user write to the same disk, while
	// the file arrives and after it.
	defaultSpaceMargin = 2 << 30

	// defaultReadTimeout is the time limit for an answer that is read into
	// memory when the caller names no other limit.
	defaultReadTimeout = 60 * time.Second
)

// Options holds what a Client takes from its caller. Every field has a
// default, so the zero value works.
type Options struct {
	// HTTPClient gives the transport that sends the requests, and with its
	// Timeout field the time limit of one request with its body. The
	// default reads the proxy settings from the environment (HTTPS_PROXY,
	// HTTP_PROXY, NO_PROXY). It has timeouts for the connection, the TLS
	// handshake and the answer headers, and no time limit for a request,
	// because a download is long.
	//
	// The package uses nothing else of the client. It sends no cookies, so
	// it does not use the Jar. It follows redirects under its own rules,
	// so it does not use CheckRedirect: see Download.
	HTTPClient *http.Client

	// UserAgent is the User-Agent header of every request. The caller gives
	// "spork/<version>". It must hold nothing about the machine or the user.
	// The default is "spork".
	UserAgent string

	// Logger gets the log records of the package. The default drops them.
	Logger *slog.Logger

	// Now is the clock. Tests replace it. The default is time.Now.
	Now func() time.Time

	// Sleep waits for d, or until ctx ends, and then returns the error of
	// ctx. Tests replace it. The default uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error

	// CacheDir is the folder for the answers of release feeds. When it is
	// empty, no answer is kept.
	CacheDir string

	// Offline stops the requests for release feeds: Releases answers from
	// the cache. It does not stop Download, which runs only when the user
	// asks for a file.
	Offline bool

	// FreeSpace returns the number of free bytes in a folder that exists.
	// Download and ExtractZip ask it before they write, and Download asks
	// again while it writes. The default asks Windows. On a system where
	// the default has no answer, and whenever the function returns an
	// error, the check is skipped.
	FreeSpace func(dir string) (uint64, error)

	// SpaceMargin is the number of free bytes that must remain in the
	// folder after a download or an extraction. Zero means 2 GB as Windows
	// counts (2^31 bytes).
	SpaceMargin uint64

	// ReadTimeout is the time limit for an answer that is read into
	// memory, from the request to the last byte: a release feed, and the
	// file of Bytes. Such an answer is small, so a server that takes
	// longer holds the caller up for nothing. Zero means 60 seconds.
	ReadTimeout time.Duration
}

// Client downloads files and reads release feeds. A Client is safe for use
// by several goroutines.
type Client struct {
	transport http.RoundTripper
	timeout   time.Duration
	userAgent string
	log       *slog.Logger
	now       func() time.Time
	sleep     func(ctx context.Context, d time.Duration) error
	cacheDir  string
	offline   bool

	freeSpace   func(dir string) (uint64, error)
	spaceMargin uint64
	readTimeout time.Duration

	// Tests replace these three.
	jitter       func() float64
	stallTimeout time.Duration
	syncEvery    time.Duration

	// readSide reads the side file of a download. Tests replace it.
	readSide func(path string, v any) error

	// plainHTTP lets a request go to a loopback IP address over http. No
	// option sets it: only the tests of the package do, because their
	// servers have no certificate.
	plainHTTP bool

	mu     sync.Mutex
	active map[string]struct{}
}

// New returns a Client with the given options.
func New(opts Options) *Client {
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = defaultHTTPClient()
	}
	transport := httpClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	c := &Client{
		transport:    transport,
		timeout:      httpClient.Timeout,
		userAgent:    opts.UserAgent,
		log:          opts.Logger,
		now:          opts.Now,
		sleep:        opts.Sleep,
		cacheDir:     opts.CacheDir,
		offline:      opts.Offline,
		freeSpace:    opts.FreeSpace,
		spaceMargin:  opts.SpaceMargin,
		readTimeout:  opts.ReadTimeout,
		jitter:       rand.Float64,
		stallTimeout: stallTimeout,
		syncEvery:    syncEvery,
		readSide:     store.ReadJSON,
		active:       make(map[string]struct{}),
	}
	if c.userAgent == "" {
		c.userAgent = defaultUserAgent
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
	if c.freeSpace == nil {
		c.freeSpace = systemFreeSpace
	}
	if c.spaceMargin == 0 {
		c.spaceMargin = defaultSpaceMargin
	}
	if c.readTimeout <= 0 {
		c.readTimeout = defaultReadTimeout
	}
	return c
}

// systemFreeSpace returns the free bytes of the volume that holds dir, for
// the user of this process.
func systemFreeSpace(dir string) (uint64, error) {
	space, err := winsys.DiskFreeSpace(dir)
	if err != nil {
		return 0, err
	}
	return space.FreeBytes, nil
}

// checkSpace fails with a *NoSpaceError when dir has less free space than
// need bytes and the margin of the Client. A folder that cannot be measured
// passes: the check is a courtesy, and a full disk still ends the write
// with an error. measured is false then.
func (c *Client) checkSpace(dir string, need uint64) (measured bool, err error) {
	free, err := c.freeSpace(dir)
	if err != nil {
		if !errors.Is(err, winsys.ErrUnsupported) {
			c.log.Warn("fetch: the free space cannot be measured", "error", err)
		}
		return false, nil
	}
	if need += c.spaceMargin; free < need {
		return true, &NoSpaceError{Dir: dir, Need: need, Free: free}
	}
	return true, nil
}

// defaultHTTPClient returns the client of a Client whose caller gave none.
func defaultHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   4,
		},
	}
}

// sleepContext waits for d or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// parseURL reads an address that a caller gave and checks it against the
// address rules.
func (c *Client) parseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// The error of url.Parse quotes the whole address, and the query
		// string of an address can hold a secret.
		return nil, errors.New("the address is not a valid URL")
	}
	if err := c.checkURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

// checkURL applies the address rules to the first address of a request and
// to the target of every redirect: https only, and no user name. A feed or
// a redirect names the address, so plain http to this machine would let a
// publisher point a request at a local service of the user.
func (c *Client) checkURL(u *url.URL) error {
	switch {
	case u.User != nil:
		return fmt.Errorf("%w: %s holds a user name; pass a credential as a header", ErrInsecureURL, redact(u))
	case u.Opaque != "" || u.Hostname() == "":
		return fmt.Errorf("%w: the address names no host", ErrInsecureURL)
	case u.Scheme == "https":
		return nil
	case c.plainHTTP && u.Scheme == "http" && isLoopback(u.Hostname()):
		return nil
	default:
		return fmt.Errorf("%w: %s does not use https", ErrInsecureURL, redact(u))
	}
}

// isLoopback reports whether host is a loopback IP address. A name such as
// "localhost" does not count: what it means depends on the resolver.
func isLoopback(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// redact returns u without its user name, its query string and its fragment.
// Each of them can hold a secret, so no error and no log record of the
// package holds them.
func redact(u *url.URL) string {
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}
	return clean.String()
}

// origin returns the scheme, the host name and the port of u in one form,
// so that two addresses of the same server give the same text.
func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// get sends a GET request for first and follows redirects. It returns the
// first answer that is not a redirect, whatever its status. The caller
// closes the body.
//
// own holds the headers of the package and goes to every hop. secret holds
// the headers of the caller, which can carry a token. They go only to hops
// that have the scheme, the host and the port of first, and no longer after
// one hop left that server.
//
// The requests go to the transport, not through an http.Client, so that
// each one holds exactly the headers that are set here. An http.Client
// drops only the Authorization and cookie headers on a redirect, compares
// host names without their ports, adds a Referer header that holds the
// first address with its query string, and reads the Location header
// before any rule of its caller: its error for a Location that it cannot
// read quotes the whole header.
func (c *Client) get(ctx context.Context, first *url.URL, own, secret http.Header) (resp *http.Response, err error) {
	// The time limit covers the request with its redirects and its body,
	// as the Timeout of an http.Client does.
	reqCtx, cancel := ctx, context.CancelFunc(func() {})
	if c.timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, c.timeout)
	}
	defer func() {
		if err != nil {
			cancel()
			return
		}
		resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	}()

	u := first
	home := true
	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("build the request for %s: the address is not valid", redact(u))
		}
		if home {
			for name, values := range secret {
				req.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), values...)
			}
		}
		for name, values := range own {
			req.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), values...)
		}
		req.Header.Set("User-Agent", c.userAgent)

		resp, err := c.transport.RoundTrip(req)
		if err != nil {
			return nil, requestError(ctx, u, err)
		}
		if resp.Body == nil {
			resp.Body = http.NoBody
		}
		if !isRedirect(resp.StatusCode) {
			return resp, nil
		}

		location := resp.Header.Get("Location")
		// Read a little of the body so that the connection can be used again.
		_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
		resp.Body.Close()
		if location == "" {
			return nil, &HTTPError{URL: redact(u), StatusCode: resp.StatusCode}
		}
		if hop == maxRedirects {
			return nil, fmt.Errorf("%s: stopped after %d redirects", redact(first), maxRedirects)
		}
		next, err := u.Parse(location)
		if err != nil {
			// The error of the parser quotes the address, and the query
			// string of a redirect can hold a secret of the server.
			return nil, fmt.Errorf("%s redirects to an address that is not a valid URL", redact(u))
		}
		if err := c.checkURL(next); err != nil {
			return nil, fmt.Errorf("redirect from %s: %w", redact(u), err)
		}
		if u.Scheme == "https" && next.Scheme != "https" {
			return nil, fmt.Errorf("%w: %s redirects from https to %s", ErrInsecureURL, redact(u), redact(next))
		}
		if origin(next) != origin(first) {
			home = false
		}
		c.log.Debug("fetch: redirect", "from", redact(u), "to", redact(next), "status", resp.StatusCode)
		u = next
	}
}

// cancelBody releases the context of a request when its body is closed.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

// Close closes the body and then ends the context of its request.
func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// isRedirect reports whether status is a redirect that a GET follows.
func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// requestError turns the error of a request that got no answer into the
// error of the package. A second try can succeed, unless the context of the
// caller ended or the certificate of the server was refused.
func requestError(ctx context.Context, u *url.URL, err error) error {
	// A transport that is an http.Client inside wraps the cause with the
	// whole address. Keep the cause and name the address without its query
	// string.
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	err = fmt.Errorf("GET %s: %w", redact(u), err)

	var certificate *tls.CertificateVerificationError
	if ctx.Err() != nil || errors.As(err, &certificate) {
		return err
	}
	return &transientError{err: err}
}
