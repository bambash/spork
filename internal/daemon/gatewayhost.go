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
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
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
	// lan says that host is an address that other machines can reach.
	lan bool
	// fallback says that the config names an address that other machines
	// can reach, but no API key existed at the start, so this gateway holds
	// 127.0.0.1 instead.
	fallback bool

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
	// keys holds the API keys. Every gateway of this host checks them, and
	// the LAN rule counts them.
	keys *gateway.Keys
	log  *slog.Logger
	// observer takes the record of each finished gateway request. Nil
	// records nothing.
	observer gateway.Observer
	// engineNames maps the ID of each engine of the daemon to the name that
	// people read. The settings offer the engines of this map that
	// gateway.on_demand_engines takes.
	engineNames map[string]string
	// setOnDemand gives a saved list of gateway.on_demand_engines to the
	// running gateway. Nil gives it to nothing, as in tests.
	setOnDemand func(ids []string)
	// addrs returns the addresses of the machine, for the client URLs of a
	// bind on every address. The gateway reads the same function for its
	// Host check.
	addrs func() ([]netip.Addr, error)
	// further are the further addresses of network.addresses, read at the
	// start. The gateway admits them as hosts on the network, and the client
	// URLs of a listener on the network name them last.
	further []netip.Addr
	// listen binds the listeners of one gateway. Tests replace it.
	listen func(host string, port int, lan bool) ([]net.Listener, error)
	// pid is the ID of this process. The run file of this daemon names it.
	pid int
	// beforeWrite is a test hook: nil in production. It runs after the read
	// of ApplyGateway and before its write takes the lock.
	beforeWrite func()

	// mu guards the gateway listener, closed and the revoke of a key. It
	// keeps a change of the address and the shutdown apart. It does not
	// guard the config file, which the lock of the file guards.
	mu     sync.Mutex
	closed bool
	// cur is the gateway that serves now. buildGateway sets it before the
	// API serves, and it is never nil after. The chat route reads it
	// without mu.
	cur atomic.Pointer[servedGateway]
}

var _ api.GatewaySettings = (*gatewayHost)(nil)
var _ api.GatewayKeys = (*gatewayHost)(nil)

