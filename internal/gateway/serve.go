package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// held is the set of names that the gateway answers to.
type held struct {
	hosts   []string
	origins []string
	// network says that a listener holds an address that other machines
	// reach: a listener on every address or on an address that is not
	// loopback.
	network bool
}

// holdOf builds the set from the listeners that are bound. The hosts are
// the addresses that the gateway itself holds, each with its port. A
// listener on every address holds 127.0.0.1 and each address in machine.
// When a listener is on the network, each address in further joins too: an
// address that forwards to this machine, which no interface holds. A
// listener on loopback takes no further address. The name localhost is added
// when the gateway holds a loopback address: a client that is set up with
// localhost reaches one of the held addresses, and the gateway holds both
// loopback addresses, so no other program can answer for the name.
func holdOf(listeners []net.Listener, machine, further []netip.Addr) *held {
	var h held
	add := func(host string) {
		if !slices.Contains(h.hosts, host) {
			h.hosts = append(h.hosts, host)
			h.origins = append(h.origins, "http://"+host)
		}
	}
	port := ""
	loopback := false
	for _, l := range listeners {
		tcp, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(tcp.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		port = strconv.Itoa(tcp.Port)
		if !ip.IsUnspecified() {
			add(net.JoinHostPort(ip.String(), port))
			loopback = loopback || ip.IsLoopback()
			h.network = h.network || !ip.IsLoopback()
			continue
		}
		add(net.JoinHostPort(loopback4, port))
		if ip.Is6() {
			add(net.JoinHostPort(loopback6, port))
		}
		loopback = true
		h.network = true
		for _, a := range machine {
			add(net.JoinHostPort(a.String(), port))
		}
	}
	if h.network && port != "" {
		for _, a := range further {
			add(net.JoinHostPort(a.String(), port))
		}
	}
	if loopback && port != "" {
		add("localhost:" + port)
	}
	return &h
}

// machineAddrs returns the addresses of the machine when a listener is
// bound to every address, and nil otherwise. When they cannot be read, the
// gateway answers under its loopback names only.
func (g *Gateway) machineAddrs(listeners []net.Listener) []netip.Addr {
	for _, l := range listeners {
		tcp, ok := l.Addr().(*net.TCPAddr)
		if !ok || !tcp.IP.IsUnspecified() {
			continue
		}
		addrs, err := g.addrs()
		if err != nil {
			g.log.Warn("the addresses of this machine could not be read, so the gateway answers under 127.0.0.1 and localhost only",
				"error", err)
		}
		return addrs
	}
	return nil
}

// Serve serves the public handler on the listeners until Shutdown or an
// error ends it. It sets the Host and Origin allow-lists from the addresses
// of the listeners first. For a listener on every address it reads the
// addresses of the machine at that moment. Serve returns nil after Shutdown.
//
// The server has no read or write timeout for a request: a long prompt can
// take minutes before the first token, and a stream has no end that is known
// in advance. The head of a request is at most 64 KiB, and the server answers
// a larger one with 431. A request body has a time limit of its own, which
// grows with the bytes that arrive (see readBody).
func (g *Gateway) Serve(listeners []net.Listener) error {
	if len(listeners) == 0 {
		return errors.New("serve the gateway: there is no listener")
	}
	srv := &http.Server{
		Handler:           g.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	g.mu.Lock()
	if g.closed {
		// Shutdown came first. Serve closes the listeners, as a server that
		// was shut down does.
		g.mu.Unlock()
		for _, l := range listeners {
			_ = l.Close()
		}
		return nil
	}
	if g.srv != nil {
		g.mu.Unlock()
		return errors.New("serve the gateway: it serves already")
	}
	g.srv = srv
	g.mu.Unlock()
	g.held.Store(holdOf(listeners, g.machineAddrs(listeners), g.further))

	errs := make(chan error, len(listeners))
	var wg sync.WaitGroup
	for _, l := range listeners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("serve the gateway on %s: %w", l.Addr(), err)
				_ = srv.Close()
			}
		}()
	}
	wg.Wait()
	close(errs)
	return <-errs
}

// Shutdown stops the listeners and waits for the requests that run until ctx
// ends. Then it closes them. It is safe to call before Serve, and more than
// once. A Serve that starts after Shutdown closes its listeners and returns.
func (g *Gateway) Shutdown(ctx context.Context) error {
	g.mu.Lock()
	g.closed = true
	srv := g.srv
	g.mu.Unlock()
	defer g.transport.CloseIdleConnections()
	if srv == nil {
		return nil
	}
	err := srv.Shutdown(ctx)
	if err != nil {
		_ = srv.Close()
	}
	return err
}

// firstHost returns the host that a message names for a person.
func (h *held) firstHost() string {
	if h == nil || len(h.hosts) == 0 {
		return ""
	}
	return h.hosts[0]
}

// networkHostMessage is the refusal of a Host on the network. It names the
// setting and where the accepted addresses are listed, and no address: a page
// under DNS rebinding can read the answer.
const networkHostMessage = "Spork does not answer under this address. Use an IP address of the machine that runs Spork, " +
	"with the port of the gateway, not a host name. The Settings page lists the addresses under Base URL for clients. " +
	"An address that forwards to that machine must be in network.addresses."

func hostMessage(h *held) string {
	if h != nil && h.network {
		return networkHostMessage
	}
	host := h.firstHost()
	if host == "" {
		return "Spork does not answer under this address. Use 127.0.0.1 or localhost."
	}
	if name := hostWithName(h); name != "" {
		return "Spork does not answer under this address. Use http://" + host + " or http://" + name + "."
	}
	return "Spork does not answer under this address. Use http://" + host + "."
}

// hostWithName returns localhost with the port when the gateway admits it,
// and an empty text otherwise.
func hostWithName(h *held) string {
	for _, host := range h.hosts {
		if strings.HasPrefix(host, "localhost:") {
			return host
		}
	}
	return ""
}
