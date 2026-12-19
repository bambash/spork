package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"
)

// testUserAgent is the User-Agent of every test client.
const testUserAgent = "spork/0.0.0-test"

// fakeClock is a clock that moves only when a test moves it, when the code
// under test sleeps, and by step on every reading.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	step   time.Duration
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)}
}

// Now reads the clock and moves it by the step.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(c.step)
	return c.now
}

// Sleep records the wait and moves the clock. It does not wait.
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

// Advance moves the clock, as time does between two calls.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// SetStep sets how far the clock moves on every reading.
func (c *fakeClock) SetStep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.step = d
}

// Slept returns the waits so far.
func (c *fakeClock) Slept() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

// syncBuffer is a buffer that several goroutines can write to.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testEnv is a Client for a test, with the fakes it runs on.
type testEnv struct {
	client *Client
	clock  *fakeClock
	// logs holds every log record of the client, down to the debug level.
	logs *syncBuffer
	// transport counts the answers and lets a test change them.
	transport *hookTransport
}

// testMaxSize is the size limit of a test request that is not about sizes.
// It is larger than every body that a test server sends.
const testMaxSize = 64 << 20

// plentyOfSpace is the free space of a test that is not about free space.
// A test must not depend on the disk that it runs on.
func plentyOfSpace(string) (uint64, error) { return 1 << 50, nil }

// fakeDisk answers the free-space question of a Client.
type fakeDisk struct {
	mu   sync.Mutex
	dirs []string
	// free gets the number of the question, from 1.
	free func(call int) (uint64, error)
}

// FreeSpace is the function for Options.
func (d *fakeDisk) FreeSpace(dir string) (uint64, error) {
	d.mu.Lock()
	d.dirs = append(d.dirs, dir)
	call, free := len(d.dirs), d.free
	d.mu.Unlock()
	return free(call)
}

// asked returns the folders that were measured, in order.
func (d *fakeDisk) asked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.dirs...)
}

// diskWith returns a disk that always has the same free space.
func diskWith(free uint64) *fakeDisk {
	return &fakeDisk{free: func(int) (uint64, error) { return free, nil }}
}

// onDisk gives a test Client a disk and the margin that must stay free.
func onDisk(d *fakeDisk, margin uint64) func(*Options) {
	return func(o *Options) {
		o.FreeSpace = d.FreeSpace
		o.SpaceMargin = margin
	}
}

// slowBody passes a body on in pieces of at most chunk bytes, so that a
// test sees one write for each piece.
func slowBody(resp *http.Response, chunk int) {
	resp.Body = &cutBody{ReadCloser: resp.Body, left: math.MaxInt64, chunk: chunk}
}

// allowPlainHTTP lets a Client send requests to the test servers, which
// have loopback addresses and no certificates. Product code cannot do this:
// no option sets the field.
func allowPlainHTTP(c *Client) *Client {
	c.plainHTTP = true
	return c
}

// extractZip unpacks an archive with a Client that finds plenty of free
// space.
func extractZip(ctx context.Context, zipPath, destDir string, limits Limits) error {
	return New(Options{FreeSpace: plentyOfSpace}).ExtractZip(ctx, zipPath, destDir, limits)
}

// newTestEnv returns a Client that can reach loopback addresses only, over
// plain http too. It uses no proxy, a fake clock, no random part in its
// waits, and a disk with plenty of free space.
func newTestEnv(t *testing.T, change ...func(*Options)) *testEnv {
	t.Helper()
	env := &testEnv{
		clock:     newFakeClock(),
		logs:      &syncBuffer{},
		transport: &hookTransport{base: loopbackTransport(t)},
	}
	opts := Options{
		HTTPClient: &http.Client{Transport: env.transport},
		UserAgent:  testUserAgent,
		Logger:     slog.New(slog.NewTextHandler(env.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:        env.clock.Now,
		Sleep:      env.clock.Sleep,
		FreeSpace:  plentyOfSpace,
	}
	for _, f := range change {
		f(&opts)
	}
	env.client = allowPlainHTTP(New(opts))
	env.client.jitter = func() float64 { return 0 }
	return env
}

// loopbackTransport returns a transport that fails the test when a request
// leaves the machine. It trusts the given certificates of test servers.
func loopbackTransport(t *testing.T, certs ...*x509.Certificate) *http.Transport {
	t.Helper()
	roots := x509.NewCertPool()
	for _, cert := range certs {
		roots.AddCert(cert)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		// No proxy: a proxy of the environment must not see a test request.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if addr, err := netip.ParseAddr(host); err != nil || !addr.IsLoopback() {
				t.Errorf("a test tried to reach %s", address)
				return nil, errors.New("a test reaches loopback addresses only")
			}
			return dialer.DialContext(ctx, network, address)
		},
		TLSClientConfig:       &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}
	t.Cleanup(transport.CloseIdleConnections)
	return transport
}