func newGatewayHost(w *wiring, targets gateway.Targets, keys *gateway.Keys) *gatewayHost {
	return &gatewayHost{
		layout:      w.layout,
		controlPort: w.controlPort,
		targets:     targets,
		keys:        keys,
		log:         w.log,
		addrs:       gateway.SystemAddrs,
		further:     w.cfg.Network.Addrs(),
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
	gw, err := gateway.New(gateway.Options{
		Targets: h.targets, Logger: h.log, Addrs: h.addrs,
		Further: h.further,
		Keys:    h.keys, RequireKey: lanFor(host), Observer: h.observer,
	})
	if err != nil {
		for _, l := range listeners {
			_ = l.Close()
		}
		return nil, fmt.Errorf("build the gateway: %w", err)
	}
	addr := listeners[0].Addr().String()
	s := &servedGateway{gw: gw, served: make(chan error, 1), host: host, port: portOf(addr), addr: addr, lan: lanFor(host)}
	go func() { s.served <- gw.Serve(listeners) }()
	return s, nil
}

// bindAtStart binds the gateway of the daemon's start. A host that other
// machines can reach needs an API key. Without one, the gateway binds
// 127.0.0.1 with the same port, the log says why, and the settings report
// lan_fallback, so the start does not fail. A key file that cannot be read
// counts as no key.
func (h *gatewayHost) bindAtStart(ctx context.Context, saved config.Gateway) (*servedGateway, error) {
	host, lan, fallback := saved.Host, saved.LAN, false
	if lanFor(host) {
		if err := h.needKey(); err != nil {
			h.log.WarnContext(ctx, "gateway.host is an address that other machines can reach, but no API key exists, "+
				"so the gateway listens on 127.0.0.1. Create a key, then save the address again",
				"host", host, "reason", err)
			host, lan, fallback = "127.0.0.1", false, true
		}
	}
	s, err := h.bind(host, saved.Port, lan)
	if err != nil {
		return nil, err
	}
	s.fallback = fallback
	return s, nil
}

// needKey returns an error with the code key_required when no API key
// exists.
func (h *gatewayHost) needKey() error {
	n, err := h.keys.Count()
	if err != nil {
		return fmt.Errorf("read the API keys: %w", err)
	}
	if n == 0 {
		return &gateway.Error{
			Code: gateway.CodeKeyRequired,
			Message: "An address that other machines can reach needs an API key, and no key exists. " +
				"Create a key first, then save the address again.",
		}
	}
	return nil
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

// ApplyGateway checks the new host, port and list of engines whose models
// load on demand, binds a new address, and saves them. The order matters:
// the config file is written only after a bind that worked, so a daemon
// never saves an address that it could not bind. An address that other
// machines can reach is refused with the code key_required while no API key
// exists, before any bind. A new list of engines needs no bind: the running
// gateway follows it once it is saved. A request without a list keeps the
// saved one. The first checks run on a read taken before the lock, because
// the bind must come before the write. The write checks again on the file
// under the lock.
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
	if req.OnDemandEngines != nil {
		want.Gateway.OnDemandEngines = append([]string{}, *req.OnDemandEngines...)
	}
	if err := gatewayProblems(want, h.controlPort); err != nil {
		return apitypes.GatewaySettings{}, err
	}
	if want.Gateway.LAN {
		if err := h.needKey(); err != nil {
			return apitypes.GatewaySettings{}, err
		}
	}
	cur := h.cur.Load()
	// prev is the address that the file holds now, for an undo of the bind.
	prev := config.Gateway{Host: cur.host, Port: cur.port, LAN: lanFor(cur.host)}
	moved := false
	if cur.addr != "" && cur.host == want.Gateway.Host && cur.port == want.Gateway.Port {
		// The address stays, so nothing binds. Only the list of engines can
		// have changed.
		if slices.Equal(cfg.Gateway.OnDemandEngines, want.Gateway.OnDemandEngines) {
			return h.settingsOf(cfg.Gateway), nil
		}
	} else {
		changed, err := h.rebind(cur, want.Gateway)
		if changed {
			moved = true
			h.log.InfoContext(ctx, "the gateway listens", "address", h.cur.Load().addr)
			h.updateRunFile(ctx)
		}
		if err != nil {
			return apitypes.GatewaySettings{}, err
		}
	}
	writeCtx := ctx
	if moved {
		// The listener has moved, so the file must follow it. A request that
		// ends now must not leave the two apart. The lock wait is bounded.
		writeCtx = context.WithoutCancel(ctx)
	}
	if h.beforeWrite != nil {
		h.beforeWrite()
	}
	saved, err := config.Update(writeCtx, h.layout.ConfigFile(), func(c *config.Config) error {
		c.Gateway.Host, c.Gateway.Port, c.Gateway.LAN = want.Gateway.Host, want.Gateway.Port, want.Gateway.LAN
		if req.OnDemandEngines != nil {
			c.Gateway.OnDemandEngines = append([]string{}, *req.OnDemandEngines...)
		}
		// The checks run again on the file as it is under the lock. A refusal
		// here comes after the bind, so it takes the undo below.
		return gatewayProblems(*c, h.controlPort)
	})
	if err != nil {
		if moved {
			return apitypes.GatewaySettings{}, h.undoRebind(ctx, prev, cur.addr != "", err)
		}
		return apitypes.GatewaySettings{}, fmt.Errorf("save the gateway settings: %w", err)
	}
	if h.setOnDemand != nil {
		h.setOnDemand(saved.Gateway.OnDemandEngines)
	}
	return h.settingsOf(saved.Gateway), nil
}

// undoRebind moves the gateway back to prev, the address that the file still
// holds, after a write failed once the listener had moved. hadListener says
// whether the gateway listened before the change. It returns cause, wrapped.
// When the gateway cannot bind prev, the log says that the listener and the
// file disagree.
func (h *gatewayHost) undoRebind(ctx context.Context, prev config.Gateway, hadListener bool, cause error) error {
	var backErr error
	if hadListener {
		_, backErr = h.rebind(h.cur.Load(), prev)
	} else {
		backErr = errors.New("the gateway listened on nothing before the change")
	}
	h.updateRunFile(ctx)
	if backErr != nil {
		h.log.ErrorContext(ctx, "the gateway listens on an address that the config file does not hold",
			"address", h.cur.Load().addr, "file_host", prev.Host, "file_port", prev.Port, "error", backErr)
	}
	return fmt.Errorf("save the gateway settings: %w", cause)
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
	out := apitypes.GatewaySettings{
		Host: saved.Host, Port: saved.Port, LAN: saved.LAN, ClientURLs: []string{},
		OnDemandEngines: append([]string{}, saved.OnDemandEngines...),
		OnDemandChoices: h.onDemandChoices(),
	}
	if s := h.cur.Load(); s != nil && s.addr != "" {
		out.BoundAddr = s.addr
		out.ClientURLs = h.clientURLs(s)
		out.LANFallback = s.fallback
	}
	return out
}

// clientURLs returns the base URLs that clients use for a gateway. On every
// address that is 127.0.0.1 and each address of the machine, because a
// client needs an address that it can reach. On the network, the further
// addresses come last, so the first URL is the same as without them.
func (h *gatewayHost) clientURLs(s *servedGateway) []string {
	port := strconv.Itoa(s.port)
	url := func(ip string) string { return "http://" + net.JoinHostPort(ip, port) + "/v1" }
	var out []string
	if addr, err := netip.ParseAddr(s.host); err != nil || !addr.Unmap().IsUnspecified() {
		// The first listener holds the address that the host names. On
		// loopback it is 127.0.0.1.
		ip, _, _ := net.SplitHostPort(s.addr)
		out = []string{url(ip)}
	} else {
		out = []string{url("127.0.0.1")}
		machine, err := h.addrs()
		if err != nil {
			h.log.Warn("the addresses of this machine could not be read", "error", err)
		}
		for _, a := range machine {
			out = append(out, url(a.String()))
		}
	}
	if s.lan {
		for _, a := range h.further {
			if u := url(a.String()); !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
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

// ListKeys returns the API keys, oldest first, without their values.
func (h *gatewayHost) ListKeys(context.Context) ([]apitypes.GatewayKey, error) {
	list, err := h.keys.List()
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.GatewayKey, 0, len(list))
	for _, k := range list {
		out = append(out, wireKey(k))
	}
	return out, nil
}

// CreateKey makes an API key. The log names the key by its ID and name.
func (h *gatewayHost) CreateKey(ctx context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error) {
	info, value, err := h.keys.Create(req.Name, gateway.Scope(req.Scope))
	if err != nil {
		return apitypes.GatewayKeyCreated{}, err
	}
	h.log.InfoContext(ctx, "an API key was created", "key", info.ID, "name", info.Name, "scope", string(info.Scope))
	return apitypes.GatewayKeyCreated{Key: wireKey(info), Value: value}, nil
}

// RevokeKey removes an API key. It keeps the last key while gateway.host in
// the config file, or the host that the gateway holds now, is an address
// that other machines can reach. It holds mu, so a change of the address
// and a revoke do not cross.
func (h *gatewayHost) RevokeKey(ctx context.Context, id string) (apitypes.GatewayKey, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		return apitypes.GatewayKey{}, fmt.Errorf("read the config file: %w", err)
	}
	keepLast := lanFor(cfg.Gateway.Host)
	if s := h.cur.Load(); s != nil && s.lan {
		keepLast = true
	}
	info, err := h.keys.Revoke(id, keepLast)
	if err != nil {
		return apitypes.GatewayKey{}, err
	}
	h.log.InfoContext(ctx, "an API key was revoked", "key", info.ID, "name", info.Name)
	return wireKey(info), nil
}

// wireKey is the wire form of a key. It has no value.
func wireKey(k gateway.KeyInfo) apitypes.GatewayKey {
	out := apitypes.GatewayKey{ID: k.ID, Name: k.Name, Scope: string(k.Scope), CreatedAt: k.Created.UTC()}
	if !k.LastUsed.IsZero() {
		used := k.LastUsed.UTC()
		out.LastUsedAt = &used
	}
	return out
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
// and Validate refuses it. It is gateway.IsLANHost; the command line uses
// that one.
func lanFor(host string) bool {
	return gateway.IsLANHost(host)
}

// hasCode reports whether err is a *gateway.Error with the code.
func hasCode(err error, code gateway.Code) bool {
	var ge *gateway.Error
	return errors.As(err, &ge) && ge.Code == code
}
