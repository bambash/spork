package fake

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// pausingClock is a manual clock whose Sleep for the whole load time waits
// until the test releases it. A test can then ask the engine while it loads
// again after a failure.
type pausingClock struct {
	*ManualClock
	paused  chan struct{}
	resume  chan struct{}
	release sync.Once
}

func newPausingClock() *pausingClock {
	return &pausingClock{
		ManualClock: NewManualClock(testStart()),
		paused:      make(chan struct{}, 1),
		resume:      make(chan struct{}),
	}
}

// Sleep waits at the start of a reload, then moves the clock as ManualClock does.
func (c *pausingClock) Sleep(ctx context.Context, d time.Duration) error {
	if d == testLoad {
		c.paused <- struct{}{}
		<-c.resume
	}
	return c.ManualClock.Sleep(ctx, d)
}

// let lets a paused reload go on. It may be called more than once.
func (c *pausingClock) let() { c.release.Do(func() { close(c.resume) }) }

// lineSink collects the lines that the engine prints, from any goroutine.
type lineSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *lineSink) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *lineSink) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// TestAFailedRequestStopsTheEngineUntilTheNextOne fails every second request
// for text. Between a failure and the next request the engine is stopped. The
// next request loads it again and waits for the whole load. Each API is tested
// as a whole reply and as a stream.
func TestAFailedRequestStopsTheEngineUntilTheNextOne(t *testing.T) {
	cases := []struct {
		name      string
		path      string
		body      map[string]any
		anthropic bool
		stream    bool
	}{
		{"chat", engine.APIOpenAIChat.Path(), chat("hello", nil), false, false},
		{"messages", engine.APIAnthropicMessages.Path(), message("hello", nil), true, false},
		{"chat stream", engine.APIOpenAIChat.Path(), chat("hello", map[string]any{"stream": true}), false, true},
		{"messages stream", engine.APIAnthropicMessages.Path(), message("hello", map[string]any{"stream": true}), true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newPausingClock()
			t.Cleanup(clock.let)
			var sink lineSink
			srv, err := NewServer(Config{
				Model: testModel, ContextLength: 4096, Key: engine.NewSecret(testKey),
				LoadTime: testLoad, Speed: 50, Clock: clock, Fail: FailRequest, Print: sink.add,
			})
			if err != nil {
				t.Fatalf("NewServer: %v", err)
			}
			t.Cleanup(srv.Close)
			clock.Advance(testLoad)

			// The first request fails, and the engine stops.
			checkFault(t, ask(t, srv, http.MethodPost, tc.path, tc.body), tc.anthropic, tc.stream)
			if status, h := health(t, srv); status != http.StatusOK || h.Status != "stopped" {
				t.Fatalf("health after the failure = %d %q, want 200 stopped", status, h.Status)
			}

			// The next request starts the engine. It waits for the whole load,
			// and health says loading meanwhile.
			answer := make(chan *httptest.ResponseRecorder, 1)
			go func() { answer <- ask(t, srv, http.MethodPost, tc.path, tc.body) }()
			select {
			case <-clock.paused:
			case <-time.After(10 * time.Second):
				t.Fatal("the request after the failure does not start the engine")
			}
			if status, h := health(t, srv); status != http.StatusServiceUnavailable || h.Status != "loading" {
				t.Errorf("health during the reload = %d %q, want 503 loading", status, h.Status)
			}
			clock.let()
			checkAnswer(t, <-answer, tc.stream)
			if status, h := health(t, srv); status != http.StatusOK || h.Status != "ok" {
				t.Errorf("health after the reload = %d %q, want 200 ok", status, h.Status)
			}

			// The third request fails again.
			checkFault(t, ask(t, srv, http.MethodPost, tc.path, tc.body), tc.anthropic, tc.stream)

			want := []string{faultLine, endedLine, restartLine, runningLine, faultLine, endedLine}
			got := sink.all()
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("the log lines = %q, want %q", got, want)
			}
		})
	}
}

