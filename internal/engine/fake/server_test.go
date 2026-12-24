package fake

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// wireHealth is the health reply as a client reads it.
type wireHealth struct {
	Status        string   `json:"status"`
	Progress      *float64 `json:"progress"`
	Model         string   `json:"model"`
	ContextLength int      `json:"context_length"`
	Error         string   `json:"error"`
}

// health asks for the health with no key.
func health(t *testing.T, srv *Server) (int, wireHealth) {
	t.Helper()
	rec := call(t, srv, http.MethodGet, "/health", nil)
	return rec.Code, into[wireHealth](t, rec.Body.Bytes())
}

// keyedRoutes are the routes that need the key.
func keyedRoutes() []struct{ method, path string } {
	return []struct{ method, path string }{
		{http.MethodGet, "/v1/models"},
		{http.MethodGet, "/metrics"},
		{http.MethodPost, "/v1/chat/completions"},
		{http.MethodPost, "/v1/completions"},
		{http.MethodPost, "/v1/messages"},
		{http.MethodPost, "/v1/messages/count_tokens"},
		{http.MethodGet, "/v1/no-such-route"},
	}
}

func TestNewServerChecksItsConfig(t *testing.T) {
	valid := func() Config {
		return Config{Model: testModel, Key: engine.NewSecret(testKey)}
	}
	srv, err := NewServer(valid())
	if err != nil {
		t.Fatalf("a config with a model and a key was refused: %v", err)
	}
	defer srv.Close()
	if srv.cfg.ContextLength != DefaultContextLength || srv.cfg.Speed != DefaultSpeed ||
		srv.cfg.PromptSpeed != DefaultPromptSpeed || srv.cfg.Slots != DefaultSlots || srv.cfg.Fail != FailNone {
		t.Errorf("the defaults were not applied: %+v", srv.cfg)
	}

	bad := map[string]func(c *Config){
		"no model":              func(c *Config) { c.Model = "" },
		"no key":                func(c *Config) { c.Key = engine.Secret{} },
		"a masked key":          func(c *Config) { c.Key = engine.NewSecret(engine.Mask) },
		"a tiny context":        func(c *Config) { c.ContextLength = 8 },
		"a negative context":    func(c *Config) { c.ContextLength = -1 },
		"a negative load time":  func(c *Config) { c.LoadTime = -time.Second },
		"a negative crash time": func(c *Config) { c.CrashAfter = -time.Second },
		"a negative speed":      func(c *Config) { c.Speed = -1 },
		"a speed without end":   func(c *Config) { c.Speed = math.Inf(1) },
		"a speed that is no number": func(c *Config) {
			c.Speed = math.NaN()
		},
		"a negative prompt speed": func(c *Config) { c.PromptSpeed = -5 },
		"negative slots":          func(c *Config) { c.Slots = -1 },
		"an unknown failure":      func(c *Config) { c.Fail = "explode" },
	}
	for name, change := range bad {
		cfg := valid()
		change(&cfg)
		if srv, err := NewServer(cfg); err == nil {
			srv.Close()
			t.Errorf("%s: the config was accepted", name)
		}
	}
}

func TestRefuseFailureRefusesTheSettings(t *testing.T) {
	_, err := NewServer(Config{Model: testModel, Key: engine.NewSecret(testKey), Fail: FailRefuse})
	if !errors.Is(err, ErrRefused) {
		t.Errorf("error = %v, want ErrRefused", err)
	}
}

