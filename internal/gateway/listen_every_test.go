//go:build !windows

package gateway

import (
	"net"
	"testing"
)

// The test binds every IPv4 address of the machine with a port that the
// system chooses, and [::1] with the same port. It does not run on Windows,
// where the firewall can ask a person about a program that listens for
// other machines.
func TestListenOnEveryAddressHoldsBothFamilies(t *testing.T) {
	listeners, err := ListenWith(ListenOptions{LAN: true}, "0.0.0.0", 0)
	if err != nil {
		t.Fatalf("ListenWith: %v", err)
	}
	t.Cleanup(func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	})
	if len(listeners) == 0 {
		t.Fatal("no listener")
	}
	first, ok := listeners[0].Addr().(*net.TCPAddr)
	if !ok || first.IP.To4() == nil || !first.IP.IsUnspecified() {
		t.Fatalf("the first listener holds %v, want 0.0.0.0", listeners[0].Addr())
	}
	if len(listeners) == 1 {
		t.Skip("this machine has no IPv6 loopback address")
	}
	second, ok := listeners[1].Addr().(*net.TCPAddr)
	if !ok || !second.IP.IsLoopback() || second.IP.To4() != nil || second.Port != first.Port {
		t.Errorf("the second listener holds %v, want [::1] with the port %d", listeners[1].Addr(), first.Port)
	}
}
