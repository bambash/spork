package gateway_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

func twoEngines(t *testing.T) (*rig, *gatewaytest.Engine, *gatewaytest.Engine) {
	t.Helper()
	a := gatewaytest.NewEngine(t, "alpha-7b", "key-of-engine-a-0123456789")
	b := gatewaytest.NewEngine(t, "beta-3b", "key-of-engine-b-0123456789")
	a.Clock.Free()
	b.Clock.Free()
	r := newRig(t, []gateway.Target{
		targetOf("inst-a", "alpha-7b", a, "key-of-engine-a-0123456789"),
		targetOf("inst-b", "beta-3b", b, "key-of-engine-b-0123456789"),
	})
	return r, a, b
}

// The model field picks the instance, by served name or by model ID, and
// each engine gets its own key.
func TestRoutingByModelField(t *testing.T) {
	r, a, b := twoEngines(t)
	tests := []struct {
		model string
		want  *gatewaytest.Engine
		key   string
	}{
		{"alpha-7b", a, "key-of-engine-a-0123456789"},
		{"org/alpha-7b", a, "key-of-engine-a-0123456789"},
		{"beta-3b", b, "key-of-engine-b-0123456789"},
		{"org/beta-3b", b, "key-of-engine-b-0123456789"},
	}
	for _, tt := range tests {
		before := len(tt.want.Requests())
		resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(tt.model, false, 4))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", tt.model, resp.StatusCode, body)
		}
		reqs := tt.want.Requests()
		if len(reqs) != before+1 {
			t.Fatalf("%s: the expected engine saw %d new requests", tt.model, len(reqs)-before)
		}
		if got := reqs[len(reqs)-1].Header.Get("Authorization"); got != "Bearer "+tt.key {
			t.Errorf("%s: the engine got a key that is not its own", tt.model)
		}
	}
	if len(a.Requests()) != 2 || len(b.Requests()) != 2 {
		t.Errorf("a saw %d, b saw %d requests, want 2 each", len(a.Requests()), len(b.Requests()))
	}
}

// With no model field, one instance takes the request.
func TestNoModelFieldWithOneInstance(t *testing.T) {
	r, e := oneEngine(t)
	for _, body := range []string{`{"messages":[{"role":"user","content":"hi"}]}`, `{"model_x":"a","messages":[{"role":"user","content":"hi"}]}`} {
		resp, out := r.send(http.MethodPost, "/v1/chat/completions", body)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d: %s", resp.StatusCode, out)
		}
	}
	if got := len(e.Requests()); got != 2 {
		t.Errorf("the engine saw %d requests, want 2", got)
	}
}

// Every error that the gateway makes has the shape of its API and a code.
func TestGatewayErrors(t *testing.T) {
	type setup func(t *testing.T) *rig
	one := func(t *testing.T) *rig { r, _ := oneEngine(t); return r }
	two := func(t *testing.T) *rig { r, _, _ := twoEngines(t); return r }
	none := func(t *testing.T) *rig {
		r, _ := oneEngine(t)
		r.targets.set()
		return r
	}
	tests := []struct {
		name   string
		setup  setup
		body   string
		status int
		code   string
		anth   string
	}{
		{"no model is running", none, chatBody(model, false, 4), 503, "no_model_running", "overloaded_error"},
		{"no model is running and none is named", none, `{}`, 503, "no_model_running", "overloaded_error"},
		{"the name is unknown", one, chatBody("nobody-1b", false, 4), 404, "model_not_found", "not_found_error"},
		{"the name has another case", one, chatBody("Mirepoix-9B", false, 4), 404, "model_not_found", "not_found_error"},
		{"the name is empty", one, chatBody("", false, 4), 404, "model_not_found", "not_found_error"},
		{"no name and two instances", two, `{"messages":[]}`, 400, "invalid_request", "invalid_request_error"},
		{"the body is not JSON", one, `{"model":`, 400, "invalid_request", "invalid_request_error"},
		{"the body is an array", one, `[1,2]`, 400, "invalid_request", "invalid_request_error"},
		{"the body is a text", one, `"mirepoix-9b"`, 400, "invalid_request", "invalid_request_error"},
		{"the body is empty", one, ``, 400, "invalid_request", "invalid_request_error"},
		{"the body has trailing text", one, `{"model":"mirepoix-9b"} x`, 400, "invalid_request", "invalid_request_error"},
		{"the model is a number", one, `{"model":5}`, 400, "invalid_request", "invalid_request_error"},
		{"the model is null", one, `{"model":null}`, 400, "invalid_request", "invalid_request_error"},
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, tt := range tests {
			t.Run(tt.name+" "+path, func(t *testing.T) {
				r := tt.setup(t)
				// An empty body is a body with a type: send the header by hand.
				resp, body := r.send(http.MethodPost, path, tt.body, "Content-Type", "application/json")
				if resp.StatusCode != tt.status {
					t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tt.status, body)
				}
				if path == "/v1/messages" {
					msg, typ := anthropicError(t, body)
					if typ != tt.anth || msg == "" {
						t.Errorf("type = %q, message = %q, want type %q", typ, msg, tt.anth)
					}
					return
				}
				msg, _, code := openAIError(t, body)
				if code != tt.code || msg == "" {
					t.Errorf("code = %q, message = %q, want code %q", code, msg, tt.code)
				}
				if strings.Contains(msg, "!") {
					t.Errorf("message %q has an exclamation mark", msg)
				}
			})
		}
	}
}

