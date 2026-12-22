package config

import (
	"net/netip"
	"slices"
	"testing"
)

func TestNetworkAddrs(t *testing.T) {
	tests := []struct {
		text string
		ok   bool
	}{
		// The first and the last address of each range pass.
		{"10.0.0.0", true},
		{"10.255.255.255", true},
		{"172.16.0.0", true},
		{"172.31.255.255", true},
		{"192.168.0.0", true},
		{"192.168.255.255", true},
		{"100.64.0.0", true},
		{"100.127.255.255", true},
		{"169.254.0.0", true},
		{"169.254.255.255", true},
		{"192.168.1.20", true},
		// The address before and after each range is refused.
		{"9.255.255.255", false},
		{"11.0.0.0", false},
		{"172.15.255.255", false},
		{"172.32.0.0", false},
		{"192.167.255.255", false},
		{"192.169.0.0", false},
		{"100.63.255.255", false},
		{"100.128.0.0", false},
		{"169.253.255.255", false},
		{"169.255.0.0", false},
		// Loopback, the unspecified address and a public address are refused.
		{"127.0.0.1", false},
		{"0.0.0.0", false},
		{"192.0.2.10", false},
		// IPv6, a zone and the IPv4-mapped form are refused.
		{"::1", false},
		{"fd00::1", false},
		{"::ffff:192.168.1.20", false},
		{"fe80::1%eth0", false},
		// A port, a network, a wildcard, a host name, an empty text and a
		// text with a space are refused.
		{"192.168.1.20:7775", false},
		{"192.168.1.0/24", false},
		{"*", false},
		{"pc.example", false},
		{"", false},
		{"192.168.1.20 ", false},
		{" 192.168.1.20", false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			cfg := Default()
			cfg.Network.Addresses = []string{tt.text}
			got := cfg.Network.Addrs()
			if ok := len(got) == 1; ok != tt.ok {
				t.Errorf("Addrs(%q) = %v, want accepted = %v", tt.text, got, tt.ok)
			}
			_, valid := networkAddress(tt.text)
			if valid != tt.ok {
				t.Errorf("networkAddress(%q) = %v, want %v", tt.text, valid, tt.ok)
			}
		})
	}
}

func TestNetworkAddrsKeepsEachOnce(t *testing.T) {
	n := Network{Addresses: []string{"192.168.1.20", "10.0.0.5", "192.168.1.20", "bad", "10.0.0.5", "172.16.0.1"}}
	want := []netip.Addr{
		netip.MustParseAddr("192.168.1.20"),
		netip.MustParseAddr("10.0.0.5"),
		netip.MustParseAddr("172.16.0.1"),
	}
	if got := n.Addrs(); !slices.Equal(got, want) {
		t.Errorf("Addrs() = %v, want %v", got, want)
	}
	if got := (Network{}).Addrs(); len(got) != 0 {
		t.Errorf("Addrs() of no entries = %v, want none", got)
	}
}
