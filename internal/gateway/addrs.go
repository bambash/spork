package gateway

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
)

// SystemAddrs returns the addresses of the network interfaces of this
// machine that another machine can use to reach it: no loopback, no
// link-local, no multicast and no unspecified address. A link-local address
// needs a zone, and a Host header cannot carry one. The list is read at each
// call, so it holds the addresses of that moment.
func SystemAddrs() ([]netip.Addr, error) {
	ifaddrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("read the addresses of the network interfaces: %w", err)
	}
	var out []netip.Addr
	for _, a := range ifaddrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipnet.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
			continue
		}
		if !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	return out, nil
}
