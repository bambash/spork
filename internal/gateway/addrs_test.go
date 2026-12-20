package gateway_test

import (
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// SystemAddrs reads the interface list only. It keeps no address that another
// machine cannot use: no loopback, link-local, multicast or unspecified one.
func TestSystemAddrsLeavesOutLoopbackAndLinkLocal(t *testing.T) {
	addrs, err := gateway.SystemAddrs()
	if err != nil {
		t.Fatalf("SystemAddrs: %v", err)
	}
	for _, a := range addrs {
		if a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
			t.Errorf("SystemAddrs holds %s, which other machines cannot use", a)
		}
	}
}
