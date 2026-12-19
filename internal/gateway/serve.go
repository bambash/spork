package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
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
}

// holdOf builds the set from the listeners that are bound. The hosts are
// the addresses that the gateway itself holds, each with its port, and the
// name localhost with the port. A client that is set up with localhost
// reaches one of the held addresses, and the gateway holds both loopback
// addresses, so no other program can answer for the name.
func holdOf(listeners []net.Listener) *held {
	var h held
	add := func(host string) {
		if !slices.Contains(h.hosts, host) {
			h.hosts = append(h.hosts, host)
			h.origins = append(h.origins, "http://"+host)
		}
	}
	port := ""
	for _, l := range listeners {
		tcp, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			continue
		}
		port = strconv.Itoa(tcp.Port)
		add(net.JoinHostPort(tcp.IP.String(), port))
	}
	if port != "" {
		add("localhost:" + port)
	}
	return &h
}

// Serve serves the public handler on the listeners until Shutdown or an
// error ends it. It sets the Host and Origin allow-lists from the addresses
// of the listeners first. Serve returns nil after Shutdown.
//
// The server has no read or write timeout for a request: a long prompt can
// take minutes before the first token, and a stream has no end that is known
// in advance.
func (g *Gateway) Serve(listeners []net.Listener) error {
	if len(listeners) == 0 {
		return errors.New("serve the gateway: there is no listener")
	}
	srv := &http.Server{
		Handler:           g.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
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
	g.held.Store(holdOf(listeners))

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

func hostMessage(h *held) string {
	if host := h.firstHost(); host != "" {
		return "Spork does not answer under this address. Use http://" + host + " or http://" +
			hostWithName(h) + "."
	}
	return "Spork does not answer under this address. Use 127.0.0.1 or localhost."
}

func hostWithName(h *held) string {
	for _, host := range h.hosts {
		if strings.HasPrefix(host, "localhost:") {
			return host
		}
	}
	return "localhost"
}
