package gateway_test

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// oneEngine is a rig with one fake engine.
func oneEngine(t *testing.T, change ...func(*gateway.Options)) (*rig, *gatewaytest.Engine) {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	return newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, change...), e
}

// A stream arrives chunk by chunk: the caller reads the first event while the
// engine is still not allowed to write the last one.
func TestStreamsArriveAsTheyAreSent(t *testing.T) {
	tests := []struct {
		name, path string
		first      string
		last       string
	}{
		{"a chat completion", "/v1/chat/completions", "data: ", "data: [DONE]"},
		{"an Anthropic message", "/v1/messages", "event: message_start", "event: message_stop"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
			r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)})

			// The engine may read the prompt, which is one wait. Then it
			// writes its first token and waits for the next permit.
			e.Clock.Allow(1)
			resp := r.open(context.Background(), http.MethodPost, tt.path, chatBody(model, true, 6))
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
				t.Errorf("Content-Type = %q, want text/event-stream", ct)
			}
			body := bufio.NewReader(resp.Body)
			first := readEvent(t, body)
			if !strings.Contains(first, tt.first) {
				t.Errorf("first event = %q, want it to hold %q", first, tt.first)
			}
			// The engine has not written the end: it still waits.
			if got := e.Fake.Stats().Running; got != 1 {
				t.Errorf("the engine runs %d requests, want 1 that is not finished", got)
			}

			e.Clock.Allow(100)
			rest, err := io.ReadAll(body)
			if err != nil {
				t.Fatalf("read the rest of the stream: %v", err)
			}
			if !strings.Contains(string(rest), tt.last) {
				t.Errorf("the stream does not end with %q:\n%s", tt.last, rest)
			}
		})
	}
}

// A caller that goes away in the middle of a stream ends the request to the
// engine: the engine stops generating.
func TestCallerDisconnectEndsTheRequestToTheEngine(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)})
	e.Clock.Allow(1)

	ctx, cancel := context.WithCancel(context.Background())
	resp := r.open(ctx, http.MethodPost, "/v1/chat/completions", chatBody(model, true, 8))
	defer resp.Body.Close()
	readEvent(t, bufio.NewReader(resp.Body))
	if got := e.Fake.Stats().Cancelled; got != 0 {
		t.Fatalf("the engine cancelled %d requests before the caller left", got)
	}
	cancel()
	gatewaytest.Eventually(t, "the engine sees its request end", func() bool {
		return e.Fake.Stats().Cancelled == 1 && e.Fake.Stats().Running == 0
	})
	// The caller left, so the log line of the request has no failure.
	gatewaytest.Eventually(t, "the log has the line of the request", func() bool {
		return strings.Contains(r.logs.String(), "gateway request")
	})
	if text := r.logs.String(); strings.Contains(text, "reply_aborted") {
		t.Errorf("a caller that left is logged as a broken reply:\n%s", text)
	}
}

// brokenEngine is an engine that sends the head and part of the reply, then
// breaks the connection. The Content-Length, when set, is larger than what
// is sent.
func brokenEngine(t *testing.T, contentType, length, sent string) *httptest.Server {
	t.Helper()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		if length != "" {
			w.Header().Set("Content-Length", length)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, sent)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(broken.Close)
	return broken
}

