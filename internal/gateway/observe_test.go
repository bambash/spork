package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// observed collects the records of an observer.
type observed struct {
	mu   sync.Mutex
	list []gateway.Finished
}

func (o *observed) Observe(f gateway.Finished) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.list = append(o.list, f)
}

func (o *observed) all() []gateway.Finished {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.list)
}

// stepClock is a clock that moves one millisecond on each read. Its Sleep
// waits for the real time or for the context.
type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(time.Millisecond)
	return c.now
}

func (c *stepClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var observeBase = time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)

// observedGateway builds a gateway with an observer and returns both. The
// requests go through the internal handler, so the record is there when
// ServeHTTP returns.
func observedGateway(t *testing.T, targets gateway.Targets) (*gateway.Gateway, *observed) {
	t.Helper()
	obs := &observed{}
	gw, err := gateway.New(gateway.Options{
		Targets:  targets,
		Observer: obs,
		Clock:    &stepClock{now: observeBase},
		Logger:   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = gw.Shutdown(ctx)
	})
	return gw, obs
}

// usageBody is a chat request with the marker prompt. includeUsage asks an
// OpenAI stream for its usage object.
func usageBody(stream, includeUsage bool) string {
	m := map[string]any{
		"model":      model,
		"stream":     stream,
		"max_tokens": 20,
		"messages":   []map[string]string{{"role": "user", "content": "tell me a story " + promptMarker}},
	}
	if includeUsage {
		m["stream_options"] = map[string]bool{"include_usage": true}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func serveInternal(gw *gateway.Gateway, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://workbench.invalid"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	gw.Internal().ServeHTTP(rec, req)
	return rec
}

func TestObserverGetsTheTokensOfEachAPIShape(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		body   string
		stream bool
		known  bool
	}{
		{"a chat completion", "/v1/chat/completions", usageBody(false, false), false, true},
		{"a chat stream with usage", "/v1/chat/completions", usageBody(true, true), true, true},
		{"a chat stream without usage", "/v1/chat/completions", usageBody(true, false), true, false},
		{"an Anthropic message", "/v1/messages", messagesBody(model, false, 20), false, true},
		{"an Anthropic stream", "/v1/messages", messagesBody(model, true, 20), true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
			e.Clock.Free()
			targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
			gw, obs := observedGateway(t, targets)
			for range 2 {
				if rec := serveInternal(gw, http.MethodPost, tt.path, tt.body); rec.Code != http.StatusOK {
					t.Fatalf("status = %d: %s", rec.Code, rec.Body)
				}
			}
			records := obs.all()
			if len(records) != 2 {
				t.Fatalf("records = %d, want 2", len(records))
			}
			var prompt, cached, output int64
			for _, f := range records {
				if f.InstanceID != "inst-1" || f.Route != tt.path || f.Status != http.StatusOK || f.Stream != tt.stream {
					t.Errorf("record = %+v", f)
				}
				if f.FirstByte <= 0 || f.FirstByte > f.Total {
					t.Errorf("first byte %v, total %v", f.FirstByte, f.Total)
				}
				if f.WaitedForLoad {
					t.Errorf("a request with no load waited for one: %+v", f)
				}
				if f.Tokens.Known != tt.known {
					t.Errorf("tokens known = %v, want %v", f.Tokens.Known, tt.known)
				}
				prompt += f.Tokens.Prompt
				cached += f.Tokens.Cached
				output += f.Tokens.Output
			}
			if !tt.known {
				return
			}
			stats := e.Fake.Stats()
			if prompt != stats.PromptTokens || cached != stats.CachedPromptTokens || output != stats.GeneratedTokens {
				t.Errorf("tokens = %d/%d/%d, the engine counts %d/%d/%d",
					prompt, cached, output, stats.PromptTokens, stats.CachedPromptTokens, stats.GeneratedTokens)
			}
			if cached <= 0 {
				t.Errorf("no cached prompt token in two requests with one prompt")
			}
		})
	}
}

