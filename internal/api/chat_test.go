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
	return chatServerWithBodyTime(t, e, writeTimeout, bodyTime, change...)
}

// chatServerWithBodyTime is chatServer with the body time of the control
// listener set to limit.
func chatServerWithBodyTime(t *testing.T, e *gatewaytest.Engine, writeTimeout, limit time.Duration, change ...func(*gateway.Options)) (*harness, string) {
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
	h.srv.bodyTime = limit
	ts := httptest.NewUnstartedServer(h.srv.Handler())
	ts.Listener.Close()
	ts.Listener = ln
	ts.Config.WriteTimeout = writeTimeout
	ts.Start()
	t.Cleanup(ts.Close)
	return h, "http://127.0.0.1:" + strconv.Itoa(port)
}

// bodyWrapped reports whether the checks wrap the body of a POST to the path
// with timedBody. The probe runs the checks alone, with a JSON body.
func bodyWrapped(h *harness, path string) bool {
	wrapped := false
	probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, wrapped = r.Body.(timedBody)
	})
	req := request(http.MethodPost, path, withJSON(chatRequestBody(false)))
	h.srv.checkBody(probe).ServeHTTP(httptest.NewRecorder(), req)
	return wrapped
}

// requestLine returns the request record of the path in the log, or "".
func requestLine(log, path string) string {
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "msg=request") && strings.Contains(line, "path="+path+" ") {
			return line
		}
	}
	return ""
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
	// A client that left gets no broken-reply record: nothing failed.
	gatewaytest.Eventually(t, "the request log has the request", func() bool {
		return requestLine(h.logs.String(), "/api/v1/chat/completions") != ""
	})
	if strings.Contains(h.logs.String(), "reply_aborted") {
		t.Errorf("a client that left is logged as a broken reply: %s", h.logs.String())
	}
}

// A reply that breaks off after its head is logged as 502 with the code
// reply_aborted, at WARN. The client saw the head only.
func TestABrokenChatReplyIsLoggedAsBroken(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"id\":\"x\"}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(broken.Close)
	h, base := chatServer(t, &gatewaytest.Engine{Server: broken}, 0)

	resp := postChat(context.Background(), t, base, h.token, chatRequestBody(true))
	// The reply breaks off, so reading it fails. The failure is expected.
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	gatewaytest.Eventually(t, "the request log has the broken reply", func() bool {
		return requestLine(h.logs.String(), "/api/v1/chat/completions") != ""
	})
	line := requestLine(h.logs.String(), "/api/v1/chat/completions")
	for _, want := range []string{"level=WARN", "status=502", "code=reply_aborted"} {
		if !strings.Contains(line, want) {
			t.Errorf("the record lacks %q: %s", want, line)
		}
	}
}

// stoppableFleet holds one model that stays loaded. Only Targets is called:
// load on demand is off, so a request for the loaded model asks for nothing
// else from the fleet.
type stoppableFleet struct {
	gateway.Fleet
	targets []gateway.Target
}

func (f stoppableFleet) Targets() []gateway.Target { return f.targets }

// A chat reply that the stop of Spork cuts after its first bytes has one code
// in each log. The gateway log has gateway_stopping. The control log sees only
// the broken connection, so it has reply_aborted. The test pins both codes.
func TestAChatReplyCutByTheStopHasACodeInEachLog(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"object":"chat`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(upstream.Close)

	gwLogs := &logBuffer{}
	var d *gateway.Demand
	h, base := chatServer(t, &gatewaytest.Engine{Server: upstream}, 0, func(o *gateway.Options) {
		var err error
		d, err = gateway.NewDemand(gateway.DemandOptions{
			Fleet:  stoppableFleet{targets: o.Targets.Targets()},
			Logger: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatal(err)
		}
		o.Targets = d
		o.Logger = slog.New(slog.NewTextHandler(gwLogs, nil))
	})

	resp := postChat(context.Background(), t, base, h.token, chatRequestBody(false))
	defer resp.Body.Close()
	head := make([]byte, 15)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatalf("read the first part of the reply: %v", err)
	}
	if n := d.CutAll(); n != 1 {
		t.Errorf("CutAll cut %d requests, want 1", n)
	}
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("the cut reply ended without an error")
	}

	gatewaytest.Eventually(t, "the control log has the broken reply", func() bool {
		return requestLine(h.logs.String(), "/api/v1/chat/completions") != ""
	})
	control := requestLine(h.logs.String(), "/api/v1/chat/completions")
	for _, want := range []string{"level=WARN", "status=502", "code=reply_aborted"} {
		if !strings.Contains(control, want) {
			t.Errorf("the control record lacks %q: %s", want, control)
		}
	}

	gatewaytest.Eventually(t, "the gateway log has the request", func() bool {
		return strings.Contains(gwLogs.String(), `msg="gateway request"`)
	})
	var gwLine string
	for _, line := range strings.Split(gwLogs.String(), "\n") {
		if strings.Contains(line, `msg="gateway request"`) {
			gwLine = line
		}
	}
	if !strings.Contains(gwLine, "code=gateway_stopping") {
		t.Errorf("the gateway record lacks code=gateway_stopping: %s", gwLine)
	}
	if strings.Contains(gwLogs.String(), "reply_aborted") {
		t.Errorf("the gateway log has reply_aborted: %s", gwLogs.String())
	}
}

// The chat route keeps the limit of the gateway. A body that pauses for
// longer than the limit of the control listener still gets its reply.
func TestChatBodyKeepsTheGatewayLimit(t *testing.T) {
	e := gatewaytest.NewEngine(t, chatModel, gatewaytest.Key)
	e.Clock.Free()
	h, base := chatServerWithBodyTime(t, e, 0, 200*time.Millisecond)
	body := chatRequestBody(false)

	// The chat body must not get the control listener's wrapper, which would
	// add the control limit's clearing to the gateway's own. A route that is
	// not chat must get it, so the probe itself is checked.
	if bodyWrapped(h, chatRoutePath) {
		t.Errorf("the chat body is wrapped in timedBody, want the gateway's limit alone")
	}
	if !bodyWrapped(h, "/api/v1/test/echo") {
		t.Errorf("a route that is not chat is not wrapped; the probe is wrong")
	}

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pr.Close() })
	go func() {
		_, _ = io.WriteString(pw, body[:20])
		// The pause is longer than the limit of the control listener. Only
		// the limit of the gateway may let the rest of the body through.
		time.Sleep(time.Second)
		_, _ = io.WriteString(pw, body[20:])
		_ = pw.Close()
	}()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/api/v1/chat/completions", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the chat request failed: %v", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(answer), `"chat.completion"`) {
		t.Fatalf("status = %d: %s", resp.StatusCode, answer)
	}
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