// An engine that goes away in the middle of a reply ends the reply: the
// caller sees an error and not a complete body. The log and the observer
// record the reply as 502 with the code reply_aborted, because the head had
// gone out.
func TestEngineThatStopsEndsTheReply(t *testing.T) {
	tests := []struct {
		name, contentType, length, sent string
		stream                          bool
	}{
		{"a stream", "text/event-stream", "", "data: one\n\n", true},
		{"a JSON reply with a longer length", "application/json", "100", `{"object":"chat`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			broken := brokenEngine(t, tt.contentType, tt.length, tt.sent)
			obs := &observed{}
			r := newRig(t, []gateway.Target{{
				InstanceID: "inst-1", ModelID: model, Names: []string{model},
				Endpoint: engine.Endpoint{BaseURL: broken.URL, Key: engine.NewSecret(gatewaytest.Key)},
			}}, func(o *gateway.Options) { o.Observer = obs })

			resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody(model, tt.stream, 4))
			defer resp.Body.Close()
			body := bufio.NewReader(resp.Body)
			if tt.stream {
				if first := readEvent(t, body); !strings.Contains(first, "data: one") {
					t.Fatalf("first event = %q", first)
				}
			}
			if _, err := io.ReadAll(body); err == nil {
				t.Error("the reply ended as if it were complete, but the engine had gone away")
			}

			gatewaytest.Eventually(t, "the log has the broken reply as 502", func() bool {
				text := r.logs.String()
				return strings.Contains(text, "status=502") && strings.Contains(text, "code=reply_aborted")
			})
			gatewaytest.Eventually(t, "the observer records the broken reply as 502", func() bool {
				all := obs.all()
				return len(all) == 1 && all[0].Status == http.StatusBadGateway
			})
		})
	}
}

// The proxy writes no error log of its own. A broken reply reaches the
// caller and the gateway log, and nothing reaches the standard logger. The
// swap is restored after the rig is gone, and no test of the package runs in
// parallel with it.
func TestTheProxyWritesNoErrorLog(t *testing.T) {
	prev := log.Writer()
	var buf logBuffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })

	broken := brokenEngine(t, "text/event-stream", "", "data: one\n\n")
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: broken.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}})
	resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody(model, true, 4))
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
	gatewaytest.Eventually(t, "the log has the broken reply", func() bool {
		return strings.Contains(r.logs.String(), "code=reply_aborted")
	})
	if got := buf.String(); got != "" {
		t.Errorf("the standard logger got %q", got)
	}
}

// A caller of an engine that sends CORS headers gets none of them, for a
// whole reply, a stream and an error. The other headers pass.
func TestCORSHeadersOfAnEngineAreRemoved(t *testing.T) {
	tests := []struct {
		name, path, contentType, body string
		status                        int
		stream                        bool
	}{
		{"a JSON reply", "/v1/chat/completions", "application/json", `{"object":"chat.completion"}`, http.StatusOK, false},
		{"an event stream", "/v1/chat/completions", "text/event-stream", "data: [DONE]\n\n", http.StatusOK, true},
		{"an error", "/v1/chat/completions", "application/json", `{"error":{"message":"bad"}}`, http.StatusBadRequest, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", "*")
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Expose-Headers", "X-Engine-Header")
				h.Set("X-Engine-Header", "stays")
				h.Set("Content-Type", tt.contentType)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(srv.Close)
			r := newRig(t, []gateway.Target{{
				InstanceID: "inst-1", ModelID: model, Names: []string{model},
				Endpoint: engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(gatewaytest.Key)},
			}})

			// open checks that no CORS header is in the answer.
			resp := r.open(context.Background(), http.MethodPost, tt.path, chatBody(model, tt.stream, 4))
			defer resp.Body.Close()
			if got := resp.Header.Get("X-Engine-Header"); got != "stays" {
				t.Errorf("X-Engine-Header = %q, want it to pass", got)
			}
			if _, err := io.ReadAll(resp.Body); err != nil {
				t.Fatalf("read the answer: %v", err)
			}
		})
	}

	// The internal handler of the workbench takes the same path.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("X-Engine-Header", "stays")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"chat.completion"}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}})
	rec := serveInternal(r.gw, http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	wantNoCORS(t, rec.Header())
	if got := rec.Header().Get("X-Engine-Header"); got != "stays" {
		t.Errorf("internal: X-Engine-Header = %q, want it to pass", got)
	}
}

// A whole reply is passed on as well: status, headers and body.
func TestReplyPassesThroughUnchanged(t *testing.T) {
	r, e := oneEngine(t)
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 5))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(body, `"object":"chat.completion"`) {
		t.Errorf("the body is not the reply of the engine: %s", body)
	}
	if strings.Contains(body, gatewaytest.Key) || strings.Contains(resp.Header.Get("Authorization"), gatewaytest.Key) {
		t.Error("the key of the engine is in the answer")
	}
	reqs := e.Requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("the engine saw %+v", reqs)
	}
	if string(reqs[0].Body) != chatBody(model, false, 5) {
		t.Errorf("the body changed on the way:\n got %s\nwant %s", reqs[0].Body, chatBody(model, false, 5))
	}
}

