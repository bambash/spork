//go:build !windows

package winsys

import (
	"net"
	"testing"
)

func TestControlExclusiveDoesNothing(t *testing.T) {
	// The function does not use its arguments, so it needs no socket.
	if err := ControlExclusive("tcp", "127.0.0.1:0", nil); err != nil {
		t.Errorf("ControlExclusive: error = %v, want nil", err)
	}
}

func TestListenerWithControlExclusiveWorks(t *testing.T) {
	for _, loopback := range loopbacks {
		t.Run(loopback.name, func(t *testing.T) {
			if loopback.ipv6 {
				needIPv6Loopback(t)
			}
			config := net.ListenConfig{Control: ControlExclusive}
			listener, err := config.Listen(t.Context(), "tcp", loopback.address)
			if err != nil {
				t.Fatalf("listen with ControlExclusive: %v", err)
			}
			defer listener.Close()
			checkListenerWorks(t, listener)

			// The function can do nothing here because the system keeps the
			// port for the listener by itself.
			var plain net.ListenConfig
			second, err := plain.Listen(t.Context(), "tcp", listener.Addr().String())
			if err == nil {
				second.Close()
				t.Error("a second listener got the address and port of the first one")
			}
		})
	}
}
