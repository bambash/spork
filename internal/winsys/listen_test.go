package winsys

import (
	"net"
	"testing"
	"time"
)

// loopbacks holds the two loopback addresses, each with a port that the
// system chooses. No test of this package listens on another address or on a
// fixed port.
var loopbacks = []struct {
	name    string
	address string
	ipv6    bool
}{
	{name: "IPv4", address: "127.0.0.1:0"},
	{name: "IPv6", address: "[::1]:0", ipv6: true},
}

// needIPv6Loopback skips a test on a machine that cannot bind the IPv6
// loopback address at all, for example because IPv6 is turned off.
func needIPv6Loopback(t *testing.T) {
	t.Helper()
	var plain net.ListenConfig
	probe, err := plain.Listen(t.Context(), "tcp", "[::1]:0")
	if err != nil {
		t.Skipf("this machine cannot bind [::1], so the IPv6 half of the test has nothing to check: %v", err)
	}
	probe.Close()
}

// checkListenerWorks connects to the listener and sends one byte through the
// connection that the listener accepts.
func checkListenerWorks(t *testing.T, listener net.Listener) {
	t.Helper()
	const deadline = 10 * time.Second

	received := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			received <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(deadline))
		_, err = conn.Read(make([]byte, 1))
		received <- err
	}()

	dialer := net.Dialer{Timeout: deadline}
	conn, err := dialer.DialContext(t.Context(), listener.Addr().Network(), listener.Addr().String())
	if err != nil {
		t.Fatalf("connect to the listener: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatalf("write to the listener: %v", err)
	}
	select {
	case err := <-received:
		if err != nil {
			t.Fatalf("the listener did not get the byte: %v", err)
		}
	case <-time.After(deadline):
		t.Fatal("the listener did not get the byte in time")
	}
}
