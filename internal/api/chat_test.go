package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

type oneTarget struct{ t gateway.Target }

func (o oneTarget) Targets() []gateway.Target { return []gateway.Target{o.t} }

const chatModel = "mirepoix-9b"

func chatRequestBody(stream bool) string {
	s := "false"
	if stream {
		s = "true"
	}
	return `{"model":"` + chatModel + `","stream":` + s + `,"max_tokens":6,"messages":[{"role":"user","content":"hello"}]}`
}

// chatServer serves the whole handler chain of the control API on a real
// loopback port, with the gateway behind its chat route. The change functions
// set more options of the gateway.
func chatServer(t *testing.T, e *gatewaytest.Engine, writeTimeout time.Duration, change ...func(*gateway.Options)) (*harness, string) {
	t.Helper()
	opts := gateway.Options{Logger: slog.New(slog.DiscardHandler), Targets: oneTarget{gateway.Target{
		InstanceID: "inst-1", ModelID: chatModel, Names: []string{chatModel},
		Endpoint: engine.Endpoint{BaseURL: e.Server.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}}}
	for _, c := range change {
		c(&opts)
	}
	gw, err := gateway.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	h := newHarness(t, func(o *Options) {
		o.ControlPort = port
		o.Services.Chat = gw.Internal()
	})
	ts := httptest.NewUnstartedServer(h.srv.Handler())
	ts.Listener.Close()
	ts.Listener = ln
	ts.Config.WriteTimeout = writeTimeout
	ts.Start()
	t.Cleanup(ts.Close)
	return h, "http://127.0.0.1:" + strconv.Itoa(port)
}

func postChat(ctx context.Context, t *testing.T, base, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		t.Fatalf("send the request: %v", err)
	}
	return resp
}

// A stream passes through the whole chain of the control API chunk by chunk,
// also when the server has a write timeout. The token of the workbench never
// reaches the engine.
func TestChatStreamsThroughTheControlAPI(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	h, base := chatServer(t, e, 300*time.Millisecond)

	e.Clock.Allow(1)
	resp := postChat(context.Background(), t, base, h.token, chatRequestBody(true))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q", ct)
	}
	br := bufio.NewReader(resp.Body)
	first := make(chan string, 1)
	go func() {
		var sb strings.Builder
		for {
			line, err := br.ReadString('\n')
			sb.WriteString(line)
			if err != nil || line == "\n" {
				first <- sb.String()
				return
			}
		}
	}()
	select {
	case ev := <-first:
		if !strings.HasPrefix(ev, "data: ") {
			t.Errorf("first event = %q", ev)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first event did not arrive while the engine waits")
	}
	if e.Fake.Stats().Running != 1 {
		t.Error("the engine has finished already: the stream was not passed on as it came")
	}
	// The write timeout of the server passes while the stream waits.
	time.Sleep(450 * time.Millisecond)
	e.Clock.Allow(100)
	rest, err := io.ReadAll(br)
	if err != nil || !strings.Contains(string(rest), "data: [DONE]") {
		t.Fatalf("the stream did not end well: %v\n%s", err, rest)
	}

	reqs := e.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("the engine saw %+v", reqs)
	}
	if got := reqs[0].Header.Get("Authorization"); got != "Bearer "+gatewaytest.Key {
		t.Error("the engine did not get its own key")
	}
	for name, values := range reqs[0].Header {
		for _, v := range values {
			if strings.Contains(v, h.token) {
				t.Errorf("the admin token reached the engine in %s", name)
			}
		}
	}
	if strings.Contains(h.logs.String(), gatewaytest.Key) || strings.Contains(h.logs.String(), "hello") {
		t.Error("the log holds a key or a prompt")
	}
}

// A caller that goes away ends the request to the engine.
func TestChatDisconnectReachesTheEngine(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	h, base := chatServer(t, e, 0)
	e.Clock.Allow(1)
	ctx, cancel := context.WithCancel(context.Background())
	resp := postChat(ctx, t, base, h.token, chatRequestBody(true))
	defer resp.Body.Close()
	_, _ = bufio.NewReader(resp.Body).ReadString('\n')
	cancel()
	gatewaytest.Eventually(t, "the engine sees its request end", func() bool { return e.Fake.Stats().Cancelled == 1 })
}

