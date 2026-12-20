package fetch

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// recorder is a test server that keeps the requests it gets and answers
// with its handler.
type recorder struct {
	*httptest.Server

	mu       sync.Mutex
	requests []seenRequest
}

func newRecorder(t *testing.T, tls bool, handler http.HandlerFunc) *recorder {
	t.Helper()
	rec := &recorder{}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.requests = append(rec.requests, seenRequest{
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Host:   r.Host,
			Header: r.Header.Clone(),
		})
		rec.mu.Unlock()
		handler(w, r)
	})
	if tls {
		rec.Server = httptest.NewTLSServer(wrapped)
	} else {
		rec.Server = httptest.NewServer(wrapped)
	}
	t.Cleanup(rec.Close)
	return rec
}

func (r *recorder) seen() []seenRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]seenRequest(nil), r.requests...)
}

// serveBytes answers every request with data.
func serveBytes(data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(data)
	}
}

// redirectTo answers every request with a redirect to target.
func redirectTo(target func() string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target())
		w.WriteHeader(status)
	}
}

// callerHeaders are headers as a caller sends them with a token.
func callerHeaders() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer header-secret-77aa")
	h.Set("X-Pear-Key", "header-secret-91bc")
	h.Set("Cookie", "session=header-secret-c00c")
	return h
}

// The token of the caller is for the server of the first address. A
// redirect must not carry it to another server. The two test servers have
// the same IP address and differ in the port only, which the Go client
// counts as the same host.
func TestCallerHeadersDoNotFollowARedirectToAnotherHost(t *testing.T) {
	data := testData(10_000, 50)
	for _, status := range []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			storage := newRecorder(t, false, serveBytes(data))
			front := newRecorder(t, false, redirectTo(func() string {
				return storage.URL + "/blob/pear.gguf?signature=query-secret-of-the-server"
			}, status))
			env := newTestEnv(t)
			dest := filepath.Join(t.TempDir(), "pear.gguf")

			_, err := env.client.Download(context.Background(), DownloadRequest{
				URL:        front.URL + "/pear.gguf?token=query-secret-4d2e",
				Dest:       dest,
				Header:     callerHeaders(),
				MaxSize:    testMaxSize,
				Unverified: true,
			})
			if err != nil {
				t.Fatalf("Download: %v", err)
			}
			mustHold(t, dest, data)

			first := front.seen()
			if len(first) != 1 {
				t.Fatalf("the first server saw %d requests, want 1", len(first))
			}
			for name, values := range callerHeaders() {
				if !reflect.DeepEqual(first[0].Header[name], values) {
					t.Errorf("the first server got %s = %q, want %q", name, first[0].Header[name], values)
				}
			}

			second := storage.seen()
			if len(second) != 1 {
				t.Fatalf("the second server saw %d requests, want 1", len(second))
			}
			// The second server gets the headers of the package and no
			// other: no header of the caller, and no Referer, which would
			// hold the first address with its query string.
			want := http.Header{"User-Agent": {testUserAgent}, "Accept-Encoding": {"identity"}}
			if !reflect.DeepEqual(second[0].Header, want) {
				t.Errorf("the second server got the headers %v, want %v", second[0].Header, want)
			}
			if second[0].Path != "/blob/pear.gguf" || second[0].Query != "signature=query-secret-of-the-server" {
				t.Errorf("the second server got %s?%s", second[0].Path, second[0].Query)
			}
		})
	}
}

