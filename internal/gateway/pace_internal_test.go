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

// TestReadBodyMovesTheDeadlineAndClearsIt reads a body of 128 KiB through
// readBody. The deadlines that the writer records must move later as the bytes
// arrive, and the last one must be the zero time, which clears the deadline.
// Without pacedBody no deadline is recorded, and without the reset the last
// one is not zero.
func TestReadBodyMovesTheDeadlineAndClearsIt(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	const size = 128 << 10
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(make([]byte, size)))
	body, p := g.readBody(w, r)
	if p != nil {
		t.Fatalf("readBody refused the body: %s", p.message)
	}
	if len(body) != size {
		t.Fatalf("readBody returned %d bytes, want %d", len(body), size)
	}
	d := w.deadlines
	if len(d) < 3 {
		t.Fatalf("deadlines set = %d, want one for each read and the reset", len(d))
	}
	if !d[len(d)-1].IsZero() {
		t.Errorf("the last deadline is %v, want the zero time that clears it", d[len(d)-1])
	}
	for i := 1; i < len(d)-1; i++ {
		if d[i].Before(d[i-1]) {
			t.Errorf("deadline %d is earlier than deadline %d", i, i-1)
		}
	}
	// The read that ends the body sees all 128 KiB, so the deadline before
	// the reset is two seconds after the first one.
	if got := d[len(d)-2].Sub(d[0]); got != 2*time.Second {
		t.Errorf("after 128 KiB the deadline moved %v, want 2s", got)
	}
}