func TestHealthMovesFromNotReadyToReady(t *testing.T) {
	srv, clock := newServer(t, nil)
	half := 0.5
	steps := []struct {
		at         time.Duration
		wantStatus int
		wantState  string
		progress   *float64
	}{
		{0, http.StatusServiceUnavailable, "starting", nil},
		{testLoad/10 - time.Millisecond, http.StatusServiceUnavailable, "starting", nil},
		{testLoad / 10, http.StatusServiceUnavailable, "loading", new(float64)},
		{testLoad/10 + (testLoad-testLoad/10)/2, http.StatusServiceUnavailable, "loading", &half},
		{testLoad - time.Millisecond, http.StatusServiceUnavailable, "loading", nil},
		{testLoad, http.StatusOK, "ok", nil},
		{testLoad + time.Hour, http.StatusOK, "ok", nil},
	}
	last := -1.0
	var elapsed time.Duration
	for _, step := range steps {
		clock.Advance(step.at - elapsed)
		elapsed = step.at
		status, reply := health(t, srv)
		if status != step.wantStatus || reply.Status != step.wantState {
			t.Fatalf("after %v: %d %q, want %d %q", step.at, status, reply.Status, step.wantStatus, step.wantState)
		}
		if step.progress != nil {
			if reply.Progress == nil || math.Abs(*reply.Progress-*step.progress) > 1e-9 {
				t.Errorf("after %v: progress = %v, want %v", step.at, reply.Progress, *step.progress)
			}
		}
		switch reply.Status {
		case "starting":
			if reply.Progress != nil {
				t.Errorf("after %v: a starting engine reports the progress %v", step.at, *reply.Progress)
			}
		default:
			if reply.Progress == nil || *reply.Progress < last || *reply.Progress > 1 {
				t.Fatalf("after %v: progress = %v, want a number from %v to 1", step.at, reply.Progress, last)
			}
			last = *reply.Progress
		}
		if reply.Status == "ok" && (reply.Model != testModel || reply.ContextLength != 4096 || *reply.Progress != 1) {
			t.Errorf("after %v: the ready reply is %+v", step.at, reply)
		}
	}
}

func TestHealthNeedsNoKeyAndTakesGetOnly(t *testing.T) {
	srv, _ := readyServer(t, nil)
	if rec := call(t, srv, http.MethodGet, "/health", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /health with no key: status %d", rec.Code)
	}
	if rec := call(t, srv, http.MethodHead, "/health", nil); rec.Code != http.StatusOK {
		t.Errorf("HEAD /health: status %d", rec.Code)
	}
	rec := call(t, srv, http.MethodPost, "/health", "{}")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST /health: status %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestARequestWithoutTheKeyIsRefused(t *testing.T) {
	credentials := []struct {
		name    string
		headers []string
		allowed bool
	}{
		{"no credentials", nil, false},
		{"a wrong bearer token", []string{"Authorization", "Bearer not-the-key-0123456789"}, false},
		{"the key with another scheme", []string{"Authorization", "Basic " + testKey}, false},
		{"the key with no scheme", []string{"Authorization", testKey}, false},
		{"an empty bearer token", []string{"Authorization", "Bearer "}, false},
		{"the start of the key", []string{"Authorization", "Bearer " + testKey[:20]}, false},
		{"a wrong x-api-key", []string{"x-api-key", "not-the-key-0123456789"}, false},
		{"the right token and a wrong x-api-key", []string{"Authorization", "Bearer " + testKey, "x-api-key", "wrong"}, false},
		{"a wrong token and the right x-api-key", []string{"Authorization", "Bearer wrong", "x-api-key", testKey}, false},
		{"the key as a bearer token", []string{"Authorization", "Bearer " + testKey}, true},
		{"the key as x-api-key", []string{"x-api-key", testKey}, true},
		{"the key in both headers", []string{"Authorization", "Bearer " + testKey, "x-api-key", testKey}, true},
	}
	// The key is checked before everything else, also while the model loads.
	servers := map[string]func(t *testing.T) *Server{
		"ready":   func(t *testing.T) *Server { srv, _ := readyServer(t, nil); return srv },
		"loading": func(t *testing.T) *Server { srv, _ := newServer(t, nil); return srv },
	}
	for state, start := range servers {
		srv := start(t)
		for _, route := range keyedRoutes() {
			for _, cred := range credentials {
				name := fmt.Sprintf("%s: %s %s with %s", state, route.method, route.path, cred.name)
				rec := call(t, srv, route.method, route.path, nil, cred.headers...)
				if cred.allowed {
					if rec.Code == http.StatusUnauthorized {
						t.Errorf("%s: refused", name)
					}
					continue
				}
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s: status %d, want 401", name, rec.Code)
					continue
				}
				body := rec.Body.String()
				if strings.Contains(body, testKey) {
					t.Errorf("%s: the refusal shows the key", name)
				}
				if strings.HasPrefix(route.path, "/v1/messages") {
					got := into[wireAnthropicError](t, rec.Body.Bytes())
					if got.Type != "error" || got.Error.Type != "authentication_error" || got.Error.Message == "" || got.RequestID == "" {
						t.Errorf("%s: the refusal is not an Anthropic error: %s", name, body)
					}
				} else {
					got := into[wireOpenAIError](t, rec.Body.Bytes())
					if got.Error.Type != "invalid_request_error" || got.Error.Code == nil || *got.Error.Code != "invalid_api_key" || got.Error.Message == "" {
						t.Errorf("%s: the refusal is not an OpenAI error: %s", name, body)
					}
				}
			}
		}
	}
}

