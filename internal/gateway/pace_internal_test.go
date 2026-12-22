package gateway

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"testing"
	"testing/iotest"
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
// that arrive give the body one second more, after the grace. The idle limit
// is an hour here, so it does not end the body first.
func TestPacedBodyMovesTheDeadline(t *testing.T) {
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	p := &pacedBody{
		r:     bytes.NewReader(make([]byte, 128<<10)),
		rc:    http.NewResponseController(w),
		now:   time.Now,
		start: start,
		grace: 30 * time.Second,
		idle:  time.Hour,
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

// TestTheIdleLimitEndsBeforeTheTotal checks the earlier of the two deadlines.
// The total one grows with the bytes, so after a long body it is far away; the
// idle one is thirty seconds after the read. Without the idle limit the second
// case would get the total deadline, 990 seconds after the start.
func TestTheIdleLimitEndsBeforeTheTotal(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	tests := []struct {
		name string
		now  time.Duration // the time since start at the read
		got  int64         // the bytes that arrived before the read
		want time.Duration // the deadline, since start
	}{
		{"at the start", 0, 0, 30 * time.Second},
		{"after 60 MiB that arrived at 2 s", 2 * time.Second, 60 << 20, 32 * time.Second},
		{"no byte at 10 s", 10 * time.Second, 0, 30 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			p := &pacedBody{
				r:     bytes.NewReader([]byte{'x'}),
				rc:    http.NewResponseController(w),
				now:   func() time.Time { return start.Add(tt.now) },
				start: start,
				grace: 30 * time.Second,
				idle:  30 * time.Second,
				got:   tt.got,
			}
			if _, err := p.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if len(w.deadlines) != 1 {
				t.Fatalf("deadlines set = %d, want 1", len(w.deadlines))
			}
			if got := w.deadlines[0].Sub(start); got != tt.want {
				t.Errorf("deadline = %v after the start, want %v", got, tt.want)
			}
		})
	}
}

// recordingReader records the size of each read that it gets.
type recordingReader struct {
	sizes []int
}

func (r *recordingReader) Read(b []byte) (int, error) {
	r.sizes = append(r.sizes, len(b))
	return 0, io.EOF
}

// TestPacedBodyAsksForOneStep checks that one read passes at most readStep
// bytes to the reader, however large its buffer is.
func TestPacedBodyAsksForOneStep(t *testing.T) {
	rr := &recordingReader{}
	p := &pacedBody{
		r:     rr,
		rc:    http.NewResponseController(httptest.NewRecorder()),
		now:   time.Now,
		start: time.Now(),
		grace: time.Minute,
		idle:  time.Hour,
	}
	if _, err := p.Read(make([]byte, 256<<10)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if len(rr.sizes) != 1 || rr.sizes[0] != readStep {
		t.Errorf("the reader got reads of %v bytes, want one of %d", rr.sizes, readStep)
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

// TestOneStepOfAChunkedBodyHasOneDeadline: one Read sets one read deadline,
// and it returns the bytes of one step. The source gives one byte at a time,
// so a read of a chunked body ends at the end of a chunk or at the step, and
// not at one byte.
func TestOneStepOfAChunkedBodyHasOneDeadline(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		chunked bool
		want    int
	}{
		{"a body with a length", strings.Repeat("x", 100), false, 1},
		{"chunks of one byte", strings.Repeat("1\r\na\r\n", 100) + "0\r\n\r\n", true, 1},
		{"one chunk of 100 bytes", "64\r\n" + strings.Repeat("x", 100) + "\r\n0\r\n\r\n", true, 100},
		{"one chunk of two steps", "20000\r\n" + strings.Repeat("x", 128<<10) + "\r\n0\r\n\r\n", true, readStep},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r io.Reader = iotest.OneByteReader(strings.NewReader(tt.body))
			if tt.chunked {
				r = httputil.NewChunkedReader(r)
			}
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			p := &pacedBody{
				r:     r,
				rc:    http.NewResponseController(w),
				now:   time.Now,
				start: time.Now(),
				grace: 30 * time.Second,
				idle:  30 * time.Second,
			}
			n, err := p.Read(make([]byte, 256<<10))
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if n != tt.want {
				t.Errorf("one read gave %d bytes, want %d", n, tt.want)
			}
			if len(w.deadlines) != 1 {
				t.Errorf("one read set %d deadlines, want 1", len(w.deadlines))
			}
		})
	}
}

// TestReadBodyMovesTheDeadlineAndClearsIt reads a body of 128 KiB through
// readBody. The deadlines that the writer records must move later as the bytes
// arrive, and the last one must be the zero time, which clears the deadline.
// Without pacedBody no deadline is recorded, and without the reset the last
// one is not zero. The idle limit is an hour, so the total rule alone sets the
// deadlines.
func TestReadBodyMovesTheDeadlineAndClearsIt(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler), BodyIdle: time.Hour})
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
	if body.size != size {
		t.Fatalf("readBody returned %d bytes, want %d", body.size, size)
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