// Only the query names on the list reach the engine. The other names are
// dropped, and the request gets its answer. The mark stands for a key that a
// client might put in the address.
func TestOnlyKnownQueryNamesReachTheEngine(t *testing.T) {
	for _, tt := range []struct {
		name, query, want string
	}{
		{"beta", "?beta=true", "beta=true"},
		{"beta and other names", "?beta=true&key=QUERYMARK&api_key=QUERYMARK", "beta=true"},
		{"every value of a repeated beta", "?beta=true&beta=false", "beta=true&beta=false"},
		{"no known name", "?api-version=1", ""},
		{"an empty query", "?", ""},
		{"a query that does not parse", "?%zz", ""},
		{"a bad pair beside beta", "?%zz&beta=true", "beta=true"},
		{"a pair with a semicolon", "?beta=true;x=1", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, e := oneEngine(t)
			resp, body := r.send(http.MethodPost, "/v1/messages"+tt.query, messagesBody(model, false, 4))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", resp.StatusCode, body)
			}
			reqs := e.Requests()
			if len(reqs) != 1 || reqs[0].Query != tt.want {
				t.Fatalf("the engine saw %+v, want the query %q", reqs, tt.want)
			}
			// The log line of the request is written after the reply. Wait for
			// it, then check that it holds no query.
			gatewaytest.Eventually(t, "the log has the line of the messages request", func() bool {
				return strings.Contains(r.logs.String(), "path=/v1/messages")
			})
			if strings.Contains(r.logs.String(), "QUERYMARK") {
				t.Error("the log holds the query of the request")
			}
		})
	}
}

// The credentials of the caller never reach the engine, and the engine gets
// its own key. The key never comes back to the caller.
func TestCallerCredentialsNeverReachTheEngine(t *testing.T) {
	r, e := oneEngine(t)
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4),
		"Authorization", credBearer,
		"X-Api-Key", credAPIKey,
		"Cookie", credCookie,
		"Proxy-Authorization", credProxy,
		"Api-Key", credAPIKey,
		"X-Goog-Api-Key", "CALLER-CREDENTIAL-FIVE",
		"Anthropic-Version", "2023-06-01",
	)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	reqs := e.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the engine saw %d requests", len(reqs))
	}
	h := reqs[0].Header
	if got := h.Get("Authorization"); got != "Bearer "+gatewaytest.Key {
		t.Errorf("the engine got the Authorization header %q, want its own key", got)
	}
	if got := h.Values("Authorization"); len(got) != 1 {
		t.Errorf("the engine got %d Authorization headers", len(got))
	}
	for _, name := range []string{"X-Api-Key", "Api-Key", "X-Goog-Api-Key", "Cookie", "Proxy-Authorization"} {
		if got := h.Values(name); len(got) != 0 {
			t.Errorf("the engine got %s: %q", name, got)
		}
	}
	for name, values := range h {
		for _, v := range values {
			if strings.Contains(v, "CALLER-CREDENTIAL") {
				t.Errorf("the credential of the caller reached the engine in %s", name)
			}
		}
	}
	if got := h.Get("Anthropic-Version"); got != "2023-06-01" {
		t.Errorf("Anthropic-Version = %q: a header of the API must pass", got)
	}
	// The key is not in the answer, and not in a header of it.
	for name, values := range resp.Header {
		for _, v := range values {
			if strings.Contains(v, gatewaytest.Key) {
				t.Errorf("the engine key is in the answer header %s", name)
			}
		}
	}
	if strings.Contains(body, gatewaytest.Key) {
		t.Error("the engine key is in the answer body")
	}
}

