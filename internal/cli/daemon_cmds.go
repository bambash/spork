package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/proc"
)

const (
	// callTimeout bounds one call to the daemon. It is longer than the
	// waits of the client for a connection and for the proof, so those
	// decide between "not running" and "no answer".
	callTimeout = 10 * time.Second
	// startWait is how long "spork start" waits for the new daemon to
	// answer.
	startWait = 20 * time.Second
	// unreadWait is the longest time that "spork status" waits for the number
	// of unread notifications.
	unreadWait = 2 * time.Second
	// stopWait is how long "spork stop" waits for the run file to go.
	stopWait = 15 * time.Second
	// pollStep is the wait between two looks while a command waits.
	pollStep = 100 * time.Millisecond
	// defaultStopWait is how long "spork stop" lets the replies in flight
	// run by default.
	defaultStopWait = 2 * time.Minute
	// maxStopWait is the longest --wait: the limit of the daemon.
	maxStopWait = apitypes.DaemonStopWaitMax * time.Second
	// progressStep is the time between two looks at the replies in flight
	// while a stop waits for them.
	progressStep = 500 * time.Millisecond
	// startLogName is the file in the logs folder that takes what a
	// detached daemon writes to its standard output and standard error.
	startLogName = "daemon-start.log"
	// maxStartOutput is the most that "spork start" prints of the start
	// log of a daemon that ended.
	maxStartOutput = 4096
	// exitNotRunning is the exit code of status, stop, open and restart
	// when no daemon runs.
	exitNotRunning = 3
	// exitNoAnswer is the exit code of status, stop, open and restart when
	// the daemon did not answer in time.
	exitNoAnswer = 4
)

// exitCodesHelp lists the exit codes of status, stop, open and restart, for
// their help.
const exitCodesHelp = "\n\nExit codes:\n" +
	"  0  done\n" +
	"  1  an error\n" +
	"  3  Spork is not running\n" +
	"  4  Spork did not answer in time"

// exitWithError is the error of a command that ends the process with a code of
// its own, and says why.
type exitWithError struct {
	code int
	err  error
}

// Error returns the reason.
func (e exitWithError) Error() string { return e.err.Error() }

// Unwrap returns the reason.
func (e exitWithError) Unwrap() error { return e.err }

// ExitCode returns the code that the process ends with.
func (e exitWithError) ExitCode() int { return e.code }

// daemonClient is the part of the Go client that the daemon commands use.
type daemonClient interface {
	Ping(ctx context.Context) error
	Meta(ctx context.Context) (apitypes.Meta, error)
	Nonce(ctx context.Context) (apitypes.NonceResponse, error)
	StopDaemon(ctx context.Context, wait time.Duration, engines bool) (apitypes.DaemonStopAnswer, error)
	Notifications(ctx context.Context) (apitypes.NotificationList, error)
	// Do sends one request to the admin API, as client.Client.Do does.
	Do(ctx context.Context, method, path string, in, out any) error
	Close()
}

// daemonDeps is what the daemon commands take from outside: the client, the
// start of a process, the browser and the clock. Tests replace them.
type daemonDeps struct {
	newClient func(config.Layout) (daemonClient, error)
	// serveCommand returns the program that runs "spork serve", and the
	// arguments that come before "serve".
	serveCommand func() (program string, args []string, err error)
	// serveFlags come after "serve". Tests set the ports with them.
	serveFlags   []string
	environ      func() []string
	startProcess func(ctx context.Context, spec proc.Spec) (proc.Identity, error)
	// waitProcess returns when the process has ended or ctx has ended.
	waitProcess func(ctx context.Context, id proc.Identity)
	// alive reports whether the process with an identity runs.
	alive       func(id proc.Identity) bool
	openBrowser func(ctx context.Context, address string) error
	// interrupts returns a channel that closes at the first Ctrl+C, and a
	// function that ends the watch. After the end, Ctrl+C ends the process
	// as usual. Nil watches nothing.
	interrupts func() (<-chan struct{}, func())
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) error
	// tempDir returns the temporary folder of the system. "spork serve
	// --demo" makes the folder of its run in it.
	tempDir func() string
	// unreadLimit is the longest wait of spork status for the number of unread
	// notifications. Zero means unreadWait. Tests set a shorter one.
	unreadLimit time.Duration
	// daemonOptions, when not nil, changes the options of a daemon that
	// "spork serve" runs in this process. Tests use it.
	daemonOptions func(*daemon.Options)
}

