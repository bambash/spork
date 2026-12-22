// Package daemon is the Spork daemon process: it takes the home folder for
// itself, builds the services in a fixed order, serves the control API on
// 127.0.0.1 or, with a workbench password, on every IPv4 address, writes the
// run file that the command line reads, and shuts down cleanly.
//
// One daemon runs per home folder. It holds an exclusive lock on
// run/daemon.lock for its whole life, and the system frees the lock when the
// process ends, also when it is ended by force. A run file without the lock
// therefore belongs to a daemon that did not stop cleanly.
//
// Engine processes outlive the daemon (design 2.1). The shutdown never stops
// them. A stop first lets the gateway requests in flight end, up to the wait
// of the stop request, and cuts the rest with an error event.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/tlscert"
	"github.com/bambash/spork/internal/version"
)

const (
	// controlDialHost is the address at which the command line and the
	// tray reach the control listener, and the address of the run file. The
	// listener holds it on loopback and on every address. Never localhost
	// and never [::1] (design 2.4).
	controlDialHost = "127.0.0.1"
	// controlEveryAddress is the host of the control listener on every IPv4
	// address of the machine.
	controlEveryAddress = "0.0.0.0"
	// shutdownGrace is the time of the whole shutdown: the requests finish
	// in it, and then the services shut down in what is left. It begins
	// after the wait for the gateway requests in flight (drain), which a
	// stop request sets. The run file goes after both, so "spork stop" sees
	// it go within its own wait.
	shutdownGrace = 10 * time.Second
	// staleTempAge is the age after which a temporary file of an atomic
	// write is a leftover of a crash. No write takes that long.
	staleTempAge = 10 * time.Minute
	// readHeaderTimeout bounds the time a client takes to send the headers
	// of a request.
	readHeaderTimeout = 10 * time.Second
	// idleTimeout closes a keep-alive connection that carries no request.
	idleTimeout = 2 * time.Minute
)

// Options is what Run needs.
type Options struct {
	// Layout gives the paths under the home folder.
	Layout config.Layout
	// Config holds the settings, as config.Load returned them.
	Config config.Config
	// Demo runs the daemon with the fake engine and pretend models. A demo
	// daemon restores no saved fleet state, so it never takes over or stops
	// a process that it did not start, and its shutdown stops every engine
	// that it started: the home folder of a demo belongs to one run.
	Demo bool
	// ControlPort, when not nil, takes the place of control.port. Zero
	// lets the system choose a free port, for tests.
	ControlPort *int
	// GatewayPort, when not nil, takes the place of gateway.port. Zero lets
	// the system choose a free port, for tests.
	GatewayPort *int
	// Version is the identity of this build.
	Version version.Info
	// Console takes a readable copy of the log in a foreground run. Nil
	// means no copy.
	Console io.Writer
	// Logger, when not nil, takes the place of the daemon log and of the
	// console. Tests use it.
	Logger *slog.Logger
	// Vitals, when not nil, takes the place of the readers of the vitals
	// sampler. Tests use it, so that no test reads the machine or runs the
	// NVIDIA tool.
	Vitals *telemetry.Readers
	// Machine, when not nil, takes the place of the reader of the machine
	// profile. The daemon reads the profile once at its start, so tests set
	// it, so that no test reads the machine or runs the NVIDIA tool.
	Machine func(ctx context.Context) (apitypes.MachineProfile, error)
	// StopEngines makes the shutdown of the daemon stop every engine, a
	// ready one too. Without it a ready engine outlives the daemon, and the
	// next daemon takes it over. Tests set it, so that no engine outlives a
	// test.
	StopEngines bool
	// Ready, when not nil, is called once the run file is written and the
	// control API serves. The daemon watches for its stop only after Ready
	// returns, so Ready must return soon. Its context ends when a signal or
	// a cancel stops the daemon.
	Ready func(ctx context.Context, info client.RunInfo)
}