func TestRoutesAnswerOnlyWhenTheModelIsLoaded(t *testing.T) {
	srv, clock := newServer(t, nil)
	for _, route := range keyedRoutes() {
		if strings.HasSuffix(route.path, "no-such-route") {
			continue
		}
		rec := ask(t, srv, route.method, route.path, chat("hello", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s while loading: status %d, want 503", route.method, route.path, rec.Code)
		}
	}
	rec := ask(t, srv, http.MethodPost, "/v1/messages", message("hello", nil))
	if got := into[wireAnthropicError](t, rec.Body.Bytes()); got.Type != "error" || got.Error.Type != "api_error" {
		t.Errorf("the Messages API while loading: %s", rec.Body)
	}

	clock.Advance(testLoad)
	for _, route := range keyedRoutes() {
		if strings.HasSuffix(route.path, "no-such-route") {
			continue
		}
		var body any
		switch route.path {
		case "/v1/completions":
			body = map[string]any{"prompt": "hello"}
		case "/v1/messages", "/v1/messages/count_tokens":
			body = message("hello", nil)
		case "/v1/chat/completions":
			body = chat("hello", nil)
		}
		if rec := ask(t, srv, route.method, route.path, body); rec.Code != http.StatusOK {
			t.Errorf("%s %s when ready: status %d: %s", route.method, route.path, rec.Code, rec.Body)
		}
	}
}

func TestUnknownRouteAndWrongMethod(t *testing.T) {
	srv, _ := readyServer(t, nil)
	rec := ask(t, srv, http.MethodGet, "/v1/no-such-route", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("an unknown route: status %d", rec.Code)
	}
	rec = ask(t, srv, http.MethodGet, "/v1/chat/completions", nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET on a POST route: status %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = ask(t, srv, http.MethodPost, "/v1/models", "{}")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST on a GET route: status %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = ask(t, srv, http.MethodGet, "/v1/messages/no-such-route", nil)
	if got := into[wireAnthropicError](t, rec.Body.Bytes()); rec.Code != http.StatusNotFound || got.Error.Type != "not_found_error" {
		t.Errorf("an unknown route of the Messages API: %d %s", rec.Code, rec.Body)
	}
}

func TestModelsListsTheServedName(t *testing.T) {
	srv, _ := readyServer(t, func(c *Config) { c.Model = "brioche-27b" })
	rec := ask(t, srv, http.MethodGet, "/v1/models", nil)
	got := into[struct {
		Object string `json:"object"`
		Data   []struct {
			ID     string `json:"id"`
			Object string `json:"object"`
		} `json:"data"`
	}](t, rec.Body.Bytes())
	if got.Object != "list" || len(got.Data) != 1 || got.Data[0].ID != "brioche-27b" || got.Data[0].Object != "model" {
		t.Errorf("models = %s", rec.Body)
	}
}

func TestBadBodiesAreRefusedAndNotRepeated(t *testing.T) {
	srv, _ := readyServer(t, nil)
	const marker = "zzyzx-marker"
	bodies := map[string]string{
		"half a JSON object":   `{"messages": [{"role":"user","content":"` + marker,
		"not JSON":             marker,
		"a JSON list":          `["` + marker + `"]`,
		"a wrong type":         `{"messages":"` + marker + `","prompt":7,"max_tokens":"` + marker + `"}`,
		"text after the value": `{"messages":[]} ` + marker,
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/completions", "/v1/messages", "/v1/messages/count_tokens"} {
		for name, body := range bodies {
			rec := ask(t, srv, http.MethodPost, path, body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s with %s: status %d, want 400", path, name, rec.Code)
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Errorf("%s with %s: the refusal repeats the body", path, name)
			}
		}
	}
}

func TestABodyThatBreaksOffIsRefused(t *testing.T) {
	srv, _ := readyServer(t, nil)
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		req := httptest.NewRequest(http.MethodPost, path, iotest.ErrReader(errors.New("the line broke")))
		req.Header.Set("Authorization", "Bearer "+testKey)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, rec.Code)
		}
	}
	if st := srv.Stats(); st.Requests != 0 || st.Running != 0 {
		t.Errorf("a request with a broken body was counted: %+v", st)
	}
}

