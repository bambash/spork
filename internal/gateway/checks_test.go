package gateway_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// Each of the proxied paths of the allow-list reaches the engine. The fake
// engine has no route for two of them and answers 404 itself, which still
// proves that the request got there.
func TestEveryProxiedPathReachesTheEngine(t *testing.T) {
	for _, path := range []string{
		"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/embeddings",
		"/v1/messages", "/v1/messages/count_tokens",
	} {
		t.Run(path, func(t *testing.T) {
			r, e := oneEngine(t)
			r.send(http.MethodPost, path, chatBody(model, false, 4))
			reqs := e.Requests()
			if len(reqs) != 1 || reqs[0].Path != path || reqs[0].Method != http.MethodPost {
				t.Fatalf("the engine saw %+v, want one POST %s", reqs, path)
			}
		})
	}
}

// The gateway answers /v1/models and /health from what it knows and calls
// no engine.
func TestModelsAndHealthCallNoEngine(t *testing.T) {
	a := gatewaytest.NewEngine(t, "alpha-7b", gatewaytest.Key)
	b := gatewaytest.NewEngine(t, "beta-3b", gatewaytest.Key)
	r := newRig(t, []gateway.Target{
		targetOf("inst-a", "alpha-7b", a, gatewaytest.Key),
		targetOf("inst-b", "beta-3b", b, gatewaytest.Key),
	})
	resp, body := r.send(http.MethodGet, "/v1/models", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	want := `"data":[{"created":`
	if !strings.Contains(body, want) || !strings.Contains(body, `"id":"alpha-7b"`) ||
		!strings.Contains(body, `"id":"beta-3b"`) || !strings.Contains(body, `"object":"list"`) ||
		strings.Contains(body, "org/") {
		t.Errorf("models = %s", body)
	}
	resp, body = r.send(http.MethodGet, "/health", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(body) != `{"instances":2,"status":"ok"}` {
		t.Errorf("health = %d %s", resp.StatusCode, body)
	}
	if n := len(a.Requests()) + len(b.Requests()); n != 0 {
		t.Errorf("the engines saw %d requests", n)
	}
	// With no model running the list is empty and the gateway is healthy.
	r.targets.set()
	_, body = r.send(http.MethodGet, "/v1/models", "")
	if !strings.Contains(body, `"data":[]`) {
		t.Errorf("models of no instance = %s", body)
	}
}

// Nothing outside the allow-list reaches an engine.
func TestPathsOutsideTheAllowListReachNoEngine(t *testing.T) {
	tests := []struct {
		method, path string
		want         int
	}{
		{"GET", "/metrics", 404},
		{"GET", "/slots", 404},
		{"GET", "/props", 404},
		{"POST", "/props", 404},
		{"GET", "/", 404},
		{"GET", "/admin", 404},
		{"GET", "/api/v1/meta", 404},
		{"GET", "/v1/models/x", 404},
		{"GET", "/v1/models/", 404},
		{"POST", "/v1/chat/completions/", 404},
		{"POST", "/v1/chat/completions/x", 404},
		{"POST", "/v1/messages/batches", 404},
		{"POST", "/v1/../admin", 404},
		{"POST", "/v1/../v1/chat/completions", 404},
		{"GET", "//v1/models", 404},
		{"POST", "//v1/chat/completions", 404},
		{"POST", "/v1/./chat/completions", 404},
		{"POST", "/v1/chat%2Fcompletions", 404},
		{"POST", "/v1%2Fchat/completions", 404},
		{"POST", "/%76%31/chat/completions", 404},
		{"POST", "/V1/chat/completions", 404},
		{"GET", "/health/", 404},
		{"GET", "/health/x", 404},
		{"GET", "/v1/chat/completions", 405},
		{"PUT", "/v1/chat/completions", 405},
		{"DELETE", "/v1/messages", 405},
		{"PATCH", "/v1/embeddings", 405},
		{"POST", "/v1/models", 405},
		{"HEAD", "/v1/models", 405},
		{"POST", "/health", 405},
		{"OPTIONS", "/v1/chat/completions", 404},
		{"OPTIONS", "/v1/models", 404},
	}
	r, e := oneEngine(t)
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			// A client that normalised the path would hide the trick.
			req, err := http.NewRequest(tt.method, r.base, strings.NewReader(chatBody(model, false, 4)))
			if err != nil {
				t.Fatal(err)
			}
			req.URL = &url.URL{Scheme: "http", Host: req.URL.Host, Opaque: ""}
			u, err := url.ParseRequestURI(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			req.URL.Path, req.URL.RawPath = u.Path, u.RawPath
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.want)
			}
			if tt.want == 405 && resp.Header.Get("Allow") == "" {
				t.Error("a 405 must name the allowed method")
			}
		})
	}
	if reqs := e.Requests(); len(reqs) != 0 {
		t.Errorf("the engine saw %+v", reqs)
	}
}

