// Package gatewaytest holds what the tests of the gateway and of the control
// API share: an engine that records what it receives, and a clock that
// holds a stream until the test lets it go.
//
// The engine is the fake engine behind a listener on a loopback port that
// the system chooses. No test starts a process.
package gatewaytest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// Key is the engine key of the tests. It is not a real key.
const Key = "gw-test-engine-key-not-real-0123456789"

// Clock is a clock for the fake engine that makes it wait. Every wait of
// the engine needs one permit from Allow, so a test decides when the next
// token of a stream is written. The time moves by the time that the engine
// waited for.
type Clock struct {
	*fake.ManualClock
	permits chan struct{}
	free    chan struct{}
	once    sync.Once
}

// NewClock returns a clock with no permit.
func NewClock() *Clock {
	return &Clock{
		ManualClock: fake.NewManualClock(time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)),
		permits:     make(chan struct{}, 4096),
		free:        make(chan struct{}),
	}
}

// Allow lets the engine finish n more waits.
func (c *Clock) Allow(n int) {
	for range n {
		c.permits <- struct{}{}
	}
}

// Free lets the engine wait for nothing from now on.
func (c *Clock) Free() { c.once.Do(func() { close(c.free) }) }

// Sleep waits for a permit, or until ctx ends. A wait of no time needs
// none.
func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-c.permits:
		return c.ManualClock.Sleep(ctx, d)
	case <-c.free:
		return c.ManualClock.Sleep(ctx, d)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Request is what the engine received.
type Request struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

// Engine is a fake engine behind a listener, with a record of every request
// that reaches it.
type Engine struct {
	// Fake is the engine itself. Its Stats show what it did.
	Fake *fake.Server
	// Server is the listener. Its URL is the base URL of the engine.
	Server *httptest.Server
	// Clock holds the engine's waits. A fresh engine has no permit, so give
	// it some before a request for text that must finish.
	Clock *Clock

	mu   sync.Mutex
	reqs []Request
}

// NewEngine starts a ready fake engine that serves model and takes key. The
// change functions set more of its configuration before it starts. It stops
// when the test ends.
func NewEngine(t testing.TB, model, key string, change ...func(*fake.Config)) *Engine {
	t.Helper()
	clock := NewClock()
	cfg := fake.Config{
		Model:         model,
		ContextLength: 4096,
		Key:           engine.NewSecret(key),
		Speed:         50,
		Clock:         clock,
	}
	for _, c := range change {
		c(&cfg)
	}
	srv, err := fake.NewServer(cfg)
	if err != nil {
		t.Fatalf("start the fake engine: %v", err)
	}
	e := &Engine{Fake: srv, Clock: clock}
	e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.reqs = append(e.reqs, Request{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), body})
		e.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		srv.Close()
		e.Server.Close()
	})
	return e
}

// Requests returns the requests that reached the engine, oldest first.
func (e *Engine) Requests() []Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Request(nil), e.reqs...)
}

// Eventually polls until check is true, or fails the test after a few
// seconds. It is for facts that hold a moment after the event that causes
// them, such as the end of a request in another goroutine.
func Eventually(t testing.TB, what string, check func() bool) {
	t.Helper()
	EventuallyWithin(t, 10*time.Second, what, check)
}

// EventuallyWithin is Eventually with its own limit, for a fact of a slower
// path, such as a reply that runs for a while in a daemon test.
func EventuallyWithin(t testing.TB, limit time.Duration, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out while waiting for: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