func TestABodyOverTheLimitIsRefused(t *testing.T) {
	srv, _ := readyServer(t, nil)
	srv.maxBody = 64
	long := chat(strings.Repeat("word ", 40), nil)

	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", long)
	if got := into[wireOpenAIError](t, rec.Body.Bytes()); rec.Code != http.StatusRequestEntityTooLarge || got.Error.Type != "invalid_request_error" {
		t.Errorf("chat: %d %s", rec.Code, rec.Body)
	}
	rec = ask(t, srv, http.MethodPost, "/v1/messages", long)
	if got := into[wireAnthropicError](t, rec.Body.Bytes()); rec.Code != http.StatusRequestEntityTooLarge || got.Error.Type != "request_too_large" {
		t.Errorf("messages: %d %s", rec.Code, rec.Body)
	}
	if st := srv.Stats(); st.Requests != 0 || st.PromptTokens != 0 {
		t.Errorf("a refused request was counted: %+v", st)
	}
}

func TestAPromptOverTheContextIsRefused(t *testing.T) {
	srv, _ := readyServer(t, func(c *Config) { c.ContextLength = 64 })
	long := strings.Repeat("word ", 64)

	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(long, nil))
	got := into[wireOpenAIError](t, rec.Body.Bytes())
	if rec.Code != http.StatusBadRequest || got.Error.Code == nil || *got.Error.Code != "context_length_exceeded" {
		t.Errorf("chat: %d %s", rec.Code, rec.Body)
	}
	rec = ask(t, srv, http.MethodPost, "/v1/messages", message(long, nil))
	if got := into[wireAnthropicError](t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || got.Error.Type != "invalid_request_error" {
		t.Errorf("messages: %d %s", rec.Code, rec.Body)
	}

	// A prompt that leaves room for a few tokens gets a reply that the
	// context cuts.
	rec = ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(strings.Repeat("word ", 55), nil))
	reply := into[wireOpenAI](t, rec.Body.Bytes())
	usage := reply.usage(t)
	if rec.Code != http.StatusOK || usage == nil || usage.TotalTokens != 64 || *reply.Choices[0].FinishReason != "length" {
		t.Errorf("a reply at the end of the context: %d %s", rec.Code, rec.Body)
	}
}

func TestImagesNeedAVisionModel(t *testing.T) {
	image := map[string]any{
		"messages": []map[string]any{{"role": "user", "content": []map[string]any{
			{"type": "text", "text": "what is this"},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
		}}},
	}
	plain, _ := readyServer(t, nil)
	if rec := ask(t, plain, http.MethodPost, "/v1/chat/completions", image); rec.Code != http.StatusBadRequest {
		t.Errorf("a text model took an image: status %d", rec.Code)
	}
	if rec := ask(t, plain, http.MethodPost, "/v1/messages/count_tokens", image); rec.Code != http.StatusBadRequest {
		t.Errorf("a text model counted an image: status %d", rec.Code)
	}

	vision, _ := readyServer(t, func(c *Config) { c.Vision = true })
	rec := ask(t, vision, http.MethodPost, "/v1/chat/completions", image)
	usage := into[wireOpenAI](t, rec.Body.Bytes()).usage(t)
	if want := messageOverhead + 3 + imageTokens; rec.Code != http.StatusOK || usage == nil || usage.PromptTokens != want {
		t.Errorf("a vision model: status %d, usage %+v, want %d prompt tokens", rec.Code, usage, want)
	}
}