// TestObserverSeesNoTextOfARequest is the privacy check of the gateway: the
// record holds no prompt, no reply, no credential and no engine key.
func TestObserverSeesNoTextOfARequest(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
	gw, obs := observedGateway(t, targets)

	rec := serveInternal(gw, http.MethodPost, "/v1/chat/completions", usageBody(false, false),
		"Authorization", credBearer, "X-Api-Key", "CALLER-CREDENTIAL-TWO")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || len(reply.Choices) == 0 {
		t.Fatalf("decode the reply: %v", err)
	}
	content := reply.Choices[0].Message.Content
	if len(content) < 10 {
		t.Fatalf("the reply has %d characters, want at least 10 for the check", len(content))
	}

	records := obs.all()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	dumps := []string{fmt.Sprintf("%#v", records[0])}
	data, err := json.Marshal(records[0])
	if err != nil {
		t.Fatal(err)
	}
	dumps = append(dumps, string(data))
	for _, dump := range dumps {
		for _, secret := range []string{promptMarker, "CALLER-CREDENTIAL", gatewaytest.Key, content} {
			if strings.Contains(dump, secret) {
				t.Errorf("the record holds %q", secret)
			}
		}
	}

	// Code holds a code of the gateway only, never a text of the engine. It is
	// empty for a request that succeeded.
	if got := stringFields(reflect.TypeOf(gateway.Finished{})); !slices.Equal(got, []string{"InstanceID", "Route", "Code", "KeyName", "KeyID"}) {
		t.Errorf("string fields of gateway.Finished = %v, want InstanceID, Route, Code, KeyName, KeyID", got)
	}
	if records[0].Code != "" {
		t.Errorf("the record of a request that succeeded has the code %q, want none", records[0].Code)
	}
	if got := stringFields(reflect.TypeOf(gateway.TokenCounts{})); len(got) != 0 {
		t.Errorf("TokenCounts has string fields %v", got)
	}
}

// stringFields returns the names of the string fields of a struct type.
func stringFields(typ reflect.Type) []string {
	var names []string
	for i := range typ.NumField() {
		if typ.Field(i).Type.Kind() == reflect.String {
			names = append(names, typ.Field(i).Name)
		}
	}
	return names
}

func TestObserverIsNotCalledForARequestThatReachesNoEngine(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
	gw, obs := observedGateway(t, targets)

	serveInternal(gw, http.MethodPost, "/v1/nothing", usageBody(false, false))
	serveInternal(gw, http.MethodPost, "/v1/chat/completions", strings.Replace(usageBody(false, false), model, "no-such-model", 1))
	serveInternal(gw, http.MethodGet, "/v1/models", "")
	serveInternal(gw, http.MethodGet, "/health", "")
	if n := len(obs.all()); n != 0 {
		t.Fatalf("records for requests that reached no engine = %d, want 0", n)
	}

	if rec := serveInternal(gw, http.MethodPost, "/v1/chat/completions", usageBody(false, false)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if n := len(obs.all()); n != 1 {
		t.Fatalf("records after one chat = %d, want 1", n)
	}
}

func TestObserverTimesTheWaitForALoad(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	gate := make(chan struct{})
	f.change(func(f *fakeFleet) { f.gate = gate })
	d, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet: f, Enabled: true, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: []string{"fake"},
		Logger:          slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	gw, obs := observedGateway(t, d)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- serveInternal(gw, http.MethodPost, "/v1/messages", messagesBody("beta-3b", true, 4))
	}()
	gatewaytest.Eventually(t, "the request waits for the load", func() bool { return gateway.Waiting(d) == 1 })
	close(gate)
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}

	records := obs.all()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	r := records[0]
	switch {
	case !r.WaitedForLoad || r.LoadWait <= 0:
		t.Errorf("load wait: waited %v, %v", r.WaitedForLoad, r.LoadWait)
	case r.FirstByte <= r.LoadWait:
		t.Errorf("first byte %v is not after the load wait %v", r.FirstByte, r.LoadWait)
	case r.Total < r.FirstByte:
		t.Errorf("total %v is before the first byte %v", r.Total, r.FirstByte)
	case !r.Stream || !r.Tokens.Known:
		t.Errorf("stream %v, tokens known %v", r.Stream, r.Tokens.Known)
	}
}