// The Host header must name an address that the gateway holds, with its
// port. This stops a page that makes its own name point at 127.0.0.1.
func TestDNSRebindingIsRefused(t *testing.T) {
	r, e := oneEngine(t)
	port := strconv.Itoa(r.port)
	refused := []string{
		"rebind.example:" + port,
		"rebind.example",
		"127.0.0.1",
		"127.0.0.1:" + strconv.Itoa(r.port+1),
		"localhost",
		"localhost:" + strconv.Itoa(r.port+1),
		"127.0.0.2:" + port,
		"0.0.0.0:" + port,
		"127.0.0.1.rebind.example:" + port,
	}
	for _, host := range refused {
		t.Run("refuses "+host, func(t *testing.T) {
			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Host", host)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", resp.StatusCode, body)
			}
			if _, _, code := openAIError(t, body); code != "forbidden_host" {
				t.Errorf("code = %q", code)
			}
		})
	}
	allowed := []string{"127.0.0.1:" + port, "localhost:" + port, "LOCALHOST:" + port}
	if r.held6 {
		allowed = append(allowed, "[::1]:"+port)
	}
	for _, host := range allowed {
		t.Run("allows "+host, func(t *testing.T) {
			resp, body := r.send(http.MethodGet, "/health", "", "Host", host)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status = %d: %s", resp.StatusCode, body)
			}
		})
	}
	if reqs := e.Requests(); len(reqs) != 0 {
		t.Errorf("the engine saw %d requests", len(reqs))
	}
}

// The gateway holds [::1] only when it is bound, and then it does not allow
// that host.
func TestHostNamesOnlyHeldAddresses(t *testing.T) {
	r, _ := oneEngine(t)
	if r.held6 {
		t.Skip("this machine has IPv6 loopback, so the gateway holds [::1] and allows it")
	}
	resp, _ := r.send(http.MethodGet, "/health", "", "Host", "[::1]:"+strconv.Itoa(r.port))
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for an address that the gateway does not hold", resp.StatusCode)
	}
}

// A request from a web page of another origin is refused. A request with no
// Origin header, as every SDK and curl sends it, passes.
func TestForeignOriginIsRefused(t *testing.T) {
	r, e := oneEngine(t)
	own := r.base
	refused := []string{
		"https://evil.example",
		"http://evil.example",
		"null",
		"http://127.0.0.1:" + strconv.Itoa(r.port+1),
		"https://127.0.0.1:" + strconv.Itoa(r.port),
		"http://localhost",
	}
	for _, origin := range refused {
		t.Run("refuses "+origin, func(t *testing.T) {
			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Origin", origin)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", resp.StatusCode, body)
			}
			if _, _, code := openAIError(t, body); code != "forbidden_origin" {
				t.Errorf("code = %q", code)
			}
		})
	}
	t.Run("refuses a request that a browser marks cross-site", func(t *testing.T) {
		resp, _ := r.send(http.MethodGet, "/v1/models", "", "Sec-Fetch-Site", "cross-site")
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("status = %d, want 403", resp.StatusCode)
		}
	})
	t.Run("refusal under /v1/messages has the Anthropic shape", func(t *testing.T) {
		resp, body := r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4), "Origin", "https://evil.example")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if _, typ := anthropicError(t, body); typ != "permission_error" {
			t.Errorf("type = %q", typ)
		}
	})
	t.Run("passes its own origin", func(t *testing.T) {
		resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Origin", own)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d: %s", resp.StatusCode, body)
		}
	})
	t.Run("passes a request with no Origin", func(t *testing.T) {
		resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d", resp.StatusCode)
		}
	})
	if got := len(e.Requests()); got != 2 {
		t.Errorf("the engine saw %d requests, want the 2 that passed", got)
	}
}

// An HTML form of another site can send three content types without asking.
// A POST must be JSON, which forces the browser to ask first.
func TestFormContentTypesAreRefused(t *testing.T) {
	r, e := oneEngine(t)
	for _, ct := range []string{
		"text/plain", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded",
		"multipart/form-data; boundary=x", "application/xml", "none",
	} {
		t.Run(ct, func(t *testing.T) {
			headers := []string{"Content-Type", ct}
			if ct == "none" {
				headers = []string{"Content-Type", ""}
			}
			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), headers...)
			if resp.StatusCode != http.StatusUnsupportedMediaType {
				t.Fatalf("status = %d, want 415: %s", resp.StatusCode, body)
			}
			if _, _, code := openAIError(t, body); code != "unsupported_media_type" {
				t.Errorf("code = %q", code)
			}
		})
	}
	t.Run("a charset is fine", func(t *testing.T) {
		resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4),
			"Content-Type", "application/json; charset=utf-8")
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d", resp.StatusCode)
		}
	})
	if got := len(e.Requests()); got != 1 {
		t.Errorf("the engine saw %d requests, want 1", got)
	}
}

// The gateway answers no preflight and sets no CORS header, so a browser
// never sends the request that it wanted to send.
func TestPreflightGetsNoCORSAnswer(t *testing.T) {
	r, e := oneEngine(t)
	for _, origin := range []string{"https://evil.example", r.base, ""} {
		resp, _ := r.send(http.MethodOptions, "/v1/chat/completions", "",
			"Origin", origin,
			"Access-Control-Request-Method", "POST",
			"Access-Control-Request-Headers", "content-type,authorization")
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("origin %q: status = %d, want 404", origin, resp.StatusCode)
		}
		// send checks that no Access-Control header is in the answer.
	}
	if got := len(e.Requests()); got != 0 {
		t.Errorf("the engine saw %d requests", got)
	}
}

