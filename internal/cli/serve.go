package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/version"
)

// detachedFlag is the hidden flag that "spork start" gives the daemon it
// starts. Such a daemon has no console to write to: its standard error is the
// start log, which nothing rotates, so its log goes to the daemon log only.
const detachedFlag = "detached"

// newServeCmd builds "spork serve", the daemon in the foreground.
func newServeCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	var (
		demo                     bool
		controlPort, gatewayPort int
		detached                 bool
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Spork daemon in the foreground",
		Long: "Run the Spork daemon in this terminal, with its log on the screen.\n" +
			"Press Ctrl+C to stop it. 'spork start' runs it in the background instead.\n\n" +
			"With --demo, Spork runs with a pretend engine and pretend models in a new\n" +
			"home folder in the temporary folder of the system, on ports that the system\n" +
			"chooses. It opens the workbench in the browser, signed in, and removes the\n" +
			"folder when it stops. It also removes the folder of an earlier demo that\n" +
			"ended without this cleanup. It reads nothing in the home folder of Spork, and\n" +
			"it does not touch a Spork daemon that runs or its engines.\n\n" +
			"A port of 0 lets the system choose a free port.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := daemon.Options{Version: version.Get()}
			if cmd.Flags().Changed("control-port") {
				opts.ControlPort = &controlPort
			}
			if cmd.Flags().Changed("gateway-port") {
				opts.GatewayPort = &gatewayPort
			}
			if !detached {
				opts.Console = cmd.ErrOrStderr()
			}
			if demo {
				return deps.serveDemo(cmd, opts)
			}
			layout, cfg, err := loadConfig()
			if err != nil {
				return err
			}
			opts.Layout, opts.Config = layout, cfg
			return deps.runDaemon(cmd, opts)
		},
	}
	cmd.Flags().BoolVar(&demo, "demo", false, "run with the pretend engine and pretend models, in a temporary home folder of its own")
	cmd.Flags().IntVar(&controlPort, "control-port", 0, "the port of the workbench and the admin API (default: control.port; with --demo, a free port)")
	cmd.Flags().IntVar(&gatewayPort, "gateway-port", 0, "the port of the gateway (default: gateway.port; with --demo, a free port)")
	cmd.Flags().BoolVar(&detached, detachedFlag, false, "run without a console")
	_ = cmd.Flags().MarkHidden(detachedFlag)
	return cmd
}

// runDaemon runs the daemon in the foreground until a signal or a stop
// request ends it.
func (d *daemonDeps) runDaemon(cmd *cobra.Command, opts daemon.Options) error {
	if d.daemonOptions != nil {
		d.daemonOptions(&opts)
	}
	// Ctrl+C, a break event, and the close, sign-out and shutdown events of
	// Windows end the context, and the daemon shuts down cleanly. A second
	// one ends the process at once.
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	done := make(chan struct{})
	defer close(done)
	go watchSignals(signals, done, cancel, cmd.ErrOrStderr(), os.Exit)
	return daemonError(daemon.Run(ctx, opts))
}

// exitInterrupted is the exit code of a daemon that a second interrupt
// ended during its shutdown, as shells report an end by Ctrl+C.
const exitInterrupted = 130

// watchSignals reads the stop signals of a foreground daemon until done is
// closed. The first one asks the daemon to shut down. A second one ends the
// process at once, for a shutdown that hangs: the engines keep running, and
// the next daemon replaces the run file.
func watchSignals(signals <-chan os.Signal, done <-chan struct{}, shutDown func(), console io.Writer, exit func(code int)) {
	select {
	case <-signals:
	case <-done:
		return
	}
	shutDown()
	fmt.Fprintln(console, "Spork is stopping. Press Ctrl+C again to end it at once.")
	select {
	case <-signals:
		fmt.Fprintln(console, "Spork ends at once.")
		exit(exitInterrupted)
	case <-done:
	}
}

// daemonError puts the stable code of an error of the daemon after its
// message, as withCode does for a config problem.
func daemonError(err error) error {
	var de *daemon.Error
	if errors.As(err, &de) {
		return fmt.Errorf("%w [%s]", err, de.Code)
	}
	return withCode(err)
}