func TestCallerHeadersStayOnTheFirstServer(t *testing.T) {
	data := testData(10_000, 51)
	front := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/pear.gguf":
			// A relative address, as many servers send.
			w.Header().Set("Location", "../v3/pear.gguf")
			w.WriteHeader(http.StatusFound)
		case "/v3/pear.gguf":
			serveBytes(data)(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(context.Background(), DownloadRequest{
		URL:        front.URL + "/latest/pear.gguf",
		Dest:       dest,
		Header:     callerHeaders(),
		MaxSize:    testMaxSize,
		Unverified: true,
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	reqs := front.seen()
	if len(reqs) != 2 || reqs[1].Path != "/v3/pear.gguf" {
		t.Fatalf("requests = %+v, want two with the second at /v3/pear.gguf", reqs)
	}
	for i, req := range reqs {
		if got := req.Header.Get("Authorization"); got != "Bearer header-secret-77aa" {
			t.Errorf("request %d has Authorization = %q, want the token of the caller", i+1, got)
		}
		if got := req.Header.Get("Referer"); got != "" {
			t.Errorf("request %d has the Referer %q", i+1, got)
		}
	}
}

// A redirect chain that leaves the first server and comes back must not
// get the token again: the other server chose where the request goes.
func TestCallerHeadersDoNotComeBackAfterAnotherHost(t *testing.T) {
	data := testData(10_000, 52)
	// The other server sends every request back to the address that the
	// request names.
	other := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("back"))
		w.WriteHeader(http.StatusFound)
	})
	front := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			back := url.QueryEscape("http://" + r.Host + "/admin/export")
			w.Header().Set("Location", other.URL+"/hop?back="+back)
			w.WriteHeader(http.StatusFound)
			return
		}
		serveBytes(data)(w, r)
	})
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(context.Background(), DownloadRequest{
		URL:        front.URL + "/start",
		Dest:       dest,
		Header:     callerHeaders(),
		MaxSize:    testMaxSize,
		Unverified: true,
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	reqs := front.seen()
	if len(reqs) != 2 || reqs[1].Path != "/admin/export" {
		t.Fatalf("the first server saw %+v, want two requests with the second at /admin/export", reqs)
	}
	if reqs[0].Header.Get("Authorization") == "" {
		t.Error("the first request has no token")
	}
	for name := range callerHeaders() {
		if got := reqs[1].Header.Get(name); got != "" {
			t.Errorf("the request that came back has %s = %q", name, got)
		}
		if got := other.seen()[0].Header.Get(name); got != "" {
			t.Errorf("the other server got %s = %q", name, got)
		}
	}
}

// The range of a resumed download belongs to the request, not to a server,
// so it goes with the redirect. The token does not.
func TestRangeFollowsARedirect(t *testing.T) {
	data := testData(200_000, 53)
	storage := newFileServer(t, data, `"v1"`)
	front := newRecorder(t, false, redirectTo(func() string { return storage.URL + "/blob" }, http.StatusFound))
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	req := DownloadRequest{URL: front.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), Header: callerHeaders(), MaxSize: testMaxSize}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := newTestEnv(t)
	first.transport.onAnswer(func(_ int, resp *http.Response) {
		if resp.StatusCode == http.StatusOK {
			cutAfter(resp, 70_000, cancel)
		}
	})
	if _, err := first.client.Download(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("the interrupted download returned %v", err)
	}

	res, err := newTestEnv(t).client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if res.Resumed != 70_000 {
		t.Errorf("Resumed = %d, want 70000", res.Resumed)
	}
	mustHold(t, dest, data)
	last := storage.seen()[1]
	if last.Header.Get("Range") != "bytes=70000-" || last.Header.Get("If-Range") != `"v1"` {
		t.Errorf("the storage server got the headers %v, want the range of the resume", last.Header)
	}
	if last.Header.Get("Authorization") != "" {
		t.Error("the storage server got the token of the caller")
	}
}

func TestRedirectFromHTTPSToHTTPIsRefused(t *testing.T) {
	plain := newRecorder(t, false, serveBytes([]byte("served without TLS")))
	secure := newRecorder(t, true, redirectTo(func() string { return plain.URL + "/pear.gguf" }, http.StatusFound))
	env := newTestEnv(t, trust(t, secure.Certificate()))
	dest := filepath.Join(t.TempDir(), "pear.gguf")

	_, err := env.client.Download(context.Background(), DownloadRequest{URL: secure.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if !errors.Is(err, ErrInsecureURL) {
		t.Fatalf("Download returned %v, want ErrInsecureURL", err)
	}
	if n := len(secure.seen()); n != 1 {
		t.Errorf("the https server saw %d requests, want 1", n)
	}
	if n := len(plain.seen()); n != 0 {
		t.Errorf("the http server saw %d requests, want none", n)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)
}

// countingListener counts the connections that a test server accepts.
type countingListener struct {
	net.Listener

	mu       sync.Mutex
	accepted int
}

func (l *countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		l.accepted++
		l.mu.Unlock()
	}
	return conn, err
}

func (l *countingListener) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.accepted
}

