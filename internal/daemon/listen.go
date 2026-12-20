package daemon

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

const (
	// bindRetryLimit is how long a bind that finds its address in use tries
	// again. Microsoft documents that Windows can keep an address with
	// exclusive use taken for a time after its listener closed (design 2.4,
	// decision D32).
	bindRetryLimit = time.Second
	// bindRetryStep is the wait between two tries of a bind.
	bindRetryStep = 50 * time.Millisecond
)

// listenExclusive binds a TCP listener to host and port with exclusive use
// of the address, so no other program can bind the same address and port
// beside it. Port 0 lets the system choose. setting is the key of the
// setting that gives the port, for the error.
//
// A bind that finds the address in use tries again every bindRetryStep for
// up to bindRetryLimit. Then the error is an *Error with the code
// CodePortInUse.
//
// The function has nothing of the control listener in it, so the gateway
// can bind by the same rule.
func listenExclusive(ctx context.Context, clk clock, host string, port int, setting string) (net.Listener, error) {
	// tcp4: with "tcp", Go answers 0.0.0.0 with one socket for both
	// families, and that socket also takes IPv6 connections of the network.
	// The control listener and its Host check are IPv4 only.
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	deadline := clk.Now().Add(bindRetryLimit)
	for {
		ln, err := lc.Listen(ctx, "tcp4", addr)
		if err == nil {
			return ln, nil
		}
		if !addressInUse(err) {
			return nil, fmt.Errorf("bind %s: %w", addr, err)
		}
		if !clk.Now().Before(deadline) {
			return nil, portInUse(port, setting, err)
		}
		if err := clk.Sleep(ctx, bindRetryStep); err != nil {
			return nil, fmt.Errorf("bind %s: %w", addr, err)
		}
	}
}
