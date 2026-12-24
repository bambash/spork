package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// lockstepClock is the clock of an engine and of the gateway in one test. Its
// time moves only when the engine waits, and only after the gateway has passed
// on every byte that the engine wrote before the wait. So the gateway reads,
// for each write, the time at which the engine made it.
type lockstepClock struct {
	mu            sync.Mutex
	now           time.Time
	wrote, passed int
	changed       chan struct{}
}

func newLockstepClock() *lockstepClock {
	return &lockstepClock{now: observeBase, changed: make(chan struct{})}
}

func (c *lockstepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *lockstepClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	for {
		c.mu.Lock()
		if c.passed >= c.wrote {
			c.now = c.now.Add(d)
			c.mu.Unlock()
			return nil
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// count adds bytes that the engine wrote and bytes that reached the client.
func (c *lockstepClock) count(wrote, passed int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wrote += wrote
	c.passed += passed
	close(c.changed)
	c.changed = make(chan struct{})
}

// engineWriter counts what the engine writes.
type engineWriter struct {
	http.ResponseWriter
	clock *lockstepClock
}

func (w engineWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.clock.count(n, 0)
	return n, err
}

func (w engineWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// clientWriter counts the bytes that reached the client. It counts them at the
// flush: the proxy flushes after each write, when the gateway has read the
// clock for it. A count in Write would come too early.
type clientWriter struct {
	*httptest.ResponseRecorder
	clock   *lockstepClock
	pending int
}

func (w *clientWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	w.pending += n
	return n, err
}

func (w *clientWriter) Flush() {
	w.clock.count(0, w.pending)
	w.pending = 0
	w.ResponseRecorder.Flush()
}

// runLockstep sends one request through the gateway to the engine eng, which
// writes through the clock. It returns the one record of the request and the
// body that the client read.
func runLockstep(t *testing.T, clock *lockstepClock, eng http.Handler, route, body string) (gateway.Finished, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eng.ServeHTTP(engineWriter{ResponseWriter: w, clock: clock}, r)
	}))
	t.Cleanup(srv.Close)
	obs := &observed{}
	gw, err := gateway.New(gateway.Options{
		Targets:  &staticTargets{list: []gateway.Target{rawTarget(srv.URL)}},
		Observer: obs,
		Clock:    clock,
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

	// The request ends after 10 seconds, so a fault in the lockstep fails the
	// test and does not hang it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://workbench.invalid"+route, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := &clientWriter{ResponseRecorder: httptest.NewRecorder(), clock: clock}
	gw.Internal().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	records := obs.all()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	return records[0], w.Body.String()
}

// newLockstepEngine returns a fake engine that reads its prompt at 100 tokens
// a second and writes 50 tokens a second. It opens its streams before the
// prompt and reports the prompt, and it takes the clock of the test.
func newLockstepEngine(t *testing.T, clock *lockstepClock, change ...func(*fake.Config)) http.Handler {
	t.Helper()
	cfg := fake.Config{
		Model:          model,
		ContextLength:  4096,
		Key:            engine.NewSecret(gatewaytest.Key),
		Speed:          50,
		PromptSpeed:    100,
		OpenFirst:      true,
		PromptProgress: true,
		Clock:          clock,
	}
	for _, c := range change {
		c(&cfg)
	}
	srv, err := fake.NewServer(cfg)
	if err != nil {
		t.Fatalf("start the fake engine: %v", err)
	}
	t.Cleanup(srv.Close)
	return srv
}

// longPromptBody is a request with a prompt of 1500 words, for the route.
func longPromptBody(route string, progress bool) string {
	prompt := strings.Repeat("word ", 1500)
	m := map[string]any{"messages": []map[string]string{{"role": "user", "content": prompt}}}
	if route == "/v1/completions" {
		m = map[string]any{"prompt": prompt}
	}
	m["model"] = model
	m["stream"] = true
	m["max_tokens"] = 11
	m["stream_options"] = map[string]bool{"include_usage": true}
	if progress {
		m["return_progress"] = true
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// TestTheFirstTokenIsTheFirstContent runs a long prompt through the gateway
// with each stream format. The engine opens its stream before it reads the
// prompt, so the opening event must not count as the first token. The first
// token then comes after the prompt, and the speed covers the reply alone.
func TestTheFirstTokenIsTheFirstContent(t *testing.T) {
	tests := []struct {
		name     string
		route    string
		progress bool
		thinking bool
	}{
		{"a chat stream", "/v1/chat/completions", false, false},
		{"a chat stream with reports", "/v1/chat/completions", true, false},
		{"a chat stream that thinks", "/v1/chat/completions", false, true},
		{"a text completion stream", "/v1/completions", false, false},
		{"an Anthropic stream", "/v1/messages", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newLockstepClock()
			eng := newLockstepEngine(t, clock, func(c *fake.Config) { c.Thinking = tt.thinking })
			rec, _ := runLockstep(t, clock, eng, tt.route, longPromptBody(tt.route, tt.progress))

			wantFirst := time.Duration(float64(rec.Tokens.Prompt) / 100 * float64(time.Second))
			if d := absDuration(rec.FirstByte - wantFirst); d > time.Millisecond {
				t.Errorf("first token = %v, want the prompt time %v for %d prompt tokens", rec.FirstByte, wantFirst, rec.Tokens.Prompt)
			}
			if rec.Tokens.Output != 11 {
				t.Fatalf("output tokens = %d, want 11", rec.Tokens.Output)
			}
			speed := float64(rec.Tokens.Output-1) / (rec.Total - rec.FirstByte).Seconds()
			if speed < 49.5 || speed > 50.5 {
				t.Errorf("speed = %.2f tokens a second, want 50", speed)
			}
		})
	}
}

// step is one part of a scripted engine: it waits on the clock, then writes
// one event and flushes it.
type step struct {
	wait  time.Duration
	event string
}

// scriptedEngine returns an engine that writes the steps of a stream in order.
// Its writer must be an engineWriter, as runLockstep makes it, so each write
// is counted once.
func scriptedEngine(clock *lockstepClock, steps ...step) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, s := range steps {
			if s.wait > 0 {
				if err := clock.Sleep(r.Context(), s.wait); err != nil {
					return
				}
			}
			_, _ = io.WriteString(w, s.event)
			_ = http.NewResponseController(w).Flush()
		}
	})
}

// TestTheFirstTokenOfAResponsesStream checks the Responses API, which the
// fake engine does not serve. The engine opens the stream, waits 15 seconds,
// and then writes ten more deltas after the first one.
func TestTheFirstTokenOfAResponsesStream(t *testing.T) {
	clock := newLockstepClock()
	steps := []step{
		{event: "event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"r-1\",\"output\":[]}}\n\n"},
		{event: "event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"sequence_number\":1,\"response\":{\"id\":\"r-1\"}}\n\n"},
		{wait: 15 * time.Second, event: "event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"sequence_number\":2,\"item\":{\"type\":\"message\",\"content\":[]}}\n\n"},
		{event: "event: response.content_part.added\ndata: {\"type\":\"response.content_part.added\",\"sequence_number\":3,\"part\":{\"type\":\"output_text\",\"text\":\"\"}}\n\n"},
	}
	seq := 4
	delta := func(wait time.Duration) step {
		s := step{wait: wait, event: fmt.Sprintf("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":%d,\"delta\":\"hi\"}\n\n", seq)}
		seq++
		return s
	}
	steps = append(steps, delta(0))
	for range 10 {
		steps = append(steps, delta(20*time.Millisecond))
	}
	steps = append(steps, step{event: "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":99,\"response\":{\"id\":\"r-1\",\"usage\":{\"input_tokens\":1500,\"output_tokens\":11}}}\n\n"})

	rec, _ := runLockstep(t, clock, scriptedEngine(clock, steps...), "/v1/responses",
		`{"model":"`+model+`","stream":true,"max_output_tokens":11,"input":"hi"}`)
	if rec.FirstByte != 15*time.Second {
		t.Errorf("first token = %v, want 15s: the opening events do not count", rec.FirstByte)
	}
	speed := float64(rec.Tokens.Output-1) / (rec.Total - rec.FirstByte).Seconds()
	if speed < 49.5 || speed > 50.5 {
		t.Errorf("speed = %.2f tokens a second, want 50", speed)
	}
}

// TestAStreamWithNoContentHasNoFirstToken checks that a stream that holds no
// text has no first token and no speed.
func TestAStreamWithNoContentHasNoFirstToken(t *testing.T) {
	const (
		role   = "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"
		finish = "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
		usage  = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1500,\"completion_tokens\":0}}\n\n"
		done   = "data: [DONE]\n\n"
	)
	body := `{"model":"` + model + `","stream":true,"max_tokens":11,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`

	t.Run("a reply that ends with no text", func(t *testing.T) {
		clock := newLockstepClock()
		// The role chunk comes two seconds after the start, so a role chunk that
		// counted would make the first token non-zero.
		eng := scriptedEngine(clock,
			step{wait: 2 * time.Second, event: role},
			step{wait: time.Second, event: finish},
			step{event: usage},
			step{event: done},
		)
		rec, _ := runLockstep(t, clock, eng, "/v1/chat/completions", body)
		if rec.FirstByte != 0 {
			t.Errorf("first token = %v, want none", rec.FirstByte)
		}
		if rec.Total <= 0 {
			t.Errorf("total = %v, want the time of the reply", rec.Total)
		}
	})
	t.Run("a stream that fails after its role chunk", func(t *testing.T) {
		clock := newLockstepClock()
		eng := scriptedEngine(clock,
			step{wait: 2 * time.Second, event: role},
			step{event: "data: {\"error\":{\"message\":\"the engine stopped\",\"type\":\"server_error\"}}\n\n"},
		)
		rec, _ := runLockstep(t, clock, eng, "/v1/chat/completions", body)
		if rec.FirstByte != 0 {
			t.Errorf("first token = %v, want none", rec.FirstByte)
		}
	})
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// withTools adds one tool to a chat request, so the fake engine sends its text
// as a tool call when Config.ToolCalls is set.
func withTools(body string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(body), &m)
	m["tools"] = []map[string]any{{"type": "function", "function": map[string]any{"name": "save", "parameters": map[string]any{}}}}
	b, _ := json.Marshal(m)
	return string(b)
}

// TestAToolCallFirstHasNoSpeed runs a chat stream whose tool call comes after
// the prompt. A stream whose first token is the tool call is marked, so the
// usage record gives it a first-token time and no speed. A stream with
// reasoning first is not marked, and keeps its speed (D1544).
func TestAToolCallFirstHasNoSpeed(t *testing.T) {
	tests := []struct {
		name      string
		thinking  bool
		toolFirst bool
	}{
		{"a tool call only", false, true},
		{"reasoning, then a tool call", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newLockstepClock()
			eng := newLockstepEngine(t, clock, func(c *fake.Config) {
				c.Thinking = tt.thinking
				c.ToolCalls = true
			})
			rec, _ := runLockstep(t, clock, eng, "/v1/chat/completions", withTools(longPromptBody("/v1/chat/completions", false)))
			if rec.ToolCallFirst != tt.toolFirst {
				t.Errorf("ToolCallFirst = %v, want %v", rec.ToolCallFirst, tt.toolFirst)
			}
			wantFirst := time.Duration(float64(rec.Tokens.Prompt) / 100 * float64(time.Second))
			if d := absDuration(rec.FirstByte - wantFirst); d > time.Millisecond {
				t.Errorf("first token = %v, want the prompt time %v", rec.FirstByte, wantFirst)
			}
			if !tt.toolFirst {
				speed := float64(rec.Tokens.Output-1) / (rec.Total - rec.FirstByte).Seconds()
				if speed < 49.5 || speed > 50.5 {
					t.Errorf("speed = %.2f tokens a second, want 50", speed)
				}
			}
		})
	}
}