// A release feed and a redirect are data from the network, and they name
// the next address. An address without TLS must get no request, on another
// machine and on this one: on this machine it would point the request at a
// local service of the user. The test servers of this package have no
// certificates, and the way to reach them is not a part of the product.
func TestAClientOfTheProductRefusesPlainHTTP(t *testing.T) {
	data := testData(9_000, 55)
	local := httptest.NewUnstartedServer(serveBytes(data))
	listener := &countingListener{Listener: local.Listener}
	local.Listener = listener
	local.Start()
	t.Cleanup(local.Close)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	asset := local.URL + "/orchard/pear-engine/v1.4.0/pear-engine-1.4.0-windows-arm64.zip"
	if !strings.HasPrefix(asset, "http://127.0.0.1:") {
		t.Fatalf("the address of the test server is %s, want http on a loopback address", asset)
	}
	list := fmt.Sprintf(`[{"tag_name": "v1.4.0", "published_at": "2031-02-10T09:30:00Z", "assets": [
		{"name": "pear-engine-1.4.0-windows-arm64.zip", "size": %d, "browser_download_url": %q}]}]`, len(data), asset)
	forge := newRecorder(t, true, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/moved/") {
			redirectTo(func() string { return asset }, http.StatusFound)(w, r)
			return
		}
		serveFeed("", list)(w, r)
	})

	// A Client as the product makes it: New, and nothing more.
	product := New(Options{
		HTTPClient: &http.Client{Transport: loopbackTransport(t, forge.Certificate())},
		UserAgent:  testUserAgent,
		CacheDir:   t.TempDir(),
		FreeSpace:  plentyOfSpace,
	})
	ctx := context.Background()
	feed, err := product.Releases(ctx, Feed{BaseURL: forge.URL, Owner: "orchard", Repo: "pear-engine"})
	if err != nil {
		t.Fatalf("Releases over https: %v", err)
	}
	picked, err := PickAsset(feed.Releases[0].Assets, "pear-engine-*-windows-arm64.zip")
	if err != nil || picked.URL != asset {
		t.Fatalf("PickAsset = %+v, %v, want the asset with the address without TLS", picked, err)
	}

	dest := filepath.Join(t.TempDir(), picked.Name)
	insecure := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrInsecureURL) {
			t.Errorf("%s returned %v, want ErrInsecureURL", name, err)
		}
	}
	_, err = product.Download(ctx, DownloadRequest{URL: picked.URL, Dest: dest, Size: picked.Size, SHA256: sumOf(data)})
	insecure("Download of the asset of the feed", err)
	_, err = product.Bytes(ctx, BytesRequest{URL: picked.URL, MaxSize: 1 << 20})
	insecure("Bytes of the asset of the feed", err)
	_, err = product.Releases(ctx, Feed{BaseURL: local.URL, Owner: "orchard", Repo: "pear-engine"})
	insecure("Releases with a base address without TLS", err)

	// Other ways to write this machine.
	for _, host := range []string{"localhost", "[::1]", "127.0.0.2", "0.0.0.0", "2130706433", "0x7f.0.0.1"} {
		address := "http://" + net.JoinHostPort(strings.Trim(host, "[]"), port) + "/pear-engine.zip"
		_, err = product.Download(ctx, DownloadRequest{URL: address, Dest: dest, MaxSize: testMaxSize, Unverified: true})
		insecure("Download from "+host, err)
		_, err = product.Bytes(ctx, BytesRequest{URL: address, MaxSize: 1 << 20})
		insecure("Bytes from "+host, err)
	}

	// A server with a certificate that sends the request on.
	moved := forge.URL + "/moved/pear-engine.zip"
	_, err = product.Download(ctx, DownloadRequest{URL: moved, Dest: dest, MaxSize: testMaxSize, Unverified: true})
	insecure("Download through a redirect", err)
	_, err = product.Bytes(ctx, BytesRequest{URL: moved, MaxSize: 1 << 20})
	insecure("Bytes through a redirect", err)

	if n := listener.count(); n != 0 {
		t.Errorf("the server without TLS got %d connections, want none", n)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)

	// The server can be reached, so the count above shows something.
	env := newTestEnv(t)
	if _, err := env.client.Download(ctx, DownloadRequest{URL: picked.URL, Dest: dest, Size: picked.Size, SHA256: sumOf(data)}); err != nil {
		t.Fatalf("Download with the client of the tests: %v", err)
	}
	if listener.count() == 0 {
		t.Error("the listener counts no connection of the client of the tests")
	}
}

