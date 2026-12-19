package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"

	"spork/internal/api"
	"spork/internal/config"
	"spork/internal/events"
	"spork/internal/proc"
	"spork/internal/version"
	"spork/internal/webui"
)

// wiring is what the blocks of buildServices read and write.
type wiring struct {
	// The blocks read these. They are set before buildServices runs.
	layout config.Layout
	// cfg holds the settings with the port overrides of the command line.
	// A port of 0 means that the system chooses it, as in tests.
	cfg     config.Config
	demo    bool
	version version.Info
	log     *slog.Logger
	clock   clock
	// controlPort is the port that the control listener is bound to.
	controlPort int
	// endSessions says that the daemon before this one did not stop
	// cleanly, so the control API ends every workbench session.
	endSessions bool
	// daemon takes the stop request of the API.
	daemon *stopper
	// procs starts, finds and stops processes, such as engines. Its log is
	// the daemon log.
	procs *proc.Manager

	// The blocks set these.
	hub      *events.Hub
	services api.Services
	// gatewayAddr is the bound address of the gateway as host:port. The run
	// file and the meta route report it. It is empty while the daemon has
	// no gateway.
	gatewayAddr string
	api         *api.Server
	stops       []namedStop
}

// namedStop is the shutdown of one service.
type namedStop struct {
	name string
	stop func(ctx context.Context) error
}

// onShutdown registers the shutdown of a service. The shutdowns run in the
// reverse order of their registration, after the control listener has
// stopped. Register right after the service is built, so a later block that
// fails undoes it too.
func (w *wiring) onShutdown(name string, stop func(ctx context.Context) error) {
	w.stops = append(w.stops, namedStop{name: name, stop: stop})
}

// buildServices builds the services of the daemon in one fixed list.
//
// Add one block per service and keep the order: a block may use what the
// blocks above it built. Every block has the same shape:
//
//  1. Build the service from w.layout, w.cfg, w.demo, w.log, w.clock,
//     w.procs, w.hub and the ctx, which ends when the shutdown begins.
//  2. Register its shutdown with w.onShutdown.
//  3. Set its field of w.services for the API. A service with a listener
//     also sets what the run file and the meta route report, such as
//     w.gatewayAddr.
//
// When a block fails, return the error. Run then shuts down the services
// that the blocks above it registered.
//
// The control API is the last block, because it reads w.services and
// w.gatewayAddr as the blocks above left them. The run file is written
// after this function returns.
func buildServices(ctx context.Context, w *wiring) error {
	// The event hub.
	hub := events.NewHubWithClock(w.clock.Now)
	w.hub = hub
	w.onShutdown("event hub", func(context.Context) error {
		hub.Close()
		return nil
	})

	// The daemon itself, which the stop route asks to end.
	w.services.Daemon = w.daemon

	// Add a new service above this line.

	// The control API.
	server, err := api.New(api.Options{
		Layout:      w.layout,
		ControlPort: w.controlPort,
		EndSessions: w.endSessions,
		GatewayPort: portOf(w.gatewayAddr),
		Version:     w.version,
		Demo:        w.demo,
		Logger:      w.log,
		Static:      webui.Handler(),
		Events:      w.hub,
		Now:         w.clock.Now,
		Services:    w.services,
	})
	if err != nil {
		return fmt.Errorf("build the control API: %w", err)
	}
	w.api = server
	// Close ends the event streams. The shutdown of the control listener
	// calls it first, because the listener waits for every stream.
	w.onShutdown("control API", func(context.Context) error {
		server.Close()
		return nil
	})

	names := make([]string, len(w.stops))
	for i, s := range w.stops {
		names[i] = s.name
	}
	w.log.InfoContext(ctx, "the services are built", "services", names)
	return nil
}

// shutdownServices runs the registered shutdowns in reverse order, and
// joins their errors.
//
// Engine processes are left running, here and in every shutdown that a
// service registers: engines outlive the daemon (design 2.1, decision D6). A
// daemon restart or an update must not unload a model. The next daemon finds
// its engines again by process ID and creation time.
func (w *wiring) shutdownServices(ctx context.Context) error {
	var errs []error
	for i := len(w.stops) - 1; i >= 0; i-- {
		s := w.stops[i]
		if err := s.stop(ctx); err != nil {
			w.log.WarnContext(ctx, "a service did not shut down cleanly", "service", s.name, "error", err)
			errs = append(errs, fmt.Errorf("shut down the %s: %w", s.name, err))
		}
	}
	w.stops = nil
	return errors.Join(errs...)
}

// portOf returns the port of an address in the form host:port, or 0.
func portOf(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0
	}
	return n
}

// stopper is the part of the daemon that the API asks to stop. It satisfies
// api.Daemon.
type stopper struct {
	once      sync.Once
	requested chan struct{}
}

func newStopper() *stopper {
	return &stopper{requested: make(chan struct{})}
}

// RequestStop asks the daemon to shut down, and returns at once.
func (s *stopper) RequestStop() {
	s.once.Do(func() { close(s.requested) })
}

var _ api.Daemon = (*stopper)(nil)