// A wrong engine key gives the engine's own 401, and the gateway adds
// nothing to it.
func TestWrongEngineKeyPassesTheEnginesOwn401(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, "wrong-engine-key-0123456789")})

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want the 401 of the engine: %s", resp.StatusCode, body)
	}
	// The same request to the engine itself gives the same answer.
	direct, err := http.NewRequest(http.MethodPost, e.Server.URL+"/v1/chat/completions", strings.NewReader(chatBody(model, false, 4)))
	if err != nil {
		t.Fatal(err)
	}
	direct.Header.Set("Content-Type", "application/json")
	direct.Header.Set("Authorization", "Bearer wrong-engine-key-0123456789")
	want, err := client.Do(direct)
	if err != nil {
		t.Fatal(err)
	}
	defer want.Body.Close()
	wantBody, _ := io.ReadAll(want.Body)
	if body != string(wantBody) {
		t.Errorf("the answer differs from the engine's own:\n got %s\nwant %s", body, wantBody)
	}
	if strings.Contains(body, "wrong-engine-key") {
		t.Error("the answer repeats the key")
	}
}

// A header that belongs to one connection does not go to the engine.
func TestHopByHopRequestHeadersAreNotForwarded(t *testing.T) {
	r, e := oneEngine(t)
	body := chatBody(model, false, 4)
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(r.port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	request := "POST /v1/chat/completions HTTP/1.1\r\n" +
		"Host: 127.0.0.1:" + strconv.Itoa(r.port) + "\r\n" +
		"Content-Type: application/json\r\n" +
		"Content-Length: " + strconv.Itoa(len(body)) + "\r\n" +
		"Connection: keep-alive, X-Named-In-Connection, Upgrade\r\n" +
		"X-Named-In-Connection: secret-of-the-hop\r\n" +
		"Upgrade: websocket\r\n" +
		"Keep-Alive: timeout=5\r\n" +
		"Te: trailers\r\n" +
		"Trailer: X-Late\r\n" +
		"Proxy-Connection: keep-alive\r\n" +
		"X-Forwarded-For: 203.0.113.9\r\n" +
		"X-Forwarded-Host: elsewhere.example\r\n" +
		"X-Forwarded-Proto: https\r\n" +
		"Forwarded: for=203.0.113.9\r\n" +
		"Authorization: " + credBearer + "\r\n" +
		"Connection: close\r\n\r\n" + body
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	reqs := e.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the engine saw %d requests", len(reqs))
	}
	for _, name := range []string{
		"X-Named-In-Connection", "Upgrade", "Keep-Alive", "Te", "Trailer", "Proxy-Connection",
		"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded",
	} {
		if got := reqs[0].Header.Values(name); len(got) != 0 {
			t.Errorf("the engine got %s: %q", name, got)
		}
	}
	if got := reqs[0].Header.Get("Connection"); strings.Contains(strings.ToLower(got), "upgrade") {
		t.Errorf("Connection = %q: the engine must not be asked to switch protocols", got)
	}
}

// A request with a body of unknown length reaches the engine with a length.
func TestChunkedRequestReachesTheEngineWithItsLength(t *testing.T) {
	r, e := oneEngine(t)
	body := chatBody(model, false, 4)
	req, _ := http.NewRequest(http.MethodPost, r.base+"/v1/chat/completions", io.NopCloser(strings.NewReader(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	reqs := e.Requests()
	if len(reqs) != 1 || string(reqs[0].Body) != body {
		t.Fatalf("the engine saw %+v", reqs)
	}
	if got := reqs[0].Header.Get("Content-Length"); got != strconv.Itoa(len(body)) {
		t.Errorf("Content-Length = %q, want %d", got, len(body))
	}
}

// A header of the engine that belongs to its connection does not go to the
// caller.
func TestHopByHopReplyHeadersAreNotForwarded(t *testing.T) {
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Connection", "X-Engine-Hop")
		h.Set("X-Engine-Hop", "secret-of-the-hop")
		h.Set("Keep-Alive", "timeout=1")
		h.Set("Proxy-Authenticate", "Basic realm=engine")
		h.Set("X-Engine-Header", "stays")
		h.Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(odd.Close)
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: odd.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}})
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	if body != `{"ok":true}` {
		t.Errorf("body = %q", body)
	}
	for _, name := range []string{"X-Engine-Hop", "Keep-Alive", "Proxy-Authenticate"} {
		if got := resp.Header.Values(name); len(got) != 0 {
			t.Errorf("the caller got %s: %q", name, got)
		}
	}
	if got := resp.Header.Get("X-Engine-Header"); got != "stays" {
		t.Errorf("X-Engine-Header = %q: an ordinary header must pass", got)
	}
}