// trust makes the client of a test trust the certificate of a test server.
func trust(t *testing.T, cert *x509.Certificate) func(*Options) {
	t.Helper()
	return func(o *Options) {
		hook := o.HTTPClient.Transport.(*hookTransport)
		hook.base = loopbackTransport(t, cert)
	}
}

func TestDownloadOverTLS(t *testing.T) {
	data := testData(50_000, 54)

	t.Run("a certificate that the client trusts", func(t *testing.T) {
		srv := newRecorder(t, true, serveBytes(data))
		env := newTestEnv(t, trust(t, srv.Certificate()))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
	})

	// A server that cannot prove its name gets no second try and no file.
	t.Run("a certificate that the client does not trust", func(t *testing.T) {
		srv := newRecorder(t, true, serveBytes(data))
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatalf("Download returned %v, want an error about the certificate", err)
		}
		if n := len(srv.seen()); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v: a refused certificate must not be tried again", slept)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})

	t.Run("a redirect from http to https loses the token", func(t *testing.T) {
		secure := newRecorder(t, true, serveBytes(data))
		plain := newRecorder(t, false, redirectTo(func() string { return secure.URL + "/pear.gguf" }, http.StatusFound))
		env := newTestEnv(t, trust(t, secure.Certificate()))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: plain.URL + "/pear.gguf", Dest: dest, Header: callerHeaders(), MaxSize: testMaxSize, Unverified: true})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		if got := secure.seen()[0].Header.Get("Authorization"); got != "" {
			t.Errorf("the https server got the token of the caller: another scheme is another server")
		}
	})
}

func TestRedirectsThatAreRefused(t *testing.T) {
	tests := []struct {
		name     string
		location string
		insecure bool
	}{
		{"to http on another machine", "http://downloads.example/pear.gguf", true},
		{"to a name for this machine", "http://localhost:9/pear.gguf", true},
		{"to a file", "file:///pear.gguf", true},
		{"to another scheme", "ftp://downloads.example/pear.gguf", true},
		{"to an address with a user name", "https://user:password-1f@downloads.example/pear.gguf", true},
		{"to an address that cannot be read", "https://downloads.example/%zz?token=query-secret-4d2e", false},
		{"to nowhere", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			front := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				w.WriteHeader(http.StatusFound)
			})
			// The transport of the test fails the test when a request
			// leaves the machine.
			env := newTestEnv(t)
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			_, err := env.client.Download(context.Background(), DownloadRequest{URL: front.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
			if err == nil {
				t.Fatal("Download succeeded")
			}
			if got := errors.Is(err, ErrInsecureURL); got != tt.insecure {
				t.Errorf("errors.Is(%v, ErrInsecureURL) = %v, want %v", err, got, tt.insecure)
			}
			for _, secret := range []string{"password-1f", "query-secret"} {
				if strings.Contains(err.Error(), secret) || strings.Contains(env.logs.String(), secret) {
					t.Errorf("the error or the log holds a secret of the redirect address: %v", err)
				}
			}
			if n := len(front.seen()); n != 1 {
				t.Errorf("the server saw %d requests, want 1: a refused redirect is not tried again", n)
			}
			mustNotExist(t, dest)
			mustNotExist(t, dest+partSuffix)
		})
	}
}

func TestRedirectLoopStops(t *testing.T) {
	front := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Path+"x")
		w.WriteHeader(http.StatusFound)
	})
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: front.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if err == nil || !strings.Contains(err.Error(), "redirects") {
		t.Fatalf("Download returned %v, want an error about the redirects", err)
	}
	if n := len(front.seen()); n != maxRedirects+1 {
		t.Errorf("the server saw %d requests, want %d", n, maxRedirects+1)
	}
	if slept := env.clock.Slept(); len(slept) != 0 {
		t.Errorf("waits = %v, want none", slept)
	}
}