// panickingObserver panics on its first record and keeps the others.
type panickingObserver struct {
	mu    sync.Mutex
	calls int
	seen  []gateway.Finished
}

func (p *panickingObserver) Observe(f gateway.Finished) {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	if !first {
		p.seen = append(p.seen, f)
	}
	p.mu.Unlock()
	if first {
		panic("PANIC-VALUE-ZEBRA")
	}
}

// TestAPanickingObserverChangesNoReply: the client gets its reply and its
// status, the next request is still observed, and the log names the failure
// without the panic value.
func TestAPanickingObserverChangesNoReply(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
	obs := &panickingObserver{}
	logs := &logBuffer{}
	gw, err := gateway.New(gateway.Options{
		Targets:  targets,
		Observer: obs,
		Clock:    &stepClock{now: observeBase},
		Logger:   slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = gw.Shutdown(ctx)
	})

	first := serveInternal(gw, http.MethodPost, "/v1/chat/completions", usageBody(false, false))
	if first.Code != http.StatusOK {
		t.Fatalf("status with a panicking observer = %d: %s", first.Code, first.Body)
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &reply); err != nil || len(reply.Choices) == 0 {
		t.Fatalf("the reply was cut: %v: %s", err, first.Body)
	}

	if rec := serveInternal(gw, http.MethodPost, "/v1/chat/completions", usageBody(false, false)); rec.Code != http.StatusOK {
		t.Fatalf("second status = %d: %s", rec.Code, rec.Body)
	}
	obs.mu.Lock()
	seen := len(obs.seen)
	obs.mu.Unlock()
	if seen != 1 {
		t.Errorf("records after the panic = %d, want 1", seen)
	}
	if !strings.Contains(logs.String(), "usage observer failed") {
		t.Error("the log does not name the failed observer")
	}
	if strings.Contains(logs.String(), "PANIC-VALUE-ZEBRA") {
		t.Error("the log holds the panic value")
	}
}

// TestObserverNamesTheKeyNotItsValue: a request with a gateway key is
// recorded with the key's name, and the record holds no value of the key.
func TestObserverNamesTheKeyNotItsValue(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)})
	info, value := mustCreate(t, k, "team-key", gateway.ScopeInference)
	obs := &observed{}
	r, _ := oneEngine(t, keyed(k), func(o *gateway.Options) { o.Observer = obs })

	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4),
		"Authorization", "Bearer "+value); st.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", st.StatusCode, body)
	}
	// The record comes when the handler returns, which may be after the
	// client has read the whole reply.
	gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
	records := obs.all()
	if records[0].KeyName != "team-key" {
		t.Errorf("KeyName = %q, want team-key", records[0].KeyName)
	}
	if records[0].KeyID != info.ID {
		t.Errorf("KeyID = %q, want the ID of the key %q", records[0].KeyID, info.ID)
	}
	dump := fmt.Sprintf("%#v", records[0])
	if strings.Contains(dump, value) || strings.Contains(dump, gateway.KeyPrefix) {
		t.Errorf("the record holds a key value: %s", dump)
	}
}

// A request without a key has no key ID and no key name.
func TestObserverHasNoKeyForARequestWithoutAKey(t *testing.T) {
	obs := &observed{}
	r, _ := oneEngine(t, func(o *gateway.Options) { o.Observer = obs })

	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", st.StatusCode, body)
	}
	gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
	if f := obs.all()[0]; f.KeyName != "" || f.KeyID != "" {
		t.Errorf("KeyName = %q, KeyID = %q; want both empty for a request without a key", f.KeyName, f.KeyID)
	}
}
