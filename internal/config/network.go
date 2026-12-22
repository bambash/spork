package config

import "net/netip"

// MaxNetworkAddresses is the most entries of network.addresses.
const MaxNetworkAddresses = 8

// networkRanges are the ranges that a further address of network.addresses
// may take. They are the ranges of the certificate of the workbench, less
// 127.0.0.0/8: a loopback address is never a further address. The table
// stays apart from the one in package tlscert, because tlscert imports this
// package. A test in tlscert keeps the two equal.
var networkRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("169.254.0.0/16"),
}

// Addrs returns the entries of Addresses that Validate accepts, each once,
// in their order. It leaves out every other entry.
func (n Network) Addrs() []netip.Addr {
	var out []netip.Addr
	seen := make(map[netip.Addr]bool, len(n.Addresses))
	for _, text := range n.Addresses {
		addr, ok := networkAddress(text)
		if !ok || seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	return out
}

// networkAddress reads one entry. It takes a plain IPv4 address in a range
// that the certificate of the workbench can name, and no loopback address.
// It refuses IPv6, zones, IPv4-mapped forms, ports, host names and wildcards,
// because the Host header of a request must match the text exactly.
func networkAddress(text string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(text)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, false
	}
	for _, r := range networkRanges {
		if r.Contains(addr) {
			return addr, true
		}
	}
	return netip.Addr{}, false
}
