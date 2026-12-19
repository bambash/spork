package winsys

import (
	"context"
	"net"
	"net/netip"
	"os"
	"testing"
)

// TestTCPListenersFindsTheListenerOfThisProcess listens on a port that the
// system chooses on the loopback address. It reads the table and touches no
// other program's port.
func TestTCPListenersFindsTheListenerOfThisProcess(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	port := uint16(ln.Addr().(*net.TCPAddr).Port)

	listeners, err := TCPListeners()
	if err != nil {
		t.Fatalf("TCPListeners: %v", err)
	}
	want := TCPListener{Address: netip.MustParseAddr("127.0.0.1"), Port: port, PID: uint32(os.Getpid())}
	matches := 0
	for _, l := range listeners {
		if l.Port == port && l == want {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("found %d entries for the listener of this process, want 1; entries = %+v", matches, listeners)
	}
}