// checkFault checks the answer to a failing request: the error of the engine
// as Basalt writes it, with no code.
func checkFault(t *testing.T, rec *httptest.ResponseRecorder, anthropic, stream bool) {
	t.Helper()
	switch {
	case !stream && anthropic:
		assertBody(t, rec, http.StatusInternalServerError,
			`{"type":"error","error":{"type":"api_error","message":"`+faultText+`"}}`)
	case !stream:
		assertBody(t, rec, http.StatusInternalServerError,
			`{"error":{"type":"server_error","message":"`+faultText+`"}}`)
	case anthropic:
		assertEvents(t, rec, []sseEvent{{"error", `{"type":"error","error":{"type":"api_error","message":"` + faultText + `"}}`}})
	default:
		assertEvents(t, rec, []sseEvent{
			{"", `{"error":{"type":"server_error","message":"` + faultText + `"}}`},
			{"", "[DONE]"},
		})
	}
}

// checkAnswer checks that a request after the reload is answered and holds no
// error.
func checkAnswer(t *testing.T, rec *httptest.ResponseRecorder, stream bool) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("the request after the reload: status %d, want 200; body %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("the request after the reload holds an error: %s", rec.Body)
	}
	if stream {
		events, err := readEvents(rec.Body)
		if err != nil || len(events) == 0 {
			t.Errorf("the stream after the reload: %d events, error %v", len(events), err)
		}
	}
}

func assertBody(t *testing.T, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d", rec.Code, status)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func assertEvents(t *testing.T, rec *httptest.ResponseRecorder, want []sseEvent) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Errorf("stream status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type = %q, want text/event-stream", ct)
	}
	got, err := readEvents(rec.Body)
	if err != nil {
		t.Fatalf("read the events: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %v, want %v", i, got[i], want[i])
		}
	}
}

// TestTheAdapterReadsTheFaultLines reads the lines of a failure inside a
// request, and no other line.
func TestTheAdapterReadsTheFaultLines(t *testing.T) {
	cases := map[string]engine.FaultSign{
		faultLine:   {Kind: engine.FaultSuspected, Reason: faultText},
		endedLine:   {Kind: engine.FaultEnded, Reason: faultText},
		restartLine: {Kind: engine.FaultRestarting},
		runningLine: {Kind: engine.FaultOver},
		"fake engine: a request failed: something else":             {},
		"fake engine: the engine runs again and more":               {},
		"time=2026-03-04 level=INFO msg=\"request\" route=\"chat\"": {},
	}
	a := New(AdapterOptions{})
	for line, want := range cases {
		if got := a.ReadFault(line); got != want {
			t.Errorf("ReadFault(%q) = %+v, want %+v", line, got, want)
		}
	}
}

// TestAStoppedEngineReadsAsStarting asks a stopped engine over the network
// with the adapter. The health route needs no key, and the stopped engine
// reads as starting, which keeps its requests going.
func TestAStoppedEngineReadsAsStarting(t *testing.T) {
	srv, clock := newServer(t, func(c *Config) { c.Fail = FailRequest })
	clock.Advance(testLoad)
	if rec := ask(t, srv, http.MethodPost, engine.APIOpenAIChat.Path(), chat("hello", nil)); rec.Code != http.StatusInternalServerError {
		t.Fatalf("the first request: status %d, want 500", rec.Code)
	}
	ts := listen(t, srv)
	ep := engine.Endpoint{BaseURL: ts.URL}
	a := New(AdapterOptions{})
	state, err := a.Health(t.Context(), ep)
	if err != nil || state != engine.StateStarting {
		t.Errorf("Health = %q, %v; want starting", state, err)
	}
	ready, err := a.Ready(t.Context(), ep)
	if err != nil || ready.State != engine.StateStarting {
		t.Errorf("Ready = %+v, %v; want starting", ready, err)
	}
}
