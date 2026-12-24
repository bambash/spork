//go:build !linux

package daemon

import (
	"net"
	"strconv"
)

// holdKeepsReleasedPort is false outside Linux: the release closes the
// listener, so another program can take the port at once (D1672).
const holdKeepsReleasedPort = false

// portHold keeps one port of 127.0.0.1 for a test with a listener. Outside
// Linux, a program can take the port once the listener is closed (D1644).
type portHold struct {
	ln   net.Listener
	port int
}

// holdPortNumber holds the port. Port 0 lets the system choose.
func holdPortNumber(port int) (*portHold, error) {
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return &portHold{ln: ln, port: ln.Addr().(*net.TCPAddr).Port}, nil
}

// share closes the listener, so a program can listen on the port. Another
// program can take the port at once. Windows gives the ports of port 0 in
// rising order, which makes a quick reuse less likely but does not prevent it.
func (h *portHold) share() error { return h.ln.Close() }

// free gives the port back to the system. It can come after share.
func (h *portHold) free() { _ = h.ln.Close() }