// A Client of the product accepts https only. The Client of the tests also
// accepts plain http to a loopback IP address, and nothing else.
func TestCheckURL(t *testing.T) {
	tests := []struct {
		address string
		ok      bool
		// inTests is true for an address that only the Client of the tests
		// accepts.
		inTests bool
	}{
		{"https://downloads.example/pear.gguf", true, false},
		{"https://downloads.example:8443/pear.gguf?x=1", true, false},
		{"HTTPS://downloads.example/pear.gguf", true, false},
		{"https://127.0.0.1/pear.gguf", true, false},
		{"http://127.0.0.1:8080/pear.gguf", false, true},
		{"http://127.9.9.9/pear.gguf", false, true},
		{"http://[::1]:8080/pear.gguf", false, true},
		{"http://[::ffff:127.0.0.1]/pear.gguf", false, true},
		{"http://localhost/pear.gguf", false, false},
		{"http://localhost.example/pear.gguf", false, false},
		{"http://downloads.example/pear.gguf", false, false},
		{"http://10.0.0.1/pear.gguf", false, false},
		{"http://192.168.1.1/pear.gguf", false, false},
		{"http://0.0.0.0/pear.gguf", false, false},
		{"http://[::]/pear.gguf", false, false},
		{"http://127.0.0.1.example/pear.gguf", false, false},
		{"http://2130706433/pear.gguf", false, false},
		{"http://0x7f.0.0.1/pear.gguf", false, false},
		{"https://user@downloads.example/pear.gguf", false, false},
		{"https://user:word@downloads.example/pear.gguf", false, false},
		{"http://user:word@127.0.0.1/pear.gguf", false, false},
		{"https:///pear.gguf", false, false},
		{"https:pear.gguf", false, false},
		{"ftp://downloads.example/pear.gguf", false, false},
		{"ftp://127.0.0.1/pear.gguf", false, false},
		{"file:///pear.gguf", false, false},
		{"//downloads.example/pear.gguf", false, false},
		{"downloads.example/pear.gguf", false, false},
		{"/pear.gguf", false, false},
		{"", false, false},
	}
	product := New(Options{})
	inTests := allowPlainHTTP(New(Options{}))
	for _, tt := range tests {
		u, err := url.Parse(tt.address)
		if err != nil {
			t.Fatalf("parse %q: %v", tt.address, err)
		}
		err = product.checkURL(u)
		if (err == nil) != tt.ok {
			t.Errorf("checkURL(%q) = %v, want accepted = %v", tt.address, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrInsecureURL) {
			t.Errorf("checkURL(%q) = %v, want ErrInsecureURL in its chain", tt.address, err)
		}
		if err != nil && strings.Contains(err.Error(), "word") {
			t.Errorf("checkURL(%q) names the password: %v", tt.address, err)
		}
		if err := inTests.checkURL(u); (err == nil) != (tt.ok || tt.inTests) {
			t.Errorf("checkURL(%q) of a test client = %v, want accepted = %v", tt.address, err, tt.ok || tt.inTests)
		}
	}
}

func TestRedact(t *testing.T) {
	tests := []struct{ address, want string }{
		{"https://downloads.example/pear.gguf", "https://downloads.example/pear.gguf"},
		{"https://downloads.example/a/pear.gguf?token=abc&x=1", "https://downloads.example/a/pear.gguf"},
		{"https://downloads.example/pear.gguf#key=abc", "https://downloads.example/pear.gguf"},
		{"https://user:word@downloads.example:8443/pear.gguf?token=abc", "https://downloads.example:8443/pear.gguf"},
		{"https://downloads.example/a%2Fb/pear%20engine.zip?x", "https://downloads.example/a%2Fb/pear%20engine.zip"},
		{"https://downloads.example", "https://downloads.example"},
	}
	for _, tt := range tests {
		u, err := url.Parse(tt.address)
		if err != nil {
			t.Fatal(err)
		}
		if got := redact(u); got != tt.want {
			t.Errorf("redact(%q) = %q, want %q", tt.address, got, tt.want)
		}
	}
}

func TestOrigin(t *testing.T) {
	same := [][2]string{
		{"https://downloads.example/a", "https://downloads.example:443/b?x"},
		{"https://Downloads.Example/a", "https://downloads.example/a"},
		{"http://127.0.0.1/a", "http://127.0.0.1:80/b"},
	}
	for _, pair := range same {
		if a, b := mustOrigin(t, pair[0]), mustOrigin(t, pair[1]); a != b {
			t.Errorf("origin(%q) = %q and origin(%q) = %q, want the same", pair[0], a, pair[1], b)
		}
	}
	different := [][2]string{
		{"https://downloads.example/a", "https://downloads.example:8443/a"},
		{"https://downloads.example/a", "http://downloads.example/a"},
		{"https://downloads.example/a", "https://cdn.downloads.example/a"},
		{"https://downloads.example/a", "https://example/a"},
		{"http://127.0.0.1:8001/a", "http://127.0.0.1:8002/a"},
		{"https://downloads.example/a", "http://downloads.example:443/a"},
	}
	for _, pair := range different {
		if a, b := mustOrigin(t, pair[0]), mustOrigin(t, pair[1]); a == b {
			t.Errorf("origin(%q) and origin(%q) are both %q, want them to differ", pair[0], pair[1], a)
		}
	}
}

func mustOrigin(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return origin(u)
}

// Neither the query string of an address nor the value of a header may
// reach a log record, an error or a file, whatever happens to the request.
func TestNoSecretInLogsErrorsOrFiles(t *testing.T) {
	data := testData(120_000, 55)
	secrets := []string{"query-secret", "header-secret"}
	check := func(t *testing.T, env *testEnv, err error, dir string) {
		t.Helper()
		texts := map[string]string{"the log": env.logs.String()}
		if err != nil {
			texts["the error"] = err.Error()
			var status *HTTPError
			if errors.As(err, &status) {
				texts["the address of the error"] = status.URL
			}
			var limited *RateLimitError
			if errors.As(err, &limited) {
				texts["the address of the error"] = limited.URL
			}
			var mismatch *HashMismatchError
			if errors.As(err, &mismatch) {
				texts["the address of the error"] = mismatch.URL
			}
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), sideSuffix) {
				side, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
				if readErr != nil {
					t.Fatal(readErr)
				}
				texts["the side file"] = string(side)
			}
		}
		for where, text := range texts {
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Errorf("%s holds %q:\n%s", where, secret, text)
				}
			}
		}
		if env.logs.String() == "" {
			t.Error("the log is empty, so the test shows nothing")
		}
	}
	const query = "?token=query-secret-4d2e&expires=1"

	t.Run("a download that works", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dir := t.TempDir()
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: srv.URL + "/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		check(t, env, nil, dir)
	})

	t.Run("a download that is interrupted and goes on", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		env := newTestEnv(t)
		env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, 30_000, cancel) })
		dir := t.TempDir()
		req := DownloadRequest{URL: srv.URL + "/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(), MaxSize: testMaxSize, Unverified: true}
		_, err := env.client.Download(ctx, req)
		check(t, env, err, dir)

		env = newTestEnv(t)
		_, err = env.client.Download(context.Background(), req)
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		check(t, env, nil, dir)
	})

	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint("the status ", status), func(t *testing.T) {
			srv := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "100000")
				w.WriteHeader(status)
			})
			env := newTestEnv(t)
			dir := t.TempDir()
			_, err := env.client.Download(context.Background(), DownloadRequest{
				URL: srv.URL + "/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
				MaxSize:    testMaxSize,
				Unverified: true,
			})
			if err == nil {
				t.Fatal("Download succeeded")
			}
			check(t, env, err, dir)
		})
	}

	t.Run("a wrong hash", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dir := t.TempDir()
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: srv.URL + "/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
			SHA256:  sumOf([]byte("another file")),
			MaxSize: testMaxSize,
		})
		if err == nil {
			t.Fatal("Download succeeded")
		}
		check(t, env, err, dir)
	})

	// The Go client puts the whole address into the error of a request
	// that got no answer.
	t.Run("a server that is not there", func(t *testing.T) {
		env := newTestEnv(t, func(o *Options) {
			o.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection refused")
			})}
		})
		dir := t.TempDir()
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: "https://downloads.example/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		if err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("Download returned %v, want the error of the network", err)
		}
		if got := len(env.clock.Slept()); got != maxRetries {
			t.Errorf("%d waits, want %d: a network error is tried again", got, maxRetries)
		}
		check(t, env, err, dir)
	})

	// A transport that is an http.Client inside returns the error of that
	// client, which names the whole address.
	t.Run("a transport that names the address in its error", func(t *testing.T) {
		env := newTestEnv(t, func(o *Options) {
			o.HTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: errors.New("connection refused")}
			})}
		})
		dir := t.TempDir()
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: "https://downloads.example/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		if err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("Download returned %v, want the error of the network", err)
		}
		check(t, env, err, dir)
	})

	t.Run("a redirect to another server", func(t *testing.T) {
		storage := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		})
		front := newRecorder(t, false, redirectTo(func() string {
			return storage.URL + "/blob?signature=query-secret-of-the-server"
		}, http.StatusFound))
		env := newTestEnv(t)
		dir := t.TempDir()
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: front.URL + "/pear.gguf" + query, Dest: filepath.Join(dir, "pear.gguf"), Header: callerHeaders(),
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		var status *HTTPError
		if !errors.As(err, &status) {
			t.Fatalf("Download returned %v, want an *HTTPError", err)
		}
		check(t, env, err, dir)
	})

	t.Run("a release feed", func(t *testing.T) {
		srv := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		env := newTestEnv(t)
		_, err := env.client.Releases(context.Background(), Feed{BaseURL: srv.URL, Owner: "orchard", Repo: "pear-engine"})
		if err == nil {
			t.Fatal("Releases succeeded")
		}
		if strings.Contains(err.Error(), "?") {
			t.Errorf("the error holds a query string: %v", err)
		}
	})
}