// system is what Run takes from the machine. Tests replace it.
type system struct {
	clock clock
	// checkUpdates lets the daily check of the engine releases run. Tests
	// set it false: a test never reads a release feed.
	checkUpdates bool
	// self returns the identity of this process for the run file.
	self func() (proc.Identity, error)
	// boot returns the boot ID for the run file. It is empty on a system that
	// needs none.
	boot func() (string, error)
	// alive reports whether the process with an identity runs.
	alive func(proc.Identity) bool
	// ensure makes the folders of the layout.
	ensure func(config.Layout) error
	// listen binds the control listener. Tests replace it, so that no test
	// binds an address that other machines reach.
	listen func(ctx context.Context, clk clock, host string, port int, setting string) (net.Listener, error)
	// demoTakesOver lets a demo daemon restore the saved fleet state and
	// leave its ready engines running at its end, as a daemon outside demo
	// mode does. Only the tests of the take-over set it.
	demoTakesOver bool
}

func realSystem() system {
	procs := proc.New(nil)
	return system{
		clock:        realClock{},
		checkUpdates: true,
		self:         procs.Self,
		boot:         proc.BootID,
		alive:        procs.Alive,
		ensure:       config.Layout.Ensure,
		listen:       listenExclusive,
	}
}

// Run runs the daemon until ctx ends or the API asks it to stop, and then
// shuts it down. It returns nil after a clean shutdown.
//
// An error that the user must act on is an *Error with a stable code
// (CodeAlreadyRunning, CodePortInUse, CodeInvalidConfig, CodeStateUnreadable)
// or a config.Problem.
func Run(ctx context.Context, opts Options) error {
	return run(ctx, opts, realSystem())
}