// The Anthropic shape covers the tree under /v1/messages, also for a path
// that the gateway refuses.
func TestAnthropicShapeCoversTheMessagesTree(t *testing.T) {
	r, _ := oneEngine(t)
	resp, body := r.send(http.MethodGet, "/v1/messages", "")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	anthropicError(t, body)
	resp, body = r.send(http.MethodPost, "/v1/messages/batches", chatBody(model, false, 4))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	anthropicError(t, body)
	_, body = r.send(http.MethodGet, "/v1/messagesx", "")
	openAIError(t, body)
}

// An engine's own error passes unchanged, whatever shape the gateway uses.
func TestEngineErrorPassesUnchanged(t *testing.T) {
	r, e := oneEngine(t)
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", `{"model":"mirepoix-9b","messages":[]}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	if len(e.Requests()) != 1 {
		t.Fatal("the request did not reach the engine")
	}
	if !strings.Contains(body, "messages must hold at least one message") {
		t.Errorf("the body is not the engine's own: %s", body)
	}
}

// The body limit is exact: the limit itself passes, one byte more is 413 and
// reaches no engine.
func TestBodyLimitAtTheExactByte(t *testing.T) {
	const limit = 400
	pad := func(total int) string {
		base := `{"model":"mirepoix-9b","messages":[{"role":"user","content":"` + promptMarker + `"}],"max_tokens":3,"pad":"`
		return base + strings.Repeat("x", total-len(base)-2) + `"}`
	}
	r, e := oneEngine(t, func(o *gateway.Options) { o.BodyLimit = limit })

	body := pad(limit)
	if len(body) != limit {
		t.Fatalf("test body has %d bytes", len(body))
	}
	resp, out := r.send(http.MethodPost, "/v1/chat/completions", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a body of %d bytes: status = %d: %s", limit, resp.StatusCode, out)
	}
	if got := len(e.Requests()); got != 1 {
		t.Fatalf("the engine saw %d requests", got)
	}

	for _, chunked := range []bool{false, true} {
		over := pad(limit + 1)
		var reader io.Reader = strings.NewReader(over)
		if chunked {
			// No length is known, so the limit is found while it is read.
			reader = io.MultiReader(strings.NewReader(over))
		}
		req, _ := http.NewRequest(http.MethodPost, r.base+"/v1/chat/completions", reader)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("chunked=%v: %v", chunked, err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked=%v: status = %d, want 413", chunked, resp.StatusCode)
		}
		if _, _, code := openAIError(t, string(data)); code != "body_too_large" {
			t.Errorf("code = %q", code)
		}
	}
	// In the Anthropic shape.
	_, out = r.send(http.MethodPost, "/v1/messages", pad(limit+1))
	if _, typ := anthropicError(t, out); typ != "request_too_large" {
		t.Errorf("type = %q", typ)
	}
	if got := len(e.Requests()); got != 1 {
		t.Errorf("the engine saw %d requests, want only the one under the limit", got)
	}
}

func TestDefaultBodyLimitIs64MiB(t *testing.T) {
	if gateway.DefaultBodyLimit != 64<<20 {
		t.Errorf("DefaultBodyLimit = %d", gateway.DefaultBodyLimit)
	}
}

