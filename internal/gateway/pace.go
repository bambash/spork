package gateway

import (
	"io"
	"net/http"
	"time"
)

// bodyRate is the slowest average upload in bytes per second that the gateway
// waits for after the grace.
const bodyRate = 64 << 10

// readStep is the most that one read asks for. The reader of a chunked body
// can wait for more bytes inside one read, so a small step keeps the idle
// limit close to the last byte.
const readStep = 64 << 10

// pacedBody reads a request body and moves the read deadline of the
// connection as bytes arrive. The deadline is the earlier of two: the total
// time, which grows with the bytes, and the idle time after the last read.
// The deadlines use the real time, because the system enforces them. now is
// the real time outside of tests.
type pacedBody struct {
	r  io.Reader
	rc *http.ResponseController
	// now gives the time. It is time.Now outside of tests.
	now   func() time.Time
	start time.Time
	grace time.Duration
	// idle is how long one read may wait for a byte.
	idle time.Duration
	got  int64
}

// Read sets the deadline for the bytes that the body has had so far, then
// reads.
func (p *pacedBody) Read(b []byte) (int, error) {
	b = b[:min(len(b), readStep)]
	deadline := p.start.Add(p.grace + time.Duration(p.got)*time.Second/bodyRate)
	if idle := p.now().Add(p.idle); idle.Before(deadline) {
		deadline = idle
	}
	// A writer without deadlines, such as a test recorder, has no slow client.
	_ = p.rc.SetReadDeadline(deadline)
	n, err := p.r.Read(b)
	p.got += int64(n)
	return n, err
}
