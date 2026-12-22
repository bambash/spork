package gateway

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// deadlineRecorder is a writer that records the read deadlines that are set
// on it. A test recorder has no connection, so it has no deadlines itself.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, t)
	return nil
}

// TestPacedBodyMovesTheDeadline checks the rate of the time limit: each 64 KiB
// that arrive give the body one second more, after the grace.
func TestPacedBodyMovesTheDeadline(t *testing.T) {
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	p := &pacedBody{
		r:     bytes.NewReader(make([]byte, 128<<10)),
		rc:    http.NewResponseController(w),
		start: start,
		grace: 30 * time.Second,
	}
	buf := make([]byte, 64<<10)
	for range 3 {
		if _, err := p.Read(buf); err != nil && !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	}
	if len(w.deadlines) != 3 {
		t.Fatalf("deadlines set = %d, want 3", len(w.deadlines))
	}
	if got := w.deadlines[0].Sub(start); got != 30*time.Second {
		t.Errorf("first deadline = grace %v, want 30s", got)
	}
	if got := w.deadlines[1].Sub(w.deadlines[0]); got != time.Second {
		t.Errorf("after 64 KiB the deadline moved %v, want 1s", got)
	}
	if got := w.deadlines[2].Sub(w.deadlines[0]); got != 2*time.Second {
		t.Errorf("after 128 KiB the deadline moved %v, want 2s", got)
	}
}

// TestNoReadDeadlineWithoutABody checks that a request with no body sets no
// read deadline. net/http reads ahead in the background for such a request,
// and a deadline there would cancel the request. A request with a body sets
// one before it reads.
func TestNoReadDeadlineWithoutABody(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	h := g.Internal()

	none := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(none, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if len(none.deadlines) != 0 {
		t.Errorf("a request with no body set %d read deadlines", len(none.deadlines))
	}

	withBody := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	h.ServeHTTP(withBody, req)
	if len(withBody.deadlines) == 0 {
		t.Error("a request with a body set no read deadline")
	}
}
