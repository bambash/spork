package api

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/tlscert"
)

// hostCacheLife is how long the addresses of the machine are kept. A request
// reads them, and an address can come or go while the daemon runs, as when
// the machine joins another network.
const hostCacheLife = 5 * time.Second

// hostRules hold the hosts that the Host check accepts and the origins that
// the Origin check accepts, and tell a request of this machine from one of
// the network.
//
// On loopback the listener holds 127.0.0.1 with the control port, and that is
// the one host. On every address the listener holds the port on every IPv4
// address of the machine, so no other program of the machine answers there.
// The hosts are then 127.0.0.1 and each private IPv4 address of the machine
// that the certificate can name, each with the port. The host name of the machine is not a host: a name that a DNS or
// a name service gives can point anywhere, and no certificate names it.
//
// On every address the listener serves plain HTTP to this machine, on the one
// port, and TLS as well when it holds a certificate. Plain HTTP from another
// machine is refused or sent to HTTPS (checkTransport).
type hostRules struct {
	// port is the control port as text.
	port string
	// network says that the listener holds every IPv4 address.
	network bool
	// https says that the listener serves TLS, with the certificate of the
	// workbench. Without it, no device of the network can reach the workbench.
	https bool
	// further are the further addresses of network.addresses. They are hosts
	// of the network listener, and they never make a request local. They are
	// not read from the machine, so fromThisMachine does not take them.
	further []netip.Addr
	// addrs returns the addresses of the machine.
	addrs func() ([]netip.Addr, error)
	now   func() time.Time
	log   *slog.Logger

	mu sync.Mutex
	// read says that machine holds a reading, made at readAt.
	read    bool
	readAt  time.Time
	machine []netip.Addr
}

func newHostRules(port int, network bool, addrs func() ([]netip.Addr, error),
	now func() time.Time, log *slog.Logger) *hostRules {
	return &hostRules{port: strconv.Itoa(port), network: network, addrs: addrs, now: now, log: log}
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
	for _, a := range h.namedAddrs() {
		out = append(out, net.JoinHostPort(a.String(), h.port))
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
// this server, under the scheme of the request: https:// for a request over
// TLS, http:// for a plain one, and one of the hosts of the server.
func (h *hostRules) allowedOrigin(origin string, overTLS bool) bool {
	scheme := "http://"
	if overTLS {
		scheme = "https://"
	}
	if httpguard.AllowedOrigin(origin, []string{scheme + h.loopbackHost()}) {
		return true
	}
	if !h.network {
		return false
	}
	hosts := h.hosts()
	origins := make([]string, 0, len(hosts))
	for _, host := range hosts {
		origins = append(origins, scheme+host)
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
	return slices.Contains(h.machineNow(), ip)
}

// workbenchURLs returns the addresses at which a browser opens the workbench
// now: 127.0.0.1 over plain HTTP, and on every address each IPv4 address of
// the machine, over HTTPS when the listener serves it.
func (h *hostRules) workbenchURLs() []string {
	out := []string{"http://" + h.loopbackHost() + "/"}
	if !h.network {
		return out
	}
	for _, a := range h.namedAddrs() {
		out = append(out, h.scheme()+"://"+net.JoinHostPort(a.String(), h.port)+"/")
	}
	return out
}

// networkURLs returns the https addresses at which another device opens the
// workbench now. It is nil in loopback mode and when the listener serves no
// TLS.
func (h *hostRules) networkURLs() []string {
	if !h.network || !h.https {
		return nil
	}
	var out []string
	for _, a := range h.namedAddrs() {
		out = append(out, "https://"+net.JoinHostPort(a.String(), h.port)+"/")
	}
	return out
}

// namedAddrs returns the addresses of the machine that the certificate of the
// authority can name: the private IPv4 addresses that tlscert.Permitted accepts.
// The Host allow-list and the URLs use only these, so a host the certificate
// could not name is never offered. fromThisMachine still uses every address.
func (h *hostRules) namedAddrs() []netip.Addr {
	var out []netip.Addr
	for _, a := range h.machineNow() {
		if tlscert.Permitted(a) {
			out = append(out, a)
		}
	}
	// The further addresses come last, so the first URL does not change. A
	// loopback address is no further address: the loopback host is always
	// held.
	for _, a := range h.further {
		if tlscert.Permitted(a) && !a.IsLoopback() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// local reports whether a request counts as one of this machine. A request
// under a further address never does: a forwarded port can deliver a request
// of another device from a loopback address.
func (h *hostRules) local(r *http.Request) bool {
	if !h.fromThisMachine(r.RemoteAddr) {
		return false
	}
	return !h.network || !h.furtherHost(r.Host)
}

// furtherHost reports whether the Host value of a request names one of the
// further addresses, with the port of the listener.
func (h *hostRules) furtherHost(host string) bool {
	for _, a := range h.further {
		if httpguard.AllowedHost(host, []string{net.JoinHostPort(a.String(), h.port)}) {
			return true
		}
	}
	return false
}

// scheme is the scheme of the addresses for the machine: https when the
// listener serves TLS, and http otherwise.
func (h *hostRules) scheme() string {
	if h.https {
		return "https"
	}
	return "http"
}

// machineNow returns the IPv4 addresses of the machine, read at most once in
// hostCacheLife. What cannot be read is left out, so the checks fail closed.
// The listener holds IPv4 only, so an IPv6 address is left out too.
func (h *hostRules) machineNow() []netip.Addr {
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.read && !now.Before(h.readAt) && now.Sub(h.readAt) < hostCacheLife {
		return h.machine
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
	h.machine, h.read, h.readAt = machine, true, now
	return machine
}