func TestDefaultHTTPClient(t *testing.T) {
	client := defaultHTTPClient()
	if client.Timeout != 0 {
		t.Errorf("the client has the timeout %v for a whole request, and a download is long", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("the transport is a %T", client.Transport)
	}
	if transport.Proxy == nil || reflect.ValueOf(transport.Proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Error("the transport does not read the proxy settings of the environment")
	}
	if transport.DialContext == nil {
		t.Error("the transport has no dial timeout")
	}
	for name, timeout := range map[string]time.Duration{
		"TLS handshake":   transport.TLSHandshakeTimeout,
		"response header": transport.ResponseHeaderTimeout,
		"idle connection": transport.IdleConnTimeout,
	} {
		if timeout <= 0 || timeout > 2*time.Minute {
			t.Errorf("the %s timeout is %v", name, timeout)
		}
	}
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Error("the transport does not check certificates")
	}
}

func TestNew(t *testing.T) {
	t.Run("the zero options work", func(t *testing.T) {
		c := New(Options{})
		if c.userAgent != "spork" {
			t.Errorf("User-Agent = %q, want the plain default", c.userAgent)
		}
		if c.transport == nil || c.log == nil || c.now == nil || c.sleep == nil || c.jitter == nil {
			t.Error("a default is missing")
		}
		if c.timeout != 0 {
			t.Errorf("the default has the time limit %v for a request, and a download is long", c.timeout)
		}
		if c.freeSpace == nil {
			t.Error("the free space is not checked without a function of the caller")
		}
		if c.spaceMargin != 2<<30 {
			t.Errorf("the margin is %d bytes, want 2 GB as Windows counts", c.spaceMargin)
		}
		if c.readTimeout != 60*time.Second {
			t.Errorf("the time limit for an answer in memory is %v, want 60 seconds", c.readTimeout)
		}
		if c.stallTimeout != stallTimeout || c.syncEvery != syncEvery {
			t.Errorf("stall timeout %v and flush time %v, want the constants", c.stallTimeout, c.syncEvery)
		}
		if c.plainHTTP {
			t.Error("a client of the product accepts plain http")
		}
	})

	t.Run("the options of the caller", func(t *testing.T) {
		c := New(Options{
			FreeSpace:   func(string) (uint64, error) { return 7, nil },
			SpaceMargin: 5,
			ReadTimeout: 3 * time.Second,
		})
		if free, err := c.freeSpace("anywhere"); free != 7 || err != nil {
			t.Errorf("the function for the free space is not that of the caller: %d, %v", free, err)
		}
		if c.spaceMargin != 5 || c.readTimeout != 3*time.Second {
			t.Errorf("margin %d and time limit %v, want those of the caller", c.spaceMargin, c.readTimeout)
		}
	})

	// The default asks the system. A system that has no answer is not a
	// failure, and a folder that does not exist is one.
	t.Run("the free space of the system", func(t *testing.T) {
		free, err := systemFreeSpace(t.TempDir())
		switch {
		case errors.Is(err, winsys.ErrUnsupported):
			if runtime.GOOS == "windows" {
				t.Error("Windows has no answer for the free space")
			}
		case err != nil:
			t.Errorf("systemFreeSpace: %v", err)
		case free == 0:
			t.Error("the folder of the test has no free byte")
		}
		c := New(Options{})
		measured, err := c.checkSpace(filepath.Join(t.TempDir(), "missing"), 0)
		if measured || err != nil {
			t.Errorf("a folder that cannot be measured: measured = %v, err = %v, want a check that is skipped", measured, err)
		}
	})

	t.Run("a client without a transport", func(t *testing.T) {
		c := New(Options{HTTPClient: &http.Client{}})
		if c.transport != http.DefaultTransport {
			t.Errorf("the transport is %T, want the default transport of net/http", c.transport)
		}
	})
}

