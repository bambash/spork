package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/api/client"
	"spork/internal/config"
	"spork/internal/gateway"
)

// rebindGrace is how long the old gateway server waits for its requests
// after a new bind, before it closes their connections.
const rebindGrace = 10 * time.Second

// servedGateway is one gateway and the listeners that it serves.
type servedGateway struct {
	gw *gateway.Gateway
	// served receives the result of Serve. It is nil for a gateway that
	// serves on nothing.
	served chan error
	// host is gateway.host of the bind, as the config file holds it.
	host string
	// port is the port of the first listener.
	port int
	// addr is the address of the first listener as host:port. It is empty
	// when the gateway serves on nothing.
	addr string

	stopOnce sync.Once
	stopErr  error
}

// stop shuts the server down. The listeners close at once, and the requests
// that run get until ctx ends. Every call returns the result of the first.
func (s *servedGateway) stop(ctx context.Context) error {
	s.stopOnce.Do(func() {
		if s.served == nil {
			return
		}
		s.stopErr = s.gw.Shutdown(ctx)
		if err := <-s.served; s.stopErr == nil {
			s.stopErr = err
		}
	})
	return s.stopErr
}

// gatewayHost holds the gateway that serves now, and binds it again when
// the workbench changes its address or its port. A loaded model is not
// touched: the gateway reads the fleet and holds no instance.
type gatewayHost struct {
	layout config.Layout
	// controlPort is the port that the control listener holds. Zero skips
	// the check of the gateway port against it.
	controlPort int
	targets     gateway.Targets
	log         *slog.Logger
	// addrs returns the addresses of the machine, for the client URLs of a
	// bind on every address. The gateway reads the same function for its
	// Host check.
	addrs func() ([]netip.Addr, error)
	// listen binds the listeners of one gateway. Tests replace it.
	listen func(host string, port int, lan bool) ([]net.Listener, error)
	// pid is the ID of this process. The run file of this daemon names it.
	pid int

	// mu lets one change run at a time, and keeps a change and the shutdown
	// apart.
	mu     sync.Mutex
	closed bool
	// cur is the gateway that serves now. buildGateway sets it before the
	// API serves, and it is never nil after. The chat route reads it
	// without mu.
	cur atomic.Pointer[servedGateway]
}

var _ api.GatewaySettings = (*gatewayHost)(nil)

func newGatewayHost(w *wiring, targets gateway.Targets) *gatewayHost {
	return &gatewayHost{
		layout:      w.layout,
		controlPort: w.controlPort,
		targets:     targets,
		log:         w.log,
		addrs:       gateway.SystemAddrs,
		listen: func(host string, port int, lan bool) ([]net.Listener, error) {
			return gateway.ListenWith(gateway.ListenOptions{Clock: w.clock, Logger: w.log, LAN: lan}, host, port)
		},
		pid: os.Getpid(),
	}
}

// bind binds the listeners of a new gateway and serves them. It does not
// make the new gateway the current one.
func (h *gatewayHost) bind(host string, port int, lan bool) (*servedGateway, error) {
	listeners, err := h.listen(host, port, lan)
	if err != nil {
		return nil, err
	}
	gw, err := gateway.New(gateway.Options{Targets: h.targets, Logger: h.log, Addrs: h.addrs})
	if err != nil {
		for _, l := range listeners {
			_ = l.Close()
		}
		return nil, fmt.Errorf("build the gateway: %w", err)
	}
	addr := listeners[0].Addr().String()
	s := &servedGateway{gw: gw, served: make(chan error, 1), host: host, port: portOf(addr), addr: addr}
	go func() { s.served <- gw.Serve(listeners) }()
	return s, nil
}

// retire stops an old gateway within rebindGrace. A request that runs
// longer loses its connection.
func (h *gatewayHost) retire(old *servedGateway) {
	if old == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), rebindGrace)
	defer cancel()
	if err := old.stop(ctx); err != nil {
		h.log.Warn("the old gateway listener did not close cleanly", "address", old.addr, "error", err)
	}
}

// Internal returns the internal handler of the gateway that serves now. A
// chat that runs during a new bind ends on the gateway where it started.
func (h *gatewayHost) Internal() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.cur.Load().gw.Internal().ServeHTTP(w, r)
	})
}

// GatewayPort returns the port that the gateway listens on now, or 0.
func (h *gatewayHost) GatewayPort() int {
	if s := h.cur.Load(); s != nil && s.addr != "" {
		return s.port
	}
	return 0
}

// GatewaySettings returns the gateway settings of the config file and
// where the gateway listens now.
func (h *gatewayHost) GatewaySettings(context.Context) (apitypes.GatewaySettings, error) {
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		return apitypes.GatewaySettings{}, fmt.Errorf("read the config file: %w", err)
	}
	return h.settingsOf(cfg.Gateway), nil
}

// ApplyGateway checks the new host and port, binds them, and saves them.
// The order matters: the config file is written only after a bind that
// worked, so a daemon never saves an address that it could not bind.
func (h *gatewayHost) ApplyGateway(ctx context.Context, req apitypes.GatewaySettingsRequest) (apitypes.GatewaySettings, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return apitypes.GatewaySettings{}, errors.New("change the gateway: the daemon is shutting down")
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		return apitypes.GatewaySettings{}, fmt.Errorf("read the config file: %w", err)
	}
	host := strings.TrimSpace(req.Host)
	want := cfg
	// The other gateway settings keep their saved values.
	want.Gateway.Host, want.Gateway.Port, want.Gateway.LAN = host, req.Port, lanFor(host)
	if err := gatewayProblems(want, h.controlPort); err != nil {
		return apitypes.GatewaySettings{}, err
	}
	cur := h.cur.Load()
	if cur.addr != "" && cur.host == want.Gateway.Host && cur.port == want.Gateway.Port {
		return h.settingsOf(cfg.Gateway), nil
	}
	changed, err := h.rebind(cur, want.Gateway)
	if changed {
		h.log.InfoContext(ctx, "the gateway listens", "address", h.cur.Load().addr)
		h.updateRunFile(ctx)
	}
	if err != nil {
		return apitypes.GatewaySettings{}, err
	}
	if err := config.Save(h.layout.ConfigFile(), want); err != nil {
		return apitypes.GatewaySettings{}, fmt.Errorf("save the gateway settings: %w", err)
	}
	return h.settingsOf(want.Gateway), nil
}