// An engine that switches protocols is an upstream failure.
func TestEngineCannotSwitchProtocols(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, req.Body)
				_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			}()
		}
	}()
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: "http://" + ln.Addr().String(), Key: engine.NewSecret(gatewaytest.Key)},
	}})
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, body)
	}
}

// An engine that does not listen gives 502 in the shape of the API, and the
// text holds no key.
func TestUnreachableEngineAnswers502(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	target := gateway.Target{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: url, Key: engine.NewSecret(gatewaytest.Key)},
	}
	r := newRig(t, []gateway.Target{target})

	resp, body := r.send(http.MethodPost, "/v1/chat/completions?secret=QUERY-SECRET", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "upstream_unreachable" {
		t.Errorf("code = %q", code)
	}
	resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4))
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, body)
	}
	if _, typ := anthropicError(t, body); typ != "api_error" {
		t.Errorf("type = %q", typ)
	}
	if strings.Contains(r.logs.String(), "QUERY-SECRET") {
		t.Error("the log holds the query of the request")
	}
}

// A target without a usable key is not a target: the engine gets nothing,
// and the log tells it once.
func TestTargetWithoutAUsableKeyIsNotUsed(t *testing.T) {
	for name, key := range map[string]engine.Secret{
		"no key":     {},
		"masked key": engine.NewSecret(engine.Mask),
	} {
		t.Run(name, func(t *testing.T) {
			e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
			target := targetOf("inst-1", model, e, gatewaytest.Key)
			target.Endpoint.Key = key
			r := newRig(t, []gateway.Target{target})
			for range 3 {
				resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
				if resp.StatusCode != http.StatusBadGateway {
					t.Fatalf("status = %d, want 502: %s", resp.StatusCode, body)
				}
				if _, _, code := openAIError(t, body); code != "upstream_unreachable" {
					t.Errorf("code = %q", code)
				}
			}
			if got := len(e.Requests()); got != 0 {
				t.Errorf("the engine saw %d requests", got)
			}
			if got := strings.Count(r.logs.String(), "cannot use an instance"); got != 1 {
				t.Errorf("the log tells the problem %d times, want once", got)
			}
		})
	}
}

// The gateway connects to loopback only, whatever a target says.
func TestGatewayDoesNotConnectBeyondLoopback(t *testing.T) {
	target := gateway.Target{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		// A documentation address: no packet may leave for it.
		Endpoint: engine.Endpoint{BaseURL: "http://192.0.2.1:9", Key: engine.NewSecret(gatewaytest.Key)},
	}
	r := newRig(t, []gateway.Target{target})
	start := time.Now()
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", resp.StatusCode, body)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the refusal took %v: the gateway tried to connect", took)
	}
}

// A redirect of an engine is not followed.
func TestRedirectOfTheEngineIsNotFollowed(t *testing.T) {
	var followed bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	t.Cleanup(other.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: redirecting.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}})
	resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusTemporaryRedirect || followed {
		t.Errorf("status = %d, followed = %v: the gateway must pass the redirect on and not follow it", resp.StatusCode, followed)
	}
}

// A server timeout must not cut a stream: the proxy clears the write deadline
// of the connection before it streams.
func TestStreamClearsTheWriteDeadline(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)})

	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody(model, false, 4)))
	r.gw.Internal().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if len(w.deadlines) == 0 || !w.deadlines[len(w.deadlines)-1].IsZero() {
		t.Errorf("write deadlines set = %v, want the last to be the zero time", w.deadlines)
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineWriter) SetWriteDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, t)
	return nil
}