// hookTransport passes requests to base. A test can look at each answer
// and change it before the client sees it.
type hookTransport struct {
	base http.RoundTripper

	mu   sync.Mutex
	seen int
	// hook gets the number of the answer, from 1.
	hook func(n int, resp *http.Response)
}

// onAnswer sets the hook.
func (h *hookTransport) onAnswer(hook func(n int, resp *http.Response)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hook = hook
}

func (h *hookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := h.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.seen++
	n, hook := h.seen, h.hook
	h.mu.Unlock()
	if hook != nil {
		hook(n, resp)
	}
	return resp, nil
}

// roundTripFunc is a transport made of one function, for a test that needs
// no server.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// errCut is the error of a body that a test cut.
var errCut = errors.New("the test cut the connection")

// cutBody ends a body with an error after a number of bytes.
type cutBody struct {
	io.ReadCloser
	// left is the number of bytes that still pass.
	left int64
	// chunk is the most that one Read returns, or 0 for no limit.
	chunk int
	// then runs once, when the cut happens.
	then func()
}

func (b *cutBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		if b.then != nil {
			b.then()
			b.then = nil
		}
		return 0, errCut
	}
	if b.chunk > 0 && len(p) > b.chunk {
		p = p[:b.chunk]
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := io.ReadFull(b.ReadCloser, p)
	b.left -= int64(n)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// cutAfter makes the body of resp fail after n bytes.
func cutAfter(resp *http.Response, n int64, then func()) {
	resp.Body = &cutBody{ReadCloser: resp.Body, left: n, then: then}
}

// seenRequest is what a test server keeps of a request.
type seenRequest struct {
	Path   string
	Query  string
	Host   string
	Header http.Header
}

// fileServer serves one file the way a release host does: with ranges, an
// entity tag and a date of the last change. A test can change every part
// between two requests.
type fileServer struct {
	*httptest.Server

	mu       sync.Mutex
	data     []byte
	etag     string    // with its quotes; empty for none
	modTime  time.Time // zero for no Last-Modified header
	noRanges bool      // answer every request with the whole file
	requests []seenRequest
	// before, when set, runs for each request, with its number from 1. It
	// returns true when it wrote the answer itself.
	before func(w http.ResponseWriter, r *http.Request, n int) bool
}

func newFileServer(t *testing.T, data []byte, etag string) *fileServer {
	t.Helper()
	s := &fileServer{data: data, etag: etag}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return s
}

func (s *fileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, seenRequest{
		Path:   r.URL.Path,
		Query:  r.URL.RawQuery,
		Host:   r.Host,
		Header: r.Header.Clone(),
	})
	n := len(s.requests)
	data, etag, modTime, noRanges, before := s.data, s.etag, s.modTime, s.noRanges, s.before
	s.mu.Unlock()

	if before != nil && before(w, r, n) {
		return
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if noRanges {
		r.Header.Del("Range")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", modTime, bytes.NewReader(data))
}

// set replaces the file, as a publisher does who uploads a new version.
func (s *fileServer) set(data []byte, etag string) {
	s.change(func(s *fileServer) { s.data, s.etag = data, etag })
}

// setBefore sets the function that runs before the file is served.
func (s *fileServer) setBefore(before func(w http.ResponseWriter, r *http.Request, n int) bool) {
	s.change(func(s *fileServer) { s.before = before })
}

// change runs f while no request reads the fields of the server. A test
// changes the server through it, because the server runs in other
// goroutines from the moment it exists.
func (s *fileServer) change(f func(s *fileServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// seen returns the requests so far.
func (s *fileServer) seen() []seenRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seenRequest(nil), s.requests...)
}

// testData returns n bytes that no compression can shrink and that differ
// for each seed.
func testData(n int, seed uint64) []byte {
	source := rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8), 0x5a})
	data := make([]byte, n)
	_, _ = source.Read(data)
	return data
}

// sumOf returns the SHA-256 of data as hexadecimal text.
func sumOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// mustNotExist fails the test when path exists.
func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err == nil {
		t.Errorf("%s exists, and it must not", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s: %v", path, err)
	}
}

// mustHold fails the test when the file at path does not hold want.
func mustHold(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s holds %d bytes with the SHA-256 %s, want %d bytes with %s",
			path, len(got), sumOf(got), len(want), sumOf(want))
	}
}