// The route has the checks of the control API: a token, and JSON.
func TestChatRouteKeepsTheControlChecks(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	e.Clock.Free()
	h, _ := chatServer(t, e, 0)
	body := chatRequestBody(false)

	rec := h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withJSON(body)))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	rec = h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token), withBody("text/plain", body)))
	wantError(t, rec, http.StatusUnsupportedMediaType, apitypes.CodeUnsupportedMediaType)
	rec = h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token), withJSON(body), withHeader("Origin", "https://evil.example")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	rec = h.serve(request(http.MethodGet, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token)))
	wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
	if got := len(e.Requests()); got != 0 {
		t.Fatalf("the engine saw %d refused requests", got)
	}

	rec = h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token), withJSON(body)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"chat.completion"`) {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := h.srv.meta.Features; len(got) == 0 || !containsString(got, "chat") {
		t.Errorf("features = %v, want chat", got)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Without the service the route answers 503 not_available.
func TestChatRouteWithoutTheService(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodPost, "/api/v1/chat/completions", withBearer(h.token), withJSON(chatRequestBody(false))))
	info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if info.Detail["feature"] != "chat" {
		t.Errorf("detail = %v", info.Detail)
	}
	if containsString(h.srv.meta.Features, "chat") {
		t.Error("Meta.Features names chat without the service")
	}
}

// The route hands the gateway the path of the engine contract and no
// credential of the workbench.
func TestChatRouteRewritesPathAndDropsCredentials(t *testing.T) {
	var (
		mu  sync.Mutex
		got *http.Request
	)
	h := newHarness(t, func(o *Options) {
		o.Services.Chat = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got = r
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})
	})
	h.serve(request(http.MethodPost, "/api/v1/chat/completions", withBearer(h.token), withJSON("{}"), withHeader("Cookie", "a=b")))
	mu.Lock()
	defer mu.Unlock()
	if got == nil || got.URL.Path != "/v1/chat/completions" || got.Header.Get("Authorization") != "" || got.Header.Get("Cookie") != "" {
		t.Fatalf("the service got %+v", got)
	}
}

// The route passes the request field of the prompt report unchanged, so the
// engine sees what the workbench sent.
func TestChatRouteKeepsReturnProgress(t *testing.T) {
	const body = `{"model":"m","stream":true,"return_progress":true,"messages":[{"role":"user","content":"hi"}]}`
	var (
		mu  sync.Mutex
		got string
	)
	h := newHarness(t, func(o *Options) {
		o.Services.Chat = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			got = string(data)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})
	})
	h.serve(request(http.MethodPost, "/api/v1/chat/completions", withBearer(h.token), withJSON(body)))
	mu.Lock()
	defer mu.Unlock()
	if got != body {
		t.Errorf("the service got %s, want the body unchanged", got)
	}
}

// imageChatBody returns a chat body of exactly size bytes. Its one message
// has an image part whose data URL fills the rest of the body.
func imageChatBody(size int) string {
	head := `{"model":"` + chatModel + `","stream":false,"max_tokens":6,"messages":[{"role":"user","content":[{"type":"text","text":"what is in this picture"},{"type":"image_url","image_url":{"url":"data:image/png;base64,`
	tail := `"}}]}]}`
	return head + strings.Repeat("A", size-len(head)-len(tail)) + tail
}

// A chat with an image of 2 MiB reaches the engine whole. The body is read
// through the handler of the workbench with a recorder, which has no
// connection: the limit under test is the one of the gateway.
func TestChatTakesAnImage(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key, func(c *fake.Config) { c.Vision = true })
	e.Clock.Free()
	h, _ := chatServer(t, e, 0, func(o *gateway.Options) { o.BodyLimit = 2 << 20 })
	body := imageChatBody(2 << 20)

	rec := h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token), withJSON(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	reqs := e.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the engine got %d requests, want 1", len(reqs))
	}
	if got := string(reqs[0].Body); got != body {
		t.Fatalf("the engine got a body of %d bytes, want the whole body of %d bytes", len(got), len(body))
	}
}

// A chat body of one byte more than the limit is 413 in the shape of the
// OpenAI API, with a length and with a chunked body. The engine sees nothing.
func TestChatBodyOverTheLimitIs413(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	e.Clock.Free()
	h, _ := chatServer(t, e, 0, func(o *gateway.Options) { o.BodyLimit = 2 << 20 })
	body := imageChatBody(2<<20 + 1)

	for _, chunked := range []bool{false, true} {
		req := request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withBearer(h.token), withJSON(body))
		if chunked {
			req.ContentLength = -1
		}
		rec := h.serve(req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked=%v: status = %d: %s", chunked, rec.Code, rec.Body)
		}
		var answer struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatalf("chunked=%v: the answer is not JSON: %v", chunked, err)
		}
		if answer.Error.Code != "body_too_large" || answer.Error.Type == "" {
			t.Errorf("chunked=%v: error = %+v, want code body_too_large with a type", chunked, answer.Error)
		}
	}
	if got := len(e.Requests()); got != 0 {
		t.Fatalf("the engine saw %d requests of a body over the limit", got)
	}
}

// A large chat body still needs a session: the control checks run before the
// gateway reads it.
func TestALargeChatBodyNeedsASession(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	e.Clock.Free()
	h, _ := chatServer(t, e, 0)
	rec := h.serve(request(http.MethodPost, "/api/v1/chat/completions", withHost(h.host), withJSON(imageChatBody(2<<20))))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if got := len(e.Requests()); got != 0 {
		t.Fatalf("the engine saw %d refused requests", got)
	}
}