// defaultDaemonDeps returns the real dependencies.
func defaultDaemonDeps() *daemonDeps {
	manager := sync.OnceValue(func() *proc.Manager { return proc.New(nil) })
	return &daemonDeps{
		newClient: func(layout config.Layout) (daemonClient, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		serveCommand: func() (string, []string, error) {
			exe, err := os.Executable()
			if err != nil {
				return "", nil, fmt.Errorf("find the spork program: %w", err)
			}
			return exe, nil, nil
		},
		// The daemon is the user's own program, not an engine, so it gets
		// the whole environment of the caller.
		environ: os.Environ,
		startProcess: func(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
			return manager().Start(ctx, spec)
		},
		waitProcess: func(ctx context.Context, id proc.Identity) {
			_, _, _ = manager().Wait(ctx, id)
		},
		alive:       func(id proc.Identity) bool { return manager().Alive(id) },
		openBrowser: openBrowser,
		interrupts:  watchInterrupt,
		now:         time.Now,
		sleep:       sleepContext,
		tempDir:     os.TempDir,
	}
}

// watchInterrupt watches for the first Ctrl+C.
func watchInterrupt() (<-chan struct{}, func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	fired := make(chan struct{})
	quit := make(chan struct{})
	go func() {
		select {
		case <-signals:
			close(fired)
		case <-quit:
		}
	}()
	var once sync.Once
	return fired, func() {
		once.Do(func() {
			signal.Stop(signals)
			close(quit)
		})
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// openBrowser opens the default browser at address.
func openBrowser(ctx context.Context, address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		// The full path, so no program of the same name in the working
		// folder or on the path runs in its place.
		root := os.Getenv("SystemRoot")
		if root == "" {
			return errors.New("SystemRoot is not set")
		}
		cmd = exec.CommandContext(ctx, filepath.Join(root, "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", address)
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", address)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", address)
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("start the browser: %w", err)
	}
	return nil
}

// daemonState is what a command found out about the daemon.
type daemonState string

const (
	// stateRunning: the daemon answered.
	stateRunning daemonState = "running"
	// stateBusy: a program holds the address of the run file and did not
	// answer in time. It is most likely the daemon on a busy machine. The
	// end of the caller's own time counts the same.
	stateBusy daemonState = "busy"
	// stateStopped: no daemon runs.
	stateStopped daemonState = "stopped"
)

// probe is the result of a look for the daemon.
type probe struct {
	state daemonState
	// detail says why the daemon counts as stopped or busy. It is empty
	// when there is no run file.
	detail string
	// other says that another program answers at the address of the run
	// file. A new daemon cannot take that port while it is there.
	other bool
	// late says that the state is busy because the time of the command ran
	// out, which says nothing about the daemon.
	late bool
	// info is the run file. It is zero when there is none.
	info client.RunInfo
	// meta is the answer of the daemon when it runs.
	meta apitypes.Meta
	// client talks to the daemon when it runs. The caller closes it.
	client daemonClient
}

// probe looks for the daemon of the layout. It tells "not running" from "did
// not answer in time", and never sends the admin token to a program that did
// not prove that it is the daemon.
func (d *daemonDeps) probe(ctx context.Context, layout config.Layout) (probe, error) {
	c, err := d.newClient(layout)
	if errors.Is(err, client.ErrNotRunning) {
		return probe{state: stateStopped}, nil
	}
	if err != nil {
		return probe{}, err
	}
	info, err := client.ReadRunInfo(layout)
	if err != nil {
		c.Close()
		return probe{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	meta, err := c.Meta(callCtx)
	switch {
	case err == nil:
		return probe{state: stateRunning, info: info, meta: meta, client: c}, nil
	case noAnswer(err):
		c.Close()
		return probe{state: stateBusy, detail: noAnswerError(err).Error(), info: info, late: !errors.Is(err, client.ErrNoAnswer)}, nil
	case errors.Is(err, client.ErrNotRunning):
		c.Close()
		return probe{state: stateStopped, detail: err.Error(), info: info, other: errors.Is(err, client.ErrOtherProgram)}, nil
	default:
		c.Close()
		return probe{}, err
	}
}

// noAnswer reports whether err says that the daemon did not answer in time.
// The end of the caller's own time says nothing about the daemon, and counts
// the same.
func noAnswer(err error) bool {
	return errors.Is(err, client.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded)
}

// noAnswerError is the error for a daemon that did not answer in time, with
// the exit code exitNoAnswer. The client's own limit points to a busy
// machine. The end of the command's time does not, and has its own words.
func noAnswerError(err error) error {
	if errors.Is(err, client.ErrNoAnswer) {
		return exitWithError{exitNoAnswer, errors.New("the Spork daemon is running and does not answer at the moment. " +
			"The machine may be busy, for example with the load of a model. Try again in a moment")}
	}
	return exitWithError{exitNoAnswer, errors.New(lateText(callTimeout))}
}

// busyError is the error of a command that needs an answer from a daemon
// that the probe found busy.
func busyError(p probe) error {
	if p.late {
		return noAnswerError(context.DeadlineExceeded)
	}
	return noAnswerError(client.ErrNoAnswer)
}

// writeOther prints the note for another program on the port of the run
// file.
func writeOther(w io.Writer, p probe) {
	if p.other {
		fmt.Fprintf(w, "Another program answers at %s, the address of the last Spork daemon. Spork cannot use that port while that program holds it.\n", p.info.ControlAddr)
	}
}

func newStatusCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether Spork is running",
		Long: "Show whether the Spork daemon is running, its addresses, its version,\n" +
			"its uptime, a newer release of Spork that it knows of, and the number of unread\n" +
			"notifications." + exitCodesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			p, err := deps.probe(cmd.Context(), layout)
			if err != nil {
				return err
			}
			s := newStatus(p, layout, deps.now())
			if p.client != nil {
				limit := deps.unreadLimit
				if limit <= 0 {
					limit = unreadWait
				}
				s.UnreadNotifications = unreadNow(cmd.Context(), p.client, limit)
				p.client.Close()
			}
			if asJSON {
				if err := writeJSON(cmd.OutOrStdout(), s); err != nil {
					return err
				}
			} else {
				writeStatus(cmd.OutOrStdout(), s, p)
			}
			switch p.state {
			case stateStopped:
				return exitError(exitNotRunning)
			case stateBusy:
				return exitError(exitNoAnswer)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

// status is the output of "spork status --json". Its keys are stable:
// every key is there in every state.
type status struct {
	// Running is true when a daemon runs, also when it is busy.
	Running bool `json:"running"`
	// State is "running", "busy" or "stopped". Busy means that the daemon
	// did not answer in time.
	State string `json:"state"`
	// Detail says why the daemon counts as busy or stopped, or is empty.
	Detail      string `json:"detail"`
	PID         int    `json:"pid"`
	ControlAddr string `json:"control_addr"`
	GatewayAddr string `json:"gateway_addr"`
	Version     string `json:"version"`
	// StartedAt is an RFC 3339 time, or empty.
	StartedAt     string `json:"started_at"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	Demo          bool   `json:"demo"`
	Home          string `json:"home"`
	// NewerVersion is a newer release of Spork that the daemon knows of, or
	// empty.
	NewerVersion string `json:"newer_version"`
	// NewerURL is the address of the release page of NewerVersion, or empty.
	NewerURL string `json:"newer_url"`
	// NetworkURLs are the https addresses for other devices. Empty in
	// loopback mode and when the daemon does not answer.
	NetworkURLs []string `json:"network_urls"`
	// CertificateFingerprint is the fingerprint of the certificate
	// authority, or empty.
	CertificateFingerprint string `json:"certificate_fingerprint"`
	// UnreadNotifications is the number of unread notifications, or null when
	// the daemon gave none: it is stopped or busy, or the read failed.
	UnreadNotifications *int `json:"unread_notifications"`
}

func newStatus(p probe, layout config.Layout, now time.Time) status {
	s := status{State: string(p.state), Detail: p.detail, Home: layout.Home, NetworkURLs: []string{}}
	if p.state == stateStopped {
		return s
	}
	s.Running = true
	s.PID = p.info.PID
	s.ControlAddr = p.info.ControlAddr
	s.GatewayAddr = p.info.GatewayAddr
	s.Version = p.info.Version
	if !p.info.StartedAt.IsZero() {
		s.StartedAt = p.info.StartedAt.UTC().Format(time.RFC3339)
		if up := now.Sub(p.info.StartedAt); up > 0 {
			s.UptimeSeconds = int64(up / time.Second)
		}
	}
	if p.state == stateRunning {
		s.Version = p.meta.Version
		s.Demo = p.meta.Demo
		if u := p.meta.SporkUpdate; u != nil {
			s.NewerVersion, s.NewerURL = u.Version, u.URL
		}
		if p.meta.NetworkURLs != nil {
			s.NetworkURLs = p.meta.NetworkURLs
		}
		s.CertificateFingerprint = p.meta.CertificateFingerprint
	}
	return s
}

// unreadNow returns the number of unread notifications, or nil when the daemon
// does not give it within limit. The status must not fail for it, so an error
// is not reported.
func unreadNow(ctx context.Context, c daemonClient, limit time.Duration) *int {
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	list, err := c.Notifications(callCtx)
	if err != nil {
		return nil
	}
	return &list.Unread
}

func writeStatus(w io.Writer, s status, p probe) {
	switch p.state {
	case stateStopped:
		fmt.Fprintln(w, "Spork is not running.")
		writeOther(w, p)
		fmt.Fprintln(w, "Run 'spork start' to start it.")
		return
	case stateBusy:
		if p.late {
			fmt.Fprintf(w, "Spork is running and did not answer within %d seconds, the time limit of this command.\n", int(callTimeout/time.Second))
		} else {
			fmt.Fprintln(w, "Spork is running and does not answer at the moment. The machine may be busy, for example with the load of a model.")
		}
	default:
		fmt.Fprintln(w, "Spork is running.")
	}
	gateway := s.GatewayAddr
	if gateway == "" {
		gateway = "not running"
	}
	rows := [][2]string{{"Workbench", "http://" + s.ControlAddr}}
	for i, u := range s.NetworkURLs {
		label := ""
		if i == 0 {
			label = "Network"
		}
		rows = append(rows, [2]string{label, u})
	}
	if s.CertificateFingerprint != "" {
		rows = append(rows, [2]string{"Certificate", s.CertificateFingerprint})
	}
	rows = append(rows,
		[2]string{"Gateway", gateway},
		[2]string{"Version", s.Version},
	)
	if s.NewerVersion != "" {
		rows = append(rows, [2]string{"Update", s.NewerVersion + " is available: " + s.NewerURL})
	}
	if n := s.UnreadNotifications; n != nil && *n > 0 {
		rows = append(rows, [2]string{"Notifications", fmt.Sprintf("%d unread. Run spork notifications to see them.", *n)})
	}
	rows = append(rows, [2]string{"Uptime", uptime(time.Duration(s.UptimeSeconds) * time.Second)})
	if p.state == stateRunning {
		demo := "off"
		if s.Demo {
			demo = "on"
		}
		rows = append(rows, [2]string{"Demo mode", demo})
	}
	rows = append(rows, [2]string{"Process", fmt.Sprint(s.PID)}, [2]string{"Home", s.Home})
	// The label column is ten wide, and wider when a label needs it, so the
	// values stay in one column.
	width := 10
	for _, row := range rows {
		width = max(width, len(row[0]))
	}
	for _, row := range rows {
		fmt.Fprintf(w, "  %-*s %s\n", width, row[0], row[1])
	}
}

// uptime writes a duration in its two largest units, such as "3h 12m".
func uptime(d time.Duration) string {
	d = d.Truncate(time.Second)
	days := int(d / (24 * time.Hour))
	hours := int(d/time.Hour) % 24
	minutes := int(d/time.Minute) % 60
	seconds := int(d/time.Second) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

func newStartCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the Spork daemon in the background",
		Long: "Start the Spork daemon in the background and wait until it answers.\n" +
			"It keeps running after this terminal closes. 'spork stop' stops it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			return deps.startCmd(cmd, layout)
		},
	}
	return cmd
}

// startCmd is "spork start" after the home is known.
func (d *daemonDeps) startCmd(cmd *cobra.Command, layout config.Layout) error {
	out := cmd.OutOrStdout()
	p, err := d.probe(cmd.Context(), layout)
	if err != nil {
		return err
	}
	switch p.state {
	case stateRunning:
		p.client.Close()
		fmt.Fprintf(out, "Spork is already running at http://%s.\n", p.info.ControlAddr)
		return nil
	case stateBusy:
		// A second daemon could not take the port of the first.
		fmt.Fprintln(out, "Spork is already running, and does not answer at the moment. The machine may be busy, for example with the load of a model.")
		return nil
	}
	writeOther(cmd.ErrOrStderr(), p)
	info, err := d.start(cmd.Context(), layout)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Spork is running at http://%s.\n", info.ControlAddr)
	return nil
}

// start starts a detached daemon and waits until it answers. While it
// waits, "not running" and "no answer" both mean "not yet".
func (d *daemonDeps) start(ctx context.Context, layout config.Layout) (client.RunInfo, error) {
	if err := layout.Ensure(); err != nil {
		return client.RunInfo{}, withCode(err)
	}
	program, args, err := d.serveCommand()
	if err != nil {
		return client.RunInfo{}, err
	}
	args = append(args, "serve", "--"+detachedFlag)
	args = append(args, d.serveFlags...)
	logPath := filepath.Join(layout.LogsDir(), startLogName)
	// The start log is appended to. Only what this start adds is of
	// interest.
	var offset int64
	if info, err := os.Stat(logPath); err == nil {
		offset = info.Size()
	}

	id, err := d.startProcess(ctx, proc.Spec{
		Program: program,
		Args:    args,
		Env:     d.environ(),
		// The home, so the daemon holds no folder of the caller open.
		Dir:     layout.Home,
		LogFile: logPath,
	})
	if err != nil {
		return client.RunInfo{}, fmt.Errorf("start the daemon: %w", err)
	}
	waitCtx, endWait := context.WithCancel(ctx)
	defer endWait()
	ended := make(chan struct{})
	go func() {
		d.waitProcess(waitCtx, id)
		close(ended)
	}()

	deadline := d.now().Add(startWait)
	var last error
	for {
		select {
		case <-ended:
			if ctx.Err() == nil {
				// Another start can have won the lock at the same moment: the
				// child then ended with already_running. The daemon that holds
				// the home can still be on its way to its run file, so it gets
				// the rest of the wait (D1478).
				info, err := d.answers(ctx, layout)
				if err == nil {
					return info, nil
				}
				if !homeWasHeld(logPath, offset) || !d.now().Before(deadline) {
					return client.RunInfo{}, startFailed(logPath, offset)
				}
				if err := d.sleep(ctx, pollStep); err != nil {
					return client.RunInfo{}, err
				}
				continue
			}
		default:
		}
		if err := ctx.Err(); err != nil {
			return client.RunInfo{}, err
		}
		info, err := d.answers(ctx, layout)
		if err == nil {
			return info, nil
		}
		last = err
		if !d.now().Before(deadline) {
			break
		}
		if err := d.sleep(ctx, pollStep); err != nil {
			return client.RunInfo{}, err
		}
	}
	if noAnswer(last) {
		return client.RunInfo{}, fmt.Errorf("the Spork daemon started and does not answer after %d seconds. The machine may be busy. Run 'spork status' in a moment. The start log is %s", int(startWait/time.Second), logPath)
	}
	return client.RunInfo{}, fmt.Errorf("the Spork daemon did not answer within %d seconds (%w). The start log is %s", int(startWait/time.Second), last, logPath)
}

// answers checks once whether the daemon answers, and returns its run file.
func (d *daemonDeps) answers(ctx context.Context, layout config.Layout) (client.RunInfo, error) {
	c, err := d.newClient(layout)
	if err != nil {
		return client.RunInfo{}, err
	}
	defer c.Close()
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := c.Ping(callCtx); err != nil {
		return client.RunInfo{}, err
	}
	return client.ReadRunInfo(layout)
}

// homeWasHeld reports whether a daemon of this start wrote that another daemon
// holds the home. Two starts at the same moment share the start log, so the
// line can come from the daemon of the other start. The caller then waits
// longer than it needs to, and still reports the error.
func homeWasHeld(logPath string, offset int64) bool {
	return strings.Contains(startOutput(logPath, offset), "["+daemon.CodeAlreadyRunning+"]")
}

// startOutput returns what was added to the start log after offset, up to
// maxStartOutput bytes. It is empty when the log cannot be read.
func startOutput(logPath string, offset int64) string {
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, _ := io.ReadAll(io.LimitReader(f, maxStartOutput))
	return strings.TrimSpace(string(data))
}

// startFailed is the error of a daemon that ended before it answered. It
// holds what the daemon wrote to the start log during this start.
func startFailed(logPath string, offset int64) error {
	said := startOutput(logPath, offset)
	if said == "" {
		return fmt.Errorf("the Spork daemon ended before it answered, and wrote nothing. The start log is %s", logPath)
	}
	return fmt.Errorf("the Spork daemon ended before it answered. It wrote:\n%s\nThe start log is %s", indent(said), logPath)
}

func indent(text string) string {
	return "  " + strings.ReplaceAll(text, "\n", "\n  ")
}

// stopOptions are the choices of stop and restart.
type stopOptions struct {
	// engines unloads every model first.
	engines bool
	// wait is the longest time that the replies in flight may run. 0 cuts
	// them at once.
	wait time.Duration
}

// addStopFlags adds --wait and --now to a command.
func addStopFlags(cmd *cobra.Command, wait *time.Duration, now *bool) {
	cmd.Flags().DurationVar(wait, "wait", defaultStopWait,
		"how long the replies in flight may run before Spork cuts them, up to 1h; 0 cuts them at once")
	cmd.Flags().BoolVar(now, "now", false, "stop at once and cut the replies in flight")
	cmd.MarkFlagsMutuallyExclusive("wait", "now")
}

// stopWaitOf checks --wait and --now and returns the wait.
func stopWaitOf(wait time.Duration, now bool) (time.Duration, error) {
	if now {
		return 0, nil
	}
	if wait < 0 || wait > maxStopWait {
		return 0, usageError{fmt.Errorf("--wait must be from 0s to %s, and it is %s", maxStopWait, wait)}
	}
	return wait, nil
}

// replies returns "1 reply" or "n replies".
func replies(n int) string {
	if n == 1 {
		return "1 reply"
	}
	return fmt.Sprintf("%d replies", n)
}

// writeStopped says how the stop ended. The last line comes from the stop
// record of the daemon that the stop ended, because only the daemon knows
// how many replies its wait cut. A record that is missing, unreadable or of
// another process gives the plain line, which makes no claim about replies.
func writeStopped(out io.Writer, layout config.Layout, pid int) {
	rec, err := client.ReadStopRecord(layout)
	switch {
	case err != nil || rec.PID != pid, rec.InFlight == 0:
		fmt.Fprintln(out, "Spork stopped.")
	case rec.Cut == 0:
		fmt.Fprintln(out, "Spork waited for the replies in flight to end, and stopped.")
	default:
		fmt.Fprintf(out, "Spork stopped and cut %s.\n", replies(rec.Cut))
	}
}

// inFlightNow returns the number of gateway requests in flight, from the
// instances of the fleet. It returns false when the daemon gives no answer,
// as at the end of a stop.
func inFlightNow(ctx context.Context, c daemonClient) (int, bool) {
	callCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var fleet apitypes.FleetResponse
	if err := c.Do(callCtx, http.MethodGet, "/api/v1/fleet", nil, &fleet); err != nil {
		return 0, false
	}
	n := 0
	for _, in := range fleet.Instances {
		n += in.InFlight
	}
	return n, true
}

// cutNow asks the daemon to end the wait of its stop at once. A daemon that
// is gone or going needs no second request, so an error is not reported.
func cutNow(ctx context.Context, c daemonClient) {
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	_, _ = c.StopDaemon(callCtx, 0, false)
}

func newStopCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	var (
		engines, now bool
		wait         time.Duration
	)
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the Spork daemon",
		Long: "Ask the Spork daemon to stop, and wait until it has stopped.\n" +
			"A loaded model keeps running: the next daemon takes it over. A model that\n" +
			"is still loading is stopped. With --engines, every model is unloaded after the\n" +
			"replies in flight end; the unload is the last step, so no reply is cut by it.\n\n" +
			"Replies that the gateway is sending get time to end: Spork takes no new\n" +
			"request and waits up to --wait for them, then cuts the rest. A cut reply\n" +
			"ends with an error with the code gateway_stopping. --now, or Ctrl+C while\n" +
			"Spork waits, cuts them at once." + exitCodesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			limit, err := stopWaitOf(wait, now)
			if err != nil {
				return err
			}
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			result, err := deps.stop(cmd, layout, stopOptions{engines: engines, wait: limit})
			if err != nil {
				return err
			}
			if result == stopNotRunning {
				return exitError(exitNotRunning)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&engines, "engines", false,
		"unload every model after the replies in flight end, so no engine keeps running; --now unloads at once")
	addStopFlags(cmd, &wait, &now)
	return cmd
}

// stopResult is what stop found and did.
type stopResult int

const (
	// stopDone: the daemon stopped.
	stopDone stopResult = iota
	// stopNotRunning: no daemon ran.
	stopNotRunning
)

// stop asks the daemon to stop and waits until its run file is gone, or
// until the process that the run file names has ended. With engines, it
// first asks the daemon to stop every instance: the daemon waits for a stop
// that is under way before it ends. While the daemon lets the replies in
// flight run, stop says how many remain, and the first Ctrl+C asks the
// daemon to cut them at once. It says what it did.
func (d *daemonDeps) stop(cmd *cobra.Command, layout config.Layout, opts stopOptions) (stopResult, error) {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	p, err := d.probe(ctx, layout)
	if err != nil {
		return 0, err
	}
	switch p.state {
	case stateStopped:
		fmt.Fprintln(out, "Spork is not running.")
		writeOther(out, p)
		return stopNotRunning, nil
	case stateBusy:
		return 0, busyError(p)
	}
	defer p.client.Close()
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// A daemon that shuts down already counts as not running. It is then
	// on its way, so wait for it all the same. With engines, the daemon
	// unloads the instances after its wait, because it cannot be asked once
	// it has stopped.
	answer, err := p.client.StopDaemon(callCtx, opts.wait, opts.engines)
	if err != nil && !errors.Is(err, client.ErrNotRunning) {
		if noAnswer(err) {
			return 0, noAnswerError(err)
		}
		return 0, fmt.Errorf("ask the daemon to stop: %w", err)
	}
	wait := time.Duration(answer.WaitSeconds) * time.Second
	waiting := answer.InFlight > 0 && wait > 0
	switch {
	case waiting:
		fmt.Fprintf(out, "%s in flight. Spork takes no new request and waits up to %s before it cuts what still runs. "+
			"Press Ctrl+C or run 'spork stop --now' to stop at once.\n", replies(answer.InFlight), wait)
	case answer.InFlight > 0:
		fmt.Fprintf(out, "%s in flight. Spork stops at once and cuts what still runs.\n", replies(answer.InFlight))
	}
	if opts.engines {
		if wait > 0 {
			fmt.Fprintln(out, "Spork unloads every model when the replies in flight end.")
		} else {
			fmt.Fprintln(out, "Spork unloads every model at once.")
		}
	}
	interrupted, endWatch := (<-chan struct{})(nil), func() {}
	if waiting && d.interrupts != nil {
		interrupted, endWatch = d.interrupts()
	}
	defer endWatch()

	last := answer.InFlight
	begin := d.now()
	nextLook := begin.Add(progressStep)
	deadline := begin.Add(wait + stopWait)
	id := proc.Identity{PID: p.info.PID, Created: p.info.Created}
	for {
		// Lstat opens no handle, which on Windows would block the removal.
		if _, err := os.Lstat(layout.DaemonFile()); errors.Is(err, fs.ErrNotExist) {
			writeStopped(out, layout, p.info.PID)
			return stopDone, nil
		}
		// The daemon removes its run file before it ends. A process that
		// has ended with its run file still there could not remove it. A
		// run file without a creation stamp names no process for sure.
		if id.Created != 0 && !d.alive(id) {
			writeStopped(out, layout, p.info.PID)
			fmt.Fprintln(out, "Its run file could not be removed. The next start replaces it.")
			return stopDone, nil
		}
		select {
		case <-interrupted:
			interrupted, waiting = nil, false
			endWatch()
			fmt.Fprintln(out, "Stopping at once.")
			cutNow(ctx, p.client)
			deadline = d.now().Add(stopWait)
		default:
		}
		if waiting && !d.now().Before(nextLook) {
			nextLook = d.now().Add(progressStep)
			if n, ok := inFlightNow(ctx, p.client); ok && n != last {
				last = n
				if n > 0 {
					fmt.Fprintf(out, "Waiting for %s.\n", replies(n))
				}
			}
		}
		if !d.now().Before(deadline) {
			return 0, fmt.Errorf("the Spork daemon was asked to stop and still runs after %d seconds. Run 'spork stop' again, or look at the daemon log in %s",
				int(d.now().Sub(begin)/time.Second), layout.LogsDir())
		}
		if err := d.sleep(ctx, pollStep); err != nil {
			return 0, err
		}
	}
}

func newRestartCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	var (
		now  bool
		wait time.Duration
	)
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Stop the Spork daemon and start it again",
		Long: "Stop the Spork daemon, then start it again in the background. When it\n" +
			"is not running, start it. Loaded models keep running.\n\n" +
			"Replies in flight get time to end, as with 'spork stop'." + exitCodesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			limit, err := stopWaitOf(wait, now)
			if err != nil {
				return err
			}
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			if _, err := deps.stop(cmd, layout, stopOptions{wait: limit}); err != nil {
				return err
			}
			return deps.startCmd(cmd, layout)
		},
	}
	addStopFlags(cmd, &wait, &now)
	return cmd
}

func newOpenCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	return &cobra.Command{
		Use:   "open",
		Short: "Open the workbench in the browser",
		Long: "Open the workbench in the default browser, signed in. Spork starts first\n" +
			"when it is not running. When no browser opens, the command prints an\n" +
			"address that signs in once, within 60 seconds." + exitCodesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			return deps.open(cmd, layout)
		},
	}
}

// open is "spork open" after the home is known.
func (d *daemonDeps) open(cmd *cobra.Command, layout config.Layout) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	p, err := d.probe(ctx, layout)
	if err != nil {
		return err
	}
	c := p.client
	switch p.state {
	case stateBusy:
		return busyError(p)
	case stateStopped:
		fmt.Fprintln(out, "Spork is not running. Starting it.")
		writeOther(out, p)
		if _, err := d.start(ctx, layout); err != nil {
			return err
		}
		if c, err = d.newClient(layout); err != nil {
			return err
		}
	}
	defer c.Close()
	return d.signIn(ctx, out, c, layout)
}

// signIn asks the daemon of the layout for a login code and opens the
// workbench in the browser, signed in. When no browser opens, it prints the
// sign-in address, which works once, within 60 seconds.
func (d *daemonDeps) signIn(ctx context.Context, out io.Writer, c daemonClient, layout config.Layout) error {
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	nonce, err := c.Nonce(callCtx)
	if err != nil {
		switch {
		case noAnswer(err):
			return noAnswerError(err)
		case errors.Is(err, client.ErrNotRunning):
			return exitWithError{exitNotRunning, fmt.Errorf("get a sign-in code: %w", err)}
		}
		return fmt.Errorf("get a sign-in code: %w", err)
	}
	// The client proved the daemon before it asked. The address must still
	// be the daemon's own, so the code goes nowhere else.
	info, err := client.ReadRunInfo(layout)
	if err != nil {
		return err
	}
	if err := checkLoginURL(nonce.LoginURL, info.ControlAddr); err != nil {
		return err
	}
	if err := d.openBrowser(ctx, nonce.LoginURL); err != nil {
		// The address goes to the terminal of the user who asked, and to
		// no log.
		fmt.Fprintf(out, "Spork could not open a browser (%v).\n"+
			"Open this address in your browser. It signs in once, within 60 seconds:\n\n  %s\n", err, nonce.LoginURL)
		return nil
	}
	fmt.Fprintln(out, "The workbench is open in your browser.")
	return nil
}

// checkLoginURL checks that the sign-in address is the workbench of the
// daemon at controlAddr: http, a loopback address, and the code in the
// fragment. The error does not quote the address, which holds the code.
func checkLoginURL(address, controlAddr string) error {
	u, err := url.Parse(address)
	if err != nil {
		return errors.New("the daemon gave a sign-in address that is not an address")
	}
	host, err := netip.ParseAddrPort(u.Host)
	if u.Scheme != "http" || err != nil || !host.Addr().IsLoopback() || u.Host != controlAddr ||
		u.RawQuery != "" || u.User != nil || u.Fragment == "" {
		return fmt.Errorf("the daemon gave a sign-in address that is not its workbench at http://%s, so Spork does not open it", controlAddr)
	}
	return nil
}