// rebind moves the gateway to the address in want. It binds the new address
// first and keeps the old one when that fails. A new address can overlap
// the old one on the same port, as 0.0.0.0 overlaps 127.0.0.1. Its bind
// then fails on the gateway's own listener, so rebind closes the old
// listener first, and binds the old address again when the new bind still
// fails. The result says whether the gateway that serves has changed. It
// can be true together with an error.
func (h *gatewayHost) rebind(cur *servedGateway, want config.Gateway) (bool, error) {
	next, err := h.bind(want.Host, want.Port, want.LAN)
	if err == nil {
		h.cur.Store(next)
		h.retire(cur)
		return true, nil
	}
	if !hasCode(err, gateway.CodePortInUse) || cur.port != want.Port {
		return false, err
	}
	h.retire(cur)
	if next, err = h.bind(want.Host, want.Port, want.LAN); err == nil {
		h.cur.Store(next)
		return true, nil
	}
	back, backErr := h.bind(cur.host, cur.port, lanFor(cur.host))
	if backErr != nil {
		h.log.Error("the gateway could not bind its old address again, so it listens on nothing until the next change",
			"address", cur.addr, "error", backErr)
		// The internal handler of the old gateway still serves the chat
		// route: it does not need a listener.
		h.cur.Store(&servedGateway{gw: cur.gw, host: cur.host, port: cur.port})
		return true, err
	}
	h.cur.Store(back)
	return true, err
}

// shutdown stops the gateway that serves, and refuses every later change.
func (h *gatewayHost) shutdown(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if s := h.cur.Load(); s != nil {
		return s.stop(ctx)
	}
	return nil
}

// settingsOf is the answer of the settings routes for the saved values.
func (h *gatewayHost) settingsOf(saved config.Gateway) apitypes.GatewaySettings {
	out := apitypes.GatewaySettings{Host: saved.Host, Port: saved.Port, LAN: saved.LAN, ClientURLs: []string{}}
	if s := h.cur.Load(); s != nil && s.addr != "" {
		out.BoundAddr = s.addr
		out.ClientURLs = h.clientURLs(s)
	}
	return out
}

// clientURLs returns the base URLs that clients use for a gateway. On every
// address that is 127.0.0.1 and each address of the machine, because a
// client needs an address that it can reach.
func (h *gatewayHost) clientURLs(s *servedGateway) []string {
	port := strconv.Itoa(s.port)
	url := func(ip string) string { return "http://" + net.JoinHostPort(ip, port) + "/v1" }
	if addr, err := netip.ParseAddr(s.host); err != nil || !addr.Unmap().IsUnspecified() {
		// The first listener holds the address that the host names. On
		// loopback it is 127.0.0.1.
		ip, _, _ := net.SplitHostPort(s.addr)
		return []string{url(ip)}
	}
	out := []string{url("127.0.0.1")}
	machine, err := h.addrs()
	if err != nil {
		h.log.Warn("the addresses of this machine could not be read", "error", err)
	}
	for _, a := range machine {
		out = append(out, url(a.String()))
	}
	return out
}

// updateRunFile writes the address of the gateway into the run file, so
// that "spork status" shows it. The daemon writes the run file once its
// services are built. A change in the moment before that write finds no run
// file of this process and leaves the file alone.
func (h *gatewayHost) updateRunFile(ctx context.Context) {
	info, err := client.ReadRunInfo(h.layout)
	if err != nil || info.PID != h.pid {
		return
	}
	info.GatewayAddr = h.cur.Load().addr
	if err := client.WriteRunInfo(h.layout, info); err != nil {
		h.log.WarnContext(ctx, "the run file could not take the new gateway address", "error", err)
	}
}

// gatewayProblems checks a config with a new gateway address. It runs
// Validate on the config as the file will hold it, and again with the port
// that the control listener holds now, which a command-line flag or a test
// can set apart from the file. Only the problems of the gateway settings
// count: a problem of another setting was in the file before. It returns
// nil, or the problems joined.
func gatewayProblems(cfg config.Config, controlPort int) error {
	live := cfg
	if controlPort != 0 {
		live.Control.Port = controlPort
	}
	var errs []error
	seen := map[config.Problem]bool{}
	for _, p := range append(cfg.Validate(), live.Validate()...) {
		if strings.HasPrefix(p.Key, "gateway.") && !seen[p] {
			seen[p] = true
			errs = append(errs, p)
		}
	}
	return errors.Join(errs...)
}

// lanFor returns the value of gateway.lan for a host: true for an IP
// address that is not loopback. A text that is no IP address gets false,
// and Validate refuses it.
func lanFor(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && !addr.Unmap().IsLoopback()
}

// hasCode reports whether err is a *gateway.Error with the code.
func hasCode(err error, code gateway.Code) bool {
	var ge *gateway.Error
	return errors.As(err, &ge) && ge.Code == code
}
