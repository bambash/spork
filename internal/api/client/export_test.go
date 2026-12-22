package client

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/bambash/spork/internal/config"
)

// ReadRunInfoWith is ReadRunInfo with the boot ID of the test.
func ReadRunInfoWith(layout config.Layout, bootID func() (string, error)) (RunInfo, error) {
	return readRunInfo(layout, bootID)
}

// The functions of this file let the tests of package client_test replace
// the random source and the waits of a client, and look at its transport. A
// test replaces a value only while no request of the client runs.

// SetRand replaces the random source of the challenges.
func (c *Client) SetRand(random io.Reader) { c.rand = random }

// SetTimeouts replaces the waits of a new connection: the wait for the
// connection and the wait for the proof.
func (c *Client) SetTimeouts(connect, proof time.Duration) {
	c.connectTimeout = connect
	c.proofTimeout = proof
}

// HasProxy reports whether the transport of the client asks for a proxy.
func (c *Client) HasProxy() bool {
	return c.http.Transport.(*http.Transport).Proxy != nil
}

// Dial opens a connection as the client does for its transport. The
// transport names the address.
func (c *Client) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return c.dial(ctx, network, addr)
}

// The constants that the tests name.
const (
	ConnectTimeout = connectTimeout
	ProofTimeout   = proofTimeout
)
