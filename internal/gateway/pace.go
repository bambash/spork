package gateway

import (
	"io"
	"net/http"
	"time"
)

// bodyRate is the slowest average upload in bytes per second that the gateway
// waits for after the grace.
const bodyRate = 64 << 10

// pacedBody reads a request body and moves the read deadline of the
// connection as bytes arrive. It uses the real time and not the clock of the
// gateway, because the system enforces the deadline.
type pacedBody struct {
	r     io.Reader
	rc    *http.ResponseController
	start time.Time
	grace time.Duration
	got   int64
}

// Read sets the deadline for the bytes that the body has had so far, then
// reads.
func (p *pacedBody) Read(b []byte) (int, error) {
	// A writer without deadlines, such as a test recorder, has no slow client.
	_ = p.rc.SetReadDeadline(p.start.Add(p.grace + time.Duration(p.got)*time.Second/bodyRate))
	n, err := p.r.Read(b)
	p.got += int64(n)
	return n, err
}