// allAddrs is a listener on every address. It reports 0.0.0.0 with the port
// of a real loopback socket, so that the test binds no other address.
type allAddrs struct {
	net.Listener
	addr net.Addr
}

func (l allAddrs) Addr() net.Addr { return l.addr }

// A listener on every address admits the addresses of the machine, with the
// port, and refuses every other host.
func TestABindOnEveryAddressAdmitsTheAddressesOfTheMachine(t *testing.T) {
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := real.Addr().(*net.TCPAddr).Port
	port := strconv.Itoa(p)
	gw, err := gateway.New(gateway.Options{
		Targets: &staticTargets{},
		Logger:  slog.New(slog.DiscardHandler),
		Addrs: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listener := allAddrs{Listener: real, addr: &net.TCPAddr{IP: net.IPv4zero, Port: p}}
	done := make(chan error, 1)
	go func() { done <- gw.Serve([]net.Listener{listener}) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = gw.Shutdown(ctx)
		if err := <-done; err != nil {
			t.Errorf("Serve returned %v", err)
		}
	})
	base := "http://127.0.0.1:" + port
	gatewaytest.Eventually(t, "the gateway serves", func() bool {
		resp, err := client.Get(base + "/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	send := func(host, origin string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	for _, host := range []string{
		"192.0.2.10:" + port, "[2001:db8::10]:" + port, "127.0.0.1:" + port, "localhost:" + port,
	} {
		if status, body := send(host, ""); status != http.StatusOK {
			t.Errorf("host %s: status = %d, want 200: %s", host, status, body)
		}
	}
	for _, host := range []string{
		"198.51.100.7:" + port, "192.0.2.10:" + strconv.Itoa(p+1), "0.0.0.0:" + port, "rebind.example:" + port,
	} {
		status, body := send(host, "")
		if status != http.StatusForbidden {
			t.Errorf("host %s: status = %d, want 403", host, status)
		}
		if _, _, code := openAIError(t, body); code != "forbidden_host" {
			t.Errorf("host %s: code = %q, want forbidden_host", host, code)
		}
	}
	if status, body := send("192.0.2.10:"+port, "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("a foreign origin: status = %d, want 403: %s", status, body)
	} else if _, _, code := openAIError(t, body); code != "forbidden_origin" {
		t.Errorf("a foreign origin: code = %q, want forbidden_origin", code)
	}
	if status, body := send("192.0.2.10:"+port, "http://192.0.2.10:"+port); status != http.StatusOK {
		t.Errorf("the origin of the machine: status = %d, want 200: %s", status, body)
	}
}

// A further address is a host and an origin of a listener on every address,
// with the port of the gateway. Another private address and a host name are
// refused, and so is a foreign origin.
func TestAFurtherAddressIsAHost(t *testing.T) {
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := real.Addr().(*net.TCPAddr).Port
	port := strconv.Itoa(p)
	gw, err := gateway.New(gateway.Options{
		Targets: &staticTargets{},
		Logger:  slog.New(slog.DiscardHandler),
		Addrs: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		},
		Further: []netip.Addr{netip.MustParseAddr("192.168.1.20")},
	})
	if err != nil {
		t.Fatal(err)
	}
	listener := allAddrs{Listener: real, addr: &net.TCPAddr{IP: net.IPv4zero, Port: p}}
	done := make(chan error, 1)
	go func() { done <- gw.Serve([]net.Listener{listener}) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = gw.Shutdown(ctx)
		if err := <-done; err != nil {
			t.Errorf("Serve returned %v", err)
		}
	})
	base := "http://127.0.0.1:" + port
	gatewaytest.Eventually(t, "the gateway serves", func() bool {
		resp, err := client.Get(base + "/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	send := func(host, origin string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	if status, body := send("192.168.1.20:"+port, ""); status != http.StatusOK {
		t.Errorf("the further address as Host: status = %d, want 200: %s", status, body)
	}
	if status, body := send("192.168.1.20:"+port, "http://192.168.1.20:"+port); status != http.StatusOK {
		t.Errorf("the origin of the further address: status = %d, want 200: %s", status, body)
	}
	for _, host := range []string{
		"192.168.1.21:" + port, "192.168.1.20:" + strconv.Itoa(p+1), "rebind.example:" + port, "192.168.1.20",
	} {
		status, body := send(host, "")
		if status != http.StatusForbidden {
			t.Errorf("host %s: status = %d, want 403: %s", host, status, body)
		}
		if _, _, code := openAIError(t, body); code != "forbidden_host" {
			t.Errorf("host %s: code = %q, want forbidden_host", host, code)
		}
	}
	if status, body := send("192.168.1.20:"+port, "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("a foreign origin: status = %d, want 403: %s", status, body)
	} else if _, _, code := openAIError(t, body); code != "forbidden_origin" {
		t.Errorf("a foreign origin: code = %q, want forbidden_origin", code)
	}
}
