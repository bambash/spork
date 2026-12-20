package api

import (
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/httpguard"
)

// hostCacheLife is how long the addresses and the name of the machine are
// kept. A request reads them, and an address can come or go while the
// daemon runs, as when the machine joins another network.
const hostCacheLife = 5 * time.Second

// hostRules hold the hosts that the Host check accepts and the origins that
// the Origin check accepts, and tell a request of this machine from one of
// the network.
//
// On loopback the listener holds 127.0.0.1 with the control port, and that
// is the one host. On every address the listener holds the port on every
// IPv4 address of the machine, with exclusive use, so no other program of
// the machine answers there. The hosts are then 127.0.0.1, each IPv4 address
// of the machine and the host name of the machine, each with the port. Any
// other name is refused: a name that a DNS server gives can point anywhere.
type hostRules struct {
	// port is the control port as text.
	port string
	// network says that the listener holds every IPv4 address.
	network bool
	// addrs returns the addresses of the machine.
	addrs func() ([]netip.Addr, error)
	// hostName returns the host name of the machine.
	hostName func() (string, error)
	now      func() time.Time
	log      *slog.Logger

	mu sync.Mutex
	// read says that machine and name hold a reading, made at readAt.
	read    bool
	readAt  time.Time
	machine []netip.Addr
	name    string
}

func newHostRules(port int, network bool, addrs func() ([]netip.Addr, error), hostName func() (string, error),
	now func() time.Time, log *slog.Logger) *hostRules {
	return &hostRules{port: strconv.Itoa(port), network: network, addrs: addrs, hostName: hostName, now: now, log: log}
}

// loopbackHost is 127.0.0.1 with the control port. The listener holds it in
// both modes.
func (h *hostRules) loopbackHost() string { return "127.0.0.1:" + h.port }

// hosts returns the hosts that the Host check accepts now.
func (h *hostRules) hosts() []string {
	out := []string{h.loopbackHost()}
	if !h.network {
		return out
	}
	machine, name := h.machineNow()
	for _, a := range machine {
		out = append(out, net.JoinHostPort(a.String(), h.port))
	}
	if name != "" {
		out = append(out, name+":"+h.port)
	}
	return out
}

// allowedHost reports whether the Host value of a request names this server.
// The loopback host needs no reading of the machine.
func (h *hostRules) allowedHost(host string) bool {
	if httpguard.AllowedHost(host, []string{h.loopbackHost()}) {
		return true
	}
	return h.network && httpguard.AllowedHost(host, h.hosts())
}

// allowedOrigin reports whether the Origin value of a request is a page of
// this server: http:// and one of its hosts.
func (h *hostRules) allowedOrigin(origin string) bool {
	if httpguard.AllowedOrigin(origin, []string{"http://" + h.loopbackHost()}) {
		return true
	}
	if !h.network {
		return false
	}
	hosts := h.hosts()
	origins := make([]string, len(hosts))
	for i, host := range hosts {
		origins[i] = "http://" + host
	}
	return httpguard.AllowedOrigin(origin, origins)
}

// fromThisMachine reports whether a request came from this machine: from a
// loopback address, or from an address of the machine. remoteAddr is the
// RemoteAddr of the request. On loopback every request does, because the
// listener takes no other connection.
func (h *hostRules) fromThisMachine(remoteAddr string) bool {
	if !h.network {
		return true
	}
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap()
	if ip.IsLoopback() {
		return true
	}
	machine, _ := h.machineNow()
	return slices.Contains(machine, ip)
}

// workbenchURLs returns the addresses at which a browser opens the
// workbench now: 127.0.0.1, and on every address each IPv4 address of the
// machine.
func (h *hostRules) workbenchURLs() []string {
	out := []string{"http://" + h.loopbackHost() + "/"}
	if !h.network {
		return out
	}
	machine, _ := h.machineNow()
	for _, a := range machine {
		out = append(out, "http://"+net.JoinHostPort(a.String(), h.port)+"/")
	}
	return out
}

// machineNow returns the IPv4 addresses and the host name of the machine,
// read at most once in hostCacheLife. What cannot be read is left out, so
// the checks fail closed. The listener holds IPv4 only, so an IPv6 address
// is left out too.
func (h *hostRules) machineNow() ([]netip.Addr, string) {
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.read && !now.Before(h.readAt) && now.Sub(h.readAt) < hostCacheLife {
		return h.machine, h.name
	}
	// A new slice each time: a caller may still range over the old one.
	var machine []netip.Addr
	addrs, err := h.addrs()
	if err != nil {
		h.log.Warn("the addresses of this machine could not be read, so the workbench answers under 127.0.0.1 only until they can be",
			slog.String("error", err.Error()))
		// A list that comes with an error is not trusted: none of its
		// addresses is accepted.
		addrs = nil
	}
	for _, a := range addrs {
		if a = a.Unmap(); a.Is4() && !a.IsLoopback() && !a.IsUnspecified() && !slices.Contains(machine, a) {
			machine = append(machine, a)
		}
	}
	name := ""
	if n, err := h.hostName(); err == nil && validHostName(n) {
		name = strings.ToLower(n)
	}
	h.machine, h.name, h.read, h.readAt = machine, name, true, now
	return machine, name
}

// validHostName reports whether name is a host name as a browser sends it:
// letters, digits, hyphens and dots, and not an IP address.
func validHostName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	// The name localhost and the names under it are never a host of the
	// server: a browser resolves them on the machine, where another program
	// may hold the same port (see checkHost).
	if lower := strings.ToLower(name); lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return false
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return false
	}
	for _, c := range name {
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (c < '0' || c > '9') && c != '-' && c != '.' {
			return false
		}
	}
	return true
}