func TestMetricsPage(t *testing.T) {
	srv, _ := readyServer(t, nil)
	if rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat("count me", nil)); rec.Code != http.StatusOK {
		t.Fatalf("chat: status %d", rec.Code)
	}
	rec := ask(t, srv, http.MethodGet, "/metrics", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("metrics: status %d, content type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	samples, skipped, err := engine.ParsePrometheus(rec.Body.Bytes())
	if err != nil || skipped != 0 {
		t.Fatalf("the metrics page cannot be read in full: %d skipped lines, %v\n%s", skipped, err, rec.Body)
	}
	st := srv.Stats()
	want := map[string]float64{
		metricRunning:         0,
		metricWaiting:         0,
		metricRequests:        1,
		metricCancelled:       0,
		metricPromptTokens:    float64(st.PromptTokens),
		metricCachedTokens:    0,
		metricGeneratedTokens: float64(st.GeneratedTokens),
		metricPromptSeconds:   st.PromptSeconds,
		metricDecodeSeconds:   st.DecodeSeconds,
		metricKVCacheUse:      float64(st.ContextUsed) / 4096,
	}
	if len(samples) != len(want) {
		t.Errorf("the page has %d samples, want %d", len(samples), len(want))
	}
	for _, sample := range samples {
		value, ok := want[sample.Name]
		if !ok {
			t.Errorf("the page holds the metric %q, which the test does not know", sample.Name)
			continue
		}
		if math.Abs(sample.Value-value) > 1e-9 {
			t.Errorf("%s = %v, want %v", sample.Name, sample.Value, value)
		}
		if sample.Labels["model"] != testModel {
			t.Errorf("%s has the labels %v, want the model", sample.Name, sample.Labels)
		}
	}
	if st.PromptTokens == 0 || st.GeneratedTokens == 0 || st.DecodeSeconds <= 0 {
		t.Errorf("one request left no numbers: %+v", st)
	}
}

func TestTheLogHoldsNumbersAndNoText(t *testing.T) {
	var sink logSink
	srv, _ := readyServer(t, func(c *Config) { c.Logger = slog.New(slog.NewTextHandler(&sink, nil)) })
	const prompt = "zzyzx-marker in a prompt"
	reply := NewReply(prompt, 0)

	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(prompt, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: status %d", rec.Code)
	}
	rec = ask(t, srv, http.MethodPost, "/v1/messages", message(prompt, map[string]any{"system": "zzyzx-marker system"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("messages: status %d", rec.Code)
	}

	log := sink.String()
	for _, want := range []string{"route=chat", "route=messages", fmt.Sprintf("generated_tokens=%d", len(reply.Tokens)), "prompt_tokens=", "complete=true"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not hold %q:\n%s", want, log)
		}
	}
	for _, never := range []string{"zzyzx-marker", "pretend reply", strings.TrimSpace(reply.Tokens[len(reply.Tokens)-1]), testKey} {
		if strings.Contains(log, never) {
			t.Errorf("the log holds %q:\n%s", never, log)
		}
	}
}

// broken reports whether the engine ends a connection with no answer, as a
// process does that has died.
func broken(t *testing.T, ts *httptest.Server) bool {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/health", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		return true
	}
	resp.Body.Close()
	return false
}

func TestLoadFailure(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailLoad })
	ts := listen(t, srv)

	at, code, ok := srv.Exit()
	if !ok || code != ExitFailed || !at.Equal(testStart().Add(testLoad)) {
		t.Errorf("Exit() = %v, %d, %v; want the end of the load time and the code %d", at, code, ok, ExitFailed)
	}

	clock.Advance(testLoad/2 - time.Millisecond)
	if status, reply := health(t, srv); status != http.StatusServiceUnavailable || reply.Status != "loading" {
		t.Errorf("before the failure: %d %q", status, reply.Status)
	}
	clock.Advance(time.Millisecond)
	status, reply := health(t, srv)
	if status != http.StatusInternalServerError || reply.Status != "failed" || !strings.Contains(reply.Error, "out of memory") {
		t.Errorf("after the failure: %d %+v", status, reply)
	}
	if rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat("hello", nil)); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a chat after the failure: status %d, want 503", rec.Code)
	}
	if broken(t, ts) {
		t.Error("the engine ended a connection before its process ended")
	}

	clock.Advance(testLoad / 2)
	if !broken(t, ts) {
		t.Error("the engine still answers after its process ended")
	}
}