// A cookie is an identifier, and the redirect rule of an http.Client is not
// the rule of this package. So the package takes the transport and the time
// limit of the client of the caller, and nothing else.
func TestOnlyTheTransportAndTheTimeoutOfTheCallersClientAreUsed(t *testing.T) {
	data := testData(10_000, 56)
	storage := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "visitor", Value: "identifier-of-the-server"})
		serveBytes(data)(w, r)
	})
	front := newRecorder(t, false, redirectTo(func() string { return storage.URL + "/blob" }, http.StatusFound))

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	redirectRuleCalled := false
	mine := &http.Client{
		Transport: loopbackTransport(t),
		Jar:       jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			redirectRuleCalled = true
			return errors.New("the rule of the caller")
		},
	}
	c := allowPlainHTTP(New(Options{HTTPClient: mine, UserAgent: testUserAgent, FreeSpace: plentyOfSpace}))
	dir := t.TempDir()
	for _, name := range []string{"first.gguf", "second.gguf"} {
		if _, err := c.Download(context.Background(), DownloadRequest{URL: front.URL + "/pear.gguf", Dest: filepath.Join(dir, name), MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
	}
	if redirectRuleCalled {
		t.Error("the redirect rule of the caller ran")
	}
	reqs := storage.seen()
	if len(reqs) != 2 {
		t.Fatalf("the storage server saw %d requests, want 2", len(reqs))
	}
	if got := reqs[1].Header.Get("Cookie"); got != "" {
		t.Errorf("the second request sent the cookie %q back", got)
	}
	storageURL, err := url.Parse(storage.URL)
	if err != nil {
		t.Fatal(err)
	}
	if cookies := jar.Cookies(storageURL); len(cookies) != 0 {
		t.Errorf("the jar of the caller holds %d cookies", len(cookies))
	}
}

func TestTimeLimitOfTheCallersClient(t *testing.T) {
	data := testData(10_000, 57)
	srv := newFileServer(t, data, `"v1"`)
	srv.setBefore(func(_ http.ResponseWriter, r *http.Request, n int) bool {
		if n <= 2 {
			// Send no answer until the client gives up. The limit ends
			// the test when the client never does.
			select {
			case <-r.Context().Done():
			case <-time.After(30 * time.Second):
			}
			return true
		}
		return false
	})
	clock := newFakeClock()
	c := allowPlainHTTP(New(Options{
		HTTPClient: &http.Client{Transport: loopbackTransport(t), Timeout: 400 * time.Millisecond},
		Now:        clock.Now,
		Sleep:      clock.Sleep,
		FreeSpace:  plentyOfSpace,
	}))
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	// The time limit ends one request. It does not end the download.
	start := time.Now()
	if _, err := c.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	// A slow machine can lose one more request to the time limit, so the
	// counts are lower bounds.
	if n := len(srv.seen()); n < 3 {
		t.Errorf("the server saw %d requests, want the two without an answer and one more", n)
	}
	if n := len(clock.Slept()); n < 2 {
		t.Errorf("%d waits, want one after each request without an answer", n)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("the download took %v: the time limit of the client did not end the requests", took)
	}
}

func TestSleepContext(t *testing.T) {
	if err := sleepContext(context.Background(), 0); err != nil {
		t.Errorf("no wait: %v", err)
	}
	start := time.Now()
	if err := sleepContext(context.Background(), 20*time.Millisecond); err != nil {
		t.Errorf("a short wait: %v", err)
	}
	if waited := time.Since(start); waited < 20*time.Millisecond {
		t.Errorf("waited %v, want at least 20ms", waited)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start = time.Now()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a wait with a context that ended returned %v", err)
	}
	if waited := time.Since(start); waited > 10*time.Second {
		t.Errorf("a context that ended did not stop the wait: %v", waited)
	}
	if err := sleepContext(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("no wait with a context that ended returned %v", err)
	}
}
