package gateway

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// leaveModel is the model of the test that a client leaves.
const leaveModel = "mirepoix-9b"

// stuckBody is an error body of which only a part comes. The next read waits
// until the request ends, as a read from a slow engine does.
type stuckBody struct {
	ctx             context.Context
	part            io.Reader
	reading, closed chan struct{}
	read, end       sync.Once
}

func (b *stuckBody) Read(p []byte) (int, error) {
	if n, _ := b.part.Read(p); n > 0 {
		return n, nil
	}
	b.read.Do(func() { close(b.reading) })
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *stuckBody) Close() error {
	b.end.Do(func() { close(b.closed) })
	return nil
}

// roundTrip is a transport that is a function.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// oneTarget is the list of one ready instance.
type oneTarget struct{ t Target }

func (o oneTarget) Targets() []Target { return []Target{o.t} }

// recordChan passes each record on to a channel.
type recordChan chan Finished

func (c recordChan) Observe(f Finished) { c <- f }

// syncBuffer is a log that is safe for concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestAClientThatLeavesWhileAnErrorIsRead is the case of a client that goes
// away while the gateway reads the error body of an engine. The body must
// close, and the record must have the status of the engine: no code, because
// the error was not read whole, and no failure of the gateway.
func TestAClientThatLeavesWhileAnErrorIsRead(t *testing.T) {
	records := make(recordChan, 2)
	logs := &syncBuffer{}
	gw, err := New(Options{
		Targets: oneTarget{Target{
			InstanceID: "inst-1",
			ModelID:    "org/" + leaveModel,
			Names:      []string{leaveModel, "org/" + leaveModel},
			Endpoint:   engine.Endpoint{BaseURL: "http://127.0.0.1:1", Key: engine.NewSecret("test-engine-key")},
		}},
		Observer: records,
		Logger:   slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	reading, closed := make(chan struct{}), make(chan struct{})
	gw.proxy.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		return &http.Response{
			StatusCode:    http.StatusInternalServerError,
			Header:        http.Header{"Content-Type": []string{"application/json"}},
			ContentLength: 500,
			Request:       r,
			Body: &stuckBody{
				ctx:     r.Context(),
				part:    strings.NewReader(`{"error":{"message":"half`),
				reading: reading,
				closed:  closed,
			},
		}, nil
	})

	// A real server is needed: it cancels the context of the request when the
	// client leaves.
	srv := httptest.NewServer(gw.Internal())
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"`+leaveModel+`","stream":false,"max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := client.Do(req); err == nil {
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
	}()

	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway did not start to read the error body in 10 seconds")
	}
	cancel()

	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the error body was not closed in 10 seconds after the client left")
	}
	var rec Finished
	select {
	case rec = <-records:
	case <-time.After(10 * time.Second):
		t.Fatal("no record in 10 seconds")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the client call did not end in 10 seconds")
	}

	if n := len(records); n != 0 {
		t.Errorf("records = %d more, want exactly one", n)
	}
	if rec.Status != http.StatusInternalServerError {
		t.Errorf("record status = %d, want 500", rec.Status)
	}
	if rec.Code != "" {
		t.Errorf("record code = %q, want none", rec.Code)
	}
	log := logs.String()
	if n := strings.Count(log, "gateway request"); n != 1 {
		t.Errorf("log has %d request lines, want 1: %s", n, log)
	}
	for _, text := range []string{"reply_aborted", "the request to an engine failed"} {
		if strings.Contains(log, text) {
			t.Errorf("the log holds %q: %s", text, log)
		}
	}
}