func TestCrashAfterReady(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailCrash; c.CrashAfter = 3 * time.Second })
	ts := listen(t, srv)

	at, code, ok := srv.Exit()
	if !ok || code != ExitCrashed || !at.Equal(testStart().Add(testLoad+3*time.Second)) {
		t.Errorf("Exit() = %v, %d, %v; want three seconds after ready and the code %d", at, code, ok, ExitCrashed)
	}

	clock.Advance(testLoad)
	if status, reply := health(t, srv); status != http.StatusOK || reply.Status != "ok" {
		t.Fatalf("the engine did not become ready before the crash: %d %q", status, reply.Status)
	}
	clock.Advance(3*time.Second - time.Millisecond)
	if broken(t, ts) {
		t.Error("the engine crashed too early")
	}
	clock.Advance(time.Millisecond)
	if !broken(t, ts) {
		t.Error("the engine still answers after the crash")
	}
}

func TestCrashBreaksAStream(t *testing.T) {
	// The engine writes a token every 20 ms and crashes 100 ms after ready.
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailCrash; c.CrashAfter = 100 * time.Millisecond })
	ts := listen(t, srv)
	clock.Advance(testLoad)

	resp := post(t, ts, "/v1/chat/completions", chat("tell me more", map[string]any{"stream": true}))
	defer resp.Body.Close()
	events, _ := readEvents(resp.Body)
	if len(events) == 0 {
		t.Fatal("the stream had no event before the crash")
	}
	for _, ev := range events {
		if ev.data == "[DONE]" {
			t.Fatal("the stream ended cleanly, want a broken stream")
		}
	}
	if whole := len(NewReply("tell me more", 0).Tokens); len(events) >= whole {
		t.Errorf("the stream had %d events before the crash, and the whole reply has %d tokens", len(events), whole)
	}
}

func TestSlowFailure(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailSlow })
	if _, _, ok := srv.Exit(); ok {
		t.Error("a slow engine ends by itself")
	}

	clock.Advance(testLoad)
	if status, reply := health(t, srv); status != http.StatusServiceUnavailable || reply.Status != "loading" {
		t.Errorf("after the normal load time: %d %q, want a load that still runs", status, reply.Status)
	}
	clock.Advance(slowFactor*testLoad - testLoad - time.Millisecond)
	if status, _ := health(t, srv); status != http.StatusServiceUnavailable {
		t.Errorf("just before ten times the load time: status %d", status)
	}
	clock.Advance(time.Millisecond)
	if status, reply := health(t, srv); status != http.StatusOK || reply.Status != "ok" {
		t.Fatalf("after ten times the load time: %d %q", status, reply.Status)
	}

	// The engine writes ten times as slowly: 5 tokens each second.
	before := clock.Now()
	const prompt = "slowly please"
	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(prompt, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: status %d", rec.Code)
	}
	tokens := len(NewReply(prompt, 0).Tokens)
	want := seconds(float64(messageOverhead+2)/DefaultPromptSpeed) + seconds(float64(tokens-1)/5)
	if got := clock.Now().Sub(before); absDuration(got-want) > time.Microsecond {
		t.Errorf("the reply took %v on the clock, want %v", got, want)
	}
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// templateAnswer is the answer of the route that renders a prompt.
type templateAnswer struct {
	Prompt string `json:"prompt"`
}