// The internal handler skips the checks of the public listener and nothing
// else: it still removes the credentials.
func TestInternalHandlerSkipsOnlyTheListenerChecks(t *testing.T) {
	r, e := oneEngine(t)
	req := httptest.NewRequest(http.MethodPost, "http://workbench.invalid/v1/chat/completions",
		bytes.NewReader([]byte(chatBody(model, false, 4))))
	req.Header.Set("Origin", "https://elsewhere.example")
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", credBearer)
	req.Header.Set("Cookie", credCookie)
	rec := httptest.NewRecorder()
	r.gw.Internal().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	reqs := e.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the engine saw %d requests", len(reqs))
	}
	if got := reqs[0].Header.Get("Authorization"); got != "Bearer "+gatewaytest.Key {
		t.Errorf("the engine got the Authorization header %q", got)
	}
	if reqs[0].Header.Get("Cookie") != "" {
		t.Error("the cookie reached the engine")
	}
	// The allow-list holds here too.
	rec = httptest.NewRecorder()
	r.gw.Internal().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /metrics: status = %d, want 404", rec.Code)
	}
	if got := len(e.Requests()); got != 1 {
		t.Errorf("the engine saw %d requests", got)
	}
}

// The public handler refuses every host before Serve has told it what it
// holds.
func TestHandlerRefusesEveryHostBeforeServe(t *testing.T) {
	gw, err := gateway.New(gateway.Options{Targets: &staticTargets{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127.0.0.1:7775", "localhost:7775", ""} {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		gw.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("host %q: status = %d, want 403", host, rec.Code)
		}
	}
}

// Shutdown waits for a running stream until its time is over and then closes
// it. Serve then returns nil.
func TestShutdownClosesAStreamAfterTheGracePeriod(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)})
	e.Clock.Allow(1)
	resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody(model, true, 8))
	defer resp.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := r.gw.Shutdown(ctx)
	if err == nil {
		t.Error("Shutdown returned nil while a stream was running")
	}
	if got := <-r.done; got != nil {
		t.Errorf("Serve returned %v", got)
	}
	r.done <- nil
	// The listener is closed.
	if _, err := http.Get(r.base + "/health"); err == nil {
		t.Error("the gateway still answers after Shutdown")
	}
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("the stream ended as if it were complete")
	}
}

// No line of the log holds a prompt, a reply, a header value or a key, and
// each request has one line with the facts.
func TestLogHoldsNumbersOnly(t *testing.T) {
	r, _ := oneEngine(t)
	resp, body := r.send(http.MethodPost, "/v1/chat/completions?q=QUERY-VALUE", chatBody(model, false, 4),
		"Authorization", credBearer, "Cookie", credCookie, "X-Api-Key", credAPIKey)
	if resp.StatusCode != http.StatusOK {
		t.Fatal(body)
	}
	r.send(http.MethodGet, "/secret-path-PATH-VALUE", "")
	r.send(http.MethodGet, "/v1/models", "")
	// The gateway writes the line of a request after the handler returns, and
	// the proxy flushes the reply before that, so the line can follow the reply.
	gatewaytest.Eventually(t, "the log has the line of the chat request", func() bool {
		return strings.Contains(r.logs.String(), "path=/v1/chat/completions")
	})
	log := r.logs.String()

	lines := strings.Split(strings.TrimSpace(log), "\n")
	var chat string
	for _, l := range lines {
		if strings.Contains(l, "/v1/chat/completions") {
			chat = l
		}
	}
	for _, want := range []string{"method=POST", "path=/v1/chat/completions", "instance=inst-1", "status=200", "duration=", "bytes_out="} {
		if !strings.Contains(chat, want) {
			t.Errorf("the log line %q lacks %s", chat, want)
		}
	}
	// A reply of the engine is a few words of its text. Take them from it.
	words := strings.Fields(strings.SplitN(strings.SplitN(body, `"content":"`, 2)[1], `"`, 2)[0])
	for _, bad := range []string{"QUERY-VALUE", "PATH-VALUE", words[0] + " " + words[1], "tell me a story"} {
		if strings.Contains(log, bad) {
			t.Errorf("the log holds %q:\n%s", bad, log)
		}
	}
}