func run(ctx context.Context, opts Options, sys system) error {
	cfg, err := effectiveConfig(opts)
	if err != nil {
		return err
	}
	layout := opts.Layout
	// Nothing under the home is read or made before Ensure has made it
	// private. Its problem goes to the user as it is.
	if err := sys.ensure(layout); err != nil {
		return err
	}

	release, err := takeInstance(ctx, sys, layout)
	if err != nil {
		return err
	}
	defer release()

	// The lock is held, so no other daemon writes in the home folder now.
	removed := removeStaleTemp(layout)

	log, closeLog, err := newLogger(opts, layout.LogsDir(), int64(cfg.Logs.MaxSizeMB)<<20, cfg.Logs.MaxFiles)
	if err != nil {
		return err
	}
	defer closeLog()
	if removed > 0 {
		log.InfoContext(ctx, "removed temporary files that an earlier run left", "count", removed)
	}

	// A stale run file is replaced when the new one is written. Until then
	// it stays: it is the only mark of the unclean stop, and the next start
	// must still see it if this one fails before it ends the sessions.
	stale, old := staleRunFile(layout)
	// The command that asked the earlier stop reads its record before it
	// starts a daemon, so this start may remove it.
	if err := client.RemoveStopRecord(layout); err != nil {
		log.WarnContext(ctx, "the stop record of an earlier stop could not be removed", "error", err)
	}

	bind := controlBindFor(cfg.Control, password.IsSet(layout.WorkbenchPasswordFile()))
	if bind.fallback {
		log.WarnContext(ctx, "control.host names every address, but no workbench password is set, so the workbench listens on 127.0.0.1 only. "+
			"Set a password with 'spork password set', then start Spork again", "host", cfg.Control.Host)
	}
	// The certificate of the workbench is made only for the network. Without
	// it the listener keeps every address, serves this machine over plain
	// HTTP, and refuses the other machines with https_required: it never
	// falls back to plain HTTP for the network.
	var certs *tlscert.Manager
	httpsFailed := false
	if bind.host == controlEveryAddress {
		certs, err = tlscert.Open(tlscert.Options{
			Files:   tlscert.FilesOf(layout),
			Addrs:   gateway.SystemAddrs,
			Further: cfg.Network.Addrs(),
			Now:     sys.clock.Now,
			Log:     log,
		})
		if err != nil {
			log.ErrorContext(ctx, "the certificate of the workbench could not be made or read, so the workbench refuses other devices until it can be; "+
				"this machine still reaches the workbench", "error", err)
			certs = nil
			bind.fallback, bind.reason = true, apitypes.LANFallbackCertificate
			httpsFailed = true
		}
	}
	ln, err := sys.listen(ctx, sys.clock, bind.host, cfg.Control.Port, "control.port")
	if err != nil {
		return err
	}
	defer ln.Close()
	if certs != nil {
		// One port serves both: plain HTTP for this machine, TLS for every
		// device. The API sends a plain page load of another device to HTTPS.
		ln = newSplitListener(ln, certs.TLSConfig(), defaultSplitOptions(readHeaderTimeout))
	}

	runCtx, endRun := context.WithCancel(context.WithoutCancel(ctx))
	defer endRun()
	// The home folder of a demo belongs to one run: nothing in it is there
	// to take over, and nothing that the demo starts may outlive it.
	fresh := opts.Demo && !sys.demoTakesOver
	w := &wiring{
		layout:       layout,
		cfg:          cfg,
		demo:         opts.Demo,
		stopEngines:  opts.StopEngines || fresh,
		noRestore:    fresh,
		version:      opts.Version,
		log:          log,
		clock:        sys.clock,
		checkUpdates: sys.checkUpdates,
		controlPort:  portOf(ln.Addr().String()),
		controlBind:  bind,
		certs:        certs,
		httpsFailed:  httpsFailed,
		endSessions:  stale,
		daemon:       newStopper(),
		procs:        proc.New(log),
		vitals:       opts.Vitals,
		readMachine:  opts.Machine,
	}
	if err := buildServices(runCtx, w); err != nil {
		endRun()
		_ = w.shutdownWithin(shutdownGrace)
		return startError(err)
	}

	srv := &http.Server{
		Handler: w.api.Handler(),
		// The event stream writes for as long as it is open, so there is no
		// write timeout. A read timeout would end the context of a request
		// that runs long, so only the headers have a limit.
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// Every request knows its connection, so a request over TLS can tell
		// that it came over TLS (httpguard.OverTLS).
		ConnContext: httpguard.ConnContext,
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	info := client.RunInfo{
		StartedAt: sys.clock.Now().UTC(),
		// The command line reaches the daemon at 127.0.0.1 in both modes.
		ControlAddr: net.JoinHostPort(controlDialHost, strconv.Itoa(portOf(ln.Addr().String()))),
		GatewayAddr: w.gatewayAddr,
		Version:     opts.Version.Version,
	}
	if id, err := sys.self(); err == nil {
		info.PID, info.Created = id.PID, id.Created
	} else {
		info.PID = os.Getpid()
		log.WarnContext(ctx, "the creation stamp of the daemon process is not known", "error", err)
	}
	if boot, err := sys.boot(); err == nil {
		info.Boot = boot
	} else {
		log.WarnContext(ctx, "the boot ID of the system is not known; the run file has none", "error", err)
	}
	w.pid = info.PID
	runErr := client.WriteRunInfo(layout, info)
	wroteRunFile := runErr == nil
	if runErr == nil {
		if stale {
			log.WarnContext(ctx, "replaced the run file of a daemon that did not stop cleanly; every workbench session has ended",
				"old_pid", old.PID, "old_control_addr", old.ControlAddr)
		}
		if certs != nil {
			certInfo := certs.Info()
			addrs := make([]string, len(certInfo.Addresses))
			for i, a := range certInfo.Addresses {
				addrs[i] = a.String()
			}
			log.InfoContext(ctx, "the workbench serves other devices over HTTPS",
				"authority_fingerprint", certInfo.AuthorityFingerprint, "addresses", addrs)
		}
		log.InfoContext(ctx, "the daemon is running",
			"control", "http://"+info.ControlAddr, "listens", bind.host, "pid", info.PID, "version", info.Version, "demo", opts.Demo)
		if opts.Ready != nil {
			opts.Ready(ctx, info)
		}
		select {
		case <-ctx.Done():
			log.InfoContext(ctx, "the daemon is stopping", "reason", "signal or cancel")
		case <-w.daemon.requested:
			log.InfoContext(ctx, "the daemon is stopping", "reason", "stop request")
		case err := <-served:
			runErr = fmt.Errorf("serve the control API: %w", err)
			served <- err
		}
	}

	// The replies in flight get their time before anything shuts down.
	w.drain(ctx)
	w.unloadEngines(ctx)
	endRun()
	shutdownErr := w.shutdown(srv, served)
	if wroteRunFile {
		if err := removeRunFile(context.Background(), sys.clock, layout); err != nil {
			log.Warn("the run file could not be removed", "error", err)
		}
	}
	if runErr == nil {
		runErr = shutdownErr
	}
	if runErr != nil {
		log.Error("the daemon stopped with an error", "error", runErr)
		return runErr
	}
	log.Info("the daemon stopped")
	return nil
}

// shutdown stops the control listener and then the services, within one
// limit of shutdownGrace for both. The event streams end first, because the
// listener waits for every request. Requests that have not finished when the
// limit is spent lose their connections, and the services then get a context
// that has ended.
func (w *wiring) shutdown(srv *http.Server, served chan error) error {
	w.api.Close()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	var errs []error
	if err := srv.Shutdown(ctx); err != nil {
		w.log.Warn("requests did not finish in time; their connections are closed", "error", err)
		_ = srv.Close()
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		errs = append(errs, fmt.Errorf("serve the control API: %w", err))
	}
	if err := w.shutdownServices(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// shutdownWithin shuts the services down with one limit for all of them.
func (w *wiring) shutdownWithin(limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return w.shutdownServices(ctx)
}

// effectiveConfig applies the port overrides to the settings and checks
// them. A zero override lets the system choose the port, so it is exempt
// from the range rule; the value of the config file is checked in its
// place.
func effectiveConfig(opts Options) (config.Config, error) {
	cfg, check := opts.Config, opts.Config
	if p := opts.ControlPort; p != nil {
		cfg.Control.Port = *p
		if *p != 0 {
			check.Control.Port = *p
		}
	}
	if p := opts.GatewayPort; p != nil {
		cfg.Gateway.Port = *p
		if *p != 0 {
			check.Gateway.Port = *p
		}
	}
	problems := check.Validate()
	if len(problems) == 0 {
		return cfg, nil
	}
	messages := make([]string, len(problems))
	for i, p := range problems {
		messages[i] = p.Message + " [" + p.Code + "]"
	}
	return config.Config{}, &Error{
		Code:    CodeInvalidConfig,
		Message: "Spork cannot start with these settings: " + strings.Join(messages, " "),
		Detail:  map[string]any{"problems": messages},
	}
}

// controlBind is where the control listener binds.
type controlBind struct {
	// host is controlDialHost, or controlEveryAddress.
	host string
	// fallback says that the settings name every address, but the workbench
	// does not serve the network as they say: no workbench password was set,
	// or the certificate could not be read. It is true exactly when reason is set.
	fallback bool
	// reason says why: apitypes.LANFallbackNoPassword (the listener holds
	// 127.0.0.1), or apitypes.LANFallbackCertificate (the listener keeps every
	// address and refuses other machines). It is empty without a fallback.
	reason string
}

// controlBindFor returns where the control listener binds. Every address
// needs control.host 0.0.0.0, control.lan, and a workbench password: no
// machine of the network may reach a workbench that nobody can sign in to
// from there. Validate has refused every other host than a loopback address
// and 0.0.0.0. A loopback host binds 127.0.0.1.
func controlBindFor(c config.Control, hasPassword bool) controlBind {
	addr, err := netip.ParseAddr(c.Host)
	if err != nil || !addr.IsUnspecified() || !c.LAN {
		return controlBind{host: controlDialHost}
	}
	if !hasPassword {
		return controlBind{host: controlDialHost, fallback: true, reason: apitypes.LANFallbackNoPassword}
	}
	return controlBind{host: controlEveryAddress}
}

// removeStaleTemp removes the temporary files that a crash left in the
// folders where Spork writes files atomically. It returns the count. The
// caller holds the lock of the daemon and has not started the fleet.
func removeStaleTemp(layout config.Layout) int {
	total := 0
	for _, dir := range []string{layout.Home, layout.RunDir(), layout.StateDir(), layout.RecipesDir()} {
		n, _ := store.RemoveStaleTemp(dir, staleTempAge)
		total += n
	}
	// Only the fleet writes in an instance folder, and it does not run yet.
	// So a temporary file there is a leftover at any age, and it can hold the
	// key of an engine that still runs. The command line can write in the
	// folders above at this moment, so their files need the age.
	entries, err := os.ReadDir(layout.InstancesDir())
	if err != nil {
		return total
	}
	for _, entry := range entries {
		// IsDir is false for a link, so the walk stays in the folder.
		if !entry.IsDir() {
			continue
		}
		n, _ := store.RemoveStaleTemp(filepath.Join(layout.InstancesDir(), entry.Name()), 0)
		total += n
	}
	return total
}