// The route renders the prompt of a chat request and generates nothing. A
// model that thinks ends its prompt with the marker of thinking, and the
// effort none changes the marker. Without Config.Thinking the effort changes
// nothing.
func TestApplyTemplate(t *testing.T) {
	request := func(effort string) map[string]any {
		req := map[string]any{"messages": []map[string]any{{"role": "user", "content": "hi"}}}
		if effort != "" {
			req["reasoning_effort"] = effort
		}
		return req
	}
	tests := []struct {
		name     string
		thinking bool
		effort   string
		// suffix is what the prompt ends with.
		suffix string
	}{
		{"plain, a model that thinks", true, "", "<think>"},
		{"none, a model that thinks", true, "none", "<think></think>"},
		{"low, a model that thinks", true, "low", "<think>"},
		{"plain, a model that does not think", false, "", ""},
		{"none, a model that does not think", false, "none", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := readyServer(t, func(c *Config) { c.Thinking = tc.thinking })
			rec := ask(t, srv, http.MethodPost, pathTemplate, request(tc.effort))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			got := into[templateAnswer](t, rec.Body.Bytes()).Prompt
			if !strings.HasPrefix(got, "<|message|>user\nhi") || !strings.HasSuffix(got, tc.suffix) {
				t.Errorf("prompt = %q, want the message and the suffix %q", got, tc.suffix)
			}
			if !tc.thinking && strings.Contains(got, "<think") {
				t.Errorf("a model that does not think has a marker: %q", got)
			}
			if st := srv.Stats(); st.Requests != 0 || st.GeneratedTokens != 0 || st.PromptTokens != 0 {
				t.Errorf("the route generated or counted tokens: %+v", st)
			}
		})
	}
}

func TestApplyTemplateNeedsTheKeyAndPost(t *testing.T) {
	srv, _ := readyServer(t, nil)
	if rec := call(t, srv, http.MethodPost, pathTemplate, map[string]any{"messages": []any{}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("no key: status %d, want 401", rec.Code)
	}
	if rec := ask(t, srv, http.MethodGet, pathTemplate, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d, want 405", rec.Code)
	}
}

// TestALoadThatRunsOutOfRAMFailsAsALoad: FailLoadRAM runs the engine as
// FailLoad does, and its health answer names the RAM line.
func TestALoadThatRunsOutOfRAMFailsAsALoad(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailLoadRAM })
	if srv.cfg.Fail != FailLoad {
		t.Errorf("the failure load-ram runs the engine as %q, want %q", srv.cfg.Fail, FailLoad)
	}
	listen(t, srv)
	// The engine answers the failure from half the load time, and its process
	// ends at the end of the load time, when it answers nothing.
	clock.Advance(testLoad / 2)
	if status, reply := health(t, srv); status != http.StatusInternalServerError || reply.Status != "failed" || reply.Error != ramFailureText {
		t.Errorf("after half the load: %d %+v, want 500 failed with the RAM line", status, reply)
	}
	if at, code, ok := srv.Exit(); !ok || code != ExitFailed || !at.Equal(testStart().Add(testLoad)) {
		t.Errorf("Exit() = %v, %d, %v; want the end of the load time and the code %d", at, code, ok, ExitFailed)
	}
}

// TestAStopFailureLeavesTheEngineHealthy: FailStop runs the engine as FailNone
// does, and FailLoadStop as FailLoad does. The failed stop is the work of the
// demo, not of the engine.
func TestAStopFailureLeavesTheEngineHealthy(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailStop })
	if srv.cfg.Fail != FailNone {
		t.Errorf("the failure stop runs the engine as %q, want %q", srv.cfg.Fail, FailNone)
	}
	listen(t, srv)
	clock.Advance(testLoad)
	if status, reply := health(t, srv); status != http.StatusOK || reply.Status != "ok" {
		t.Errorf("after the load: %d %+v, want 200 ok", status, reply)
	}

	srv, clock = newServer(t, func(c *Config) { c.Fail = FailLoadStop })
	if srv.cfg.Fail != FailLoad {
		t.Errorf("the failure load-stop runs the engine as %q, want %q", srv.cfg.Fail, FailLoad)
	}
	clock.Advance(testLoad)
	if at, code, ok := srv.Exit(); !ok || code != ExitFailed || !at.Equal(testStart().Add(testLoad)) {
		t.Errorf("Exit() = %v, %d, %v; want the end of the load time and the code %d", at, code, ok, ExitFailed)
	}
}
