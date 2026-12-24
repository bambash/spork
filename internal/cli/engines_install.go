package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

const (
	// codeEngineReleaseBlocked: Spork cannot install the release, and no more
	// specific code says why.
	codeEngineReleaseBlocked = "engine_release_blocked"
	// codeEngineDefaultFailed: the install is done, but the copy did not become
	// the default that the command asked for.
	codeEngineDefaultFailed = "engine_default_failed"
	// codeReadFailed: a read of the install failed while the install may run.
	codeReadFailed = "read_failed"
	// codeInstallFailed is the code of a failed install that the daemon gave no
	// code for.
	codeInstallFailed = "install_failed"
)

// The outcomes of an install, as the JSON document of install and update names
// them. The outcomes that unload also uses (failed, interrupted and
// daemon_stopped) are the ones of serve_cmds.go.
const (
	outcomeInstalled = "installed"
	outcomeStarted   = "started"
	outcomeUnknown   = "unknown"
	outcomeCancelled = "cancelled"
)

// errInstallMissing says that the daemon no longer lists the install that the
// command waits for.
var errInstallMissing = errors.New("the install is not listed")

// installOptions are the choices of spork engines install. makeDefault makes the
// new copy the default when the install ends well.
type installOptions struct{ yes, noWait, json, makeDefault bool }

// installOutput is the JSON document of spork engines install. Install is the
// job as the daemon sent it, or null when no job started.
type installOutput struct {
	// Outcome is installed, started, failed, cancelled, interrupted,
	// daemon_stopped, unknown, up_to_date or default_changed. unknown: a read of
	// the install failed, and the install may still run. up_to_date and
	// default_changed come from update, and have no install job.
	Outcome string `json:"outcome"`
	Version string `json:"version"`
	// Install is the job as the daemon sent it.
	Install *apitypes.EngineInstall `json:"install"`
}

// newEnginesInstallCmd returns spork engines install ENGINE [VERSION].
func newEnginesInstallCmd(deps *enginesDeps) *cobra.Command {
	var o installOptions
	cmd := &cobra.Command{
		Use:   "install ENGINE [VERSION]",
		Short: "Install a release of an engine beside the copies you have",
		Long: "Install a release of an engine beside the copies that you have. Without VERSION, it\n" +
			"installs the newest release. The command prints the facts of the install on standard\n" +
			"error, as the workbench shows them, then asks when the workbench asks. A release that\n" +
			"Spork cannot verify and an engine that needs a confirmation are such cases. Without a\n" +
			"terminal it needs --yes. --yes never accepts a repository that is not accepted.\n" +
			"Ctrl+C ends the wait, and the install goes on. Cancel it with spork engines cancel.",
		Args:              installArgs(),
		ValidArgsFunction: completeInstall(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			version := ""
			if len(args) == 2 {
				version = args[1]
			}
			return runEngineInstall(commandContext(cmd), deps, args[0], version, o, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&o.yes, "yes", false, "install without a question, for scripts; the notices are still printed")
	cmd.Flags().BoolVar(&o.noWait, "no-wait", false, "start the install and return at once")
	cmd.Flags().BoolVar(&o.json, "json", false, "print the install as one JSON document")
	return cmd
}

// completeInstall returns the ValidArgsFunction of spork engines install. It
// offers the engine IDs, then the versions that Spork can install and has no
// copy of. It reads the list of the last check and never asks the publisher.
func completeInstall(deps *enginesDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	engines := completeEngines(deps)
	return func(cmd *cobra.Command, args []string, word string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) != 1 {
			return engines(cmd, args, word)
		}
		ctx := commandContext(cmd)
		list, ok := completionEngines(ctx, deps)
		if !ok {
			return nil, directive
		}
		e, ok := findEngine(list, args[0])
		if !ok {
			return nil, directive
		}
		api, err := openEngines(deps)
		if err != nil {
			return nil, directive
		}
		defer api.Close()
		cctx, cancel := context.WithTimeout(ctx, completeLimit)
		defer cancel()
		all, err := api.EngineReleases(cctx, e.ID, false)
		if err != nil {
			return nil, directive
		}
		var entries []string
		for _, rel := range all.Releases {
			if !rel.Installable || rel.Installed {
				continue
			}
			if entry, ok := completionEntry(modelRef{ID: rel.Version}); ok {
				entries = append(entries, entry)
			}
		}
		return entries, directive
	}
}

// newEnginesCancelCmd returns spork engines cancel ENGINE.
func newEnginesCancelCmd(deps *enginesDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel ENGINE",
		Short: "Cancel the install of an engine that runs",
		Long: "Cancel the install of an engine that runs. Spork removes what the install wrote.\n" +
			"The command asks no question.",
		Args:              engineArgs("ENGINE"),
		ValidArgsFunction: completeEngines(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := openEngines(deps)
			if err != nil {
				return err
			}
			defer api.Close()
			return runEnginesCancel(commandContext(cmd), api, args[0], cmd.OutOrStdout())
		},
	}
}

// installArgs checks the arguments of spork engines install: an ENGINE and an
// optional VERSION, neither of them empty.
func installArgs() cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < 1 || len(args) > 2 {
			return usageError{fmt.Errorf("%s takes ENGINE [VERSION]", cmd.CommandPath())}
		}
		for i, a := range args {
			if strings.TrimSpace(a) == "" {
				return usageError{fmt.Errorf("%s: the %s is empty", cmd.CommandPath(), []string{"ENGINE", "VERSION"}[i])}
			}
		}
		return nil
	}
}

// installRun is one run of spork engines install. result gets the words for
// people. With --json the words go to standard error, and standard output gets
// one JSON document.
type installRun struct {
	deps   *enginesDeps
	api    enginesAPI
	o      installOptions
	reader *bufio.Reader
	result io.Writer
	stdout io.Writer
	stderr io.Writer
	e      apitypes.Engine
}

// runEngineInstall installs a release of an engine. The order of the checks is
// the order of the facts: no request changes anything before the facts are
// shown and the question is answered.
func runEngineInstall(ctx context.Context, deps *enginesDeps, engineArg, version string, o installOptions, in io.Reader, stdout, stderr io.Writer) error {
	api, err := openEngines(deps)
	if err != nil {
		return err
	}
	defer api.Close()
	return newInstallRun(deps, api, o, in, stdout, stderr).run(ctx, engineArg, version, in)
}

// newInstallRun returns the run of one install command. With --json the words
// go to standard error, and standard output gets one JSON document.
func newInstallRun(deps *enginesDeps, api enginesAPI, o installOptions, in io.Reader, stdout, stderr io.Writer) *installRun {
	r := &installRun{deps: deps, api: api, o: o, reader: bufio.NewReader(in), result: stdout, stdout: stdout, stderr: stderr}
	if o.json {
		r.result = stderr
	}
	return r
}

// run finds the engine, attaches to an install that runs, and otherwise checks
// the release, shows its facts, asks, and starts the install.
func (r *installRun) run(ctx context.Context, engineArg, version string, in io.Reader) error {
	job, err := r.start(ctx, engineArg, version)
	if err != nil {
		return err
	}
	if job != nil {
		return r.attach(ctx, *job)
	}
	all, rel, err := r.release(ctx, version)
	if err != nil {
		return err
	}
	if rel.Installed {
		return r.installedRefusal(all, rel)
	}
	return r.install(ctx, all, rel, in)
}

// start finds the engine and reads its installs. It returns the install that
// runs when the command attaches to it. A running install that the command
// cannot attach to is a refusal.
func (r *installRun) start(ctx context.Context, engineArg, version string) (*apitypes.EngineInstall, error) {
	list, err := engineCall(ctx, r.api.Engines)
	if err != nil {
		return nil, engineError(err)
	}
	e, ok := findEngine(list, engineArg)
	if !ok {
		return nil, engineUnknown(list, engineArg)
	}
	r.e = e
	installs, err := engineCall(ctx, func(c context.Context) ([]apitypes.EngineInstall, error) {
		return r.api.EngineInstalls(c, e.ID)
	})
	if err != nil {
		return nil, engineError(err)
	}
	job, ok := runningInstall(installs)
	if !ok {
		return nil, nil
	}
	if !attachable(job, version, r.o.makeDefault) {
		return nil, serveError{exit: exitRefused, code: apitypes.CodeEngineInstallRunning,
			message: fmt.Sprintf("An install of %s %s runs already. Wait for it, or cancel it with spork engines cancel %s.",
				plain(engineName(e)), plain(job.Version), plain(e.ID))}
	}
	return &job, nil
}

// attach says that an install runs already, and waits for it.
func (r *installRun) attach(ctx context.Context, job apitypes.EngineInstall) error {
	fmt.Fprintf(r.result, "An install of %s %s runs already.\n", plain(engineName(r.e)), plain(job.Version))
	return r.begin(ctx, job)
}

// installedRefusal is the refusal of a release that is installed already.
func (r *installRun) installedRefusal(all apitypes.EngineReleases, rel apitypes.EngineRelease) error {
	name, ver := plain(engineName(r.e)), plain(rel.Version)
	if all.DefaultVersion == rel.Version {
		return releaseRefused(apitypes.CodeEngineVersionInstalled, fmt.Sprintf("%s %s is installed, and it is the default.", name, ver))
	}
	return releaseRefused(apitypes.CodeEngineVersionInstalled, fmt.Sprintf("%s %s is installed already. Make it the default with spork engines default %s %s.",
		name, ver, plain(r.e.ID), ver))
}

// install checks that Spork can install the release, shows its facts, asks when
// the workbench asks, and starts the install with the request of the notice.
func (r *installRun) install(ctx context.Context, all apitypes.EngineReleases, rel apitypes.EngineRelease, in io.Reader) error {
	e := r.e
	if err := releaseRefusal(e, all, rel); err != nil {
		return err
	}
	asks := writeInstallNotice(r.stderr, e, rel, all)
	if asks && !r.o.yes {
		if !r.deps.isTerminal(in) {
			return confirmNeeded("This install needs a confirmation, and the input is not a terminal. " +
				"Read the text above, then pass --yes. Nothing was installed.")
		}
		if !askYes(r.reader, r.stderr, fmt.Sprintf("Install %s %s?", plain(engineName(e)), plain(rel.Version))) {
			fmt.Fprintln(r.result, "Nothing was installed.")
			return nil
		}
	}
	req := apitypes.EngineInstallRequest{
		Version:     rel.Version,
		MakeDefault: r.o.makeDefault,
		// Only a person who saw the facts, or --yes, confirms.
		Confirm: all.Install.NeedsConfirm,
		// The daemon refuses the install when the repository changed since the
		// notice was printed.
		Repository: all.Repository,
	}
	job, err := engineCall(ctx, func(c context.Context) (apitypes.EngineInstall, error) {
		return r.api.InstallEngine(c, e.ID, req)
	})
	if err != nil {
		return r.installStartError(err)
	}
	return r.begin(ctx, job)
}

// attachable reports whether a command attaches to an install that runs. A
// version that is named must be the version of the install, and an install that
// makes the default is attached only to a command that makes the default too.
func attachable(job apitypes.EngineInstall, version string, makeDefault bool) bool {
	sameVersion := version == "" || trimV(version) == trimV(job.Version)
	return sameVersion && (!makeDefault || job.MakeDefault)
}

// runningInstall returns the install that runs, when one runs.
func runningInstall(installs []apitypes.EngineInstall) (apitypes.EngineInstall, bool) {
	for _, job := range installs {
		if job.State == apitypes.EngineInstallRunning {
			return job, true
		}
	}
	return apitypes.EngineInstall{}, false
}

// release reads the releases with a fresh check, because the person started the
// command, and returns the release that the version names. Without a version
// that is the newest one. A check that failed still leaves the older list, and
// its error goes to standard error.
func (r *installRun) release(ctx context.Context, version string) (apitypes.EngineReleases, apitypes.EngineRelease, error) {
	all, err := r.fetchReleases(ctx)
	if err != nil {
		return apitypes.EngineReleases{}, apitypes.EngineRelease{}, err
	}
	if all.CheckError != "" {
		fmt.Fprintln(r.stderr, plain(all.CheckError))
	}
	rel, err := pickRelease(r.e, all, version)
	return all, rel, err
}

// fetchReleases reads the releases with a fresh check. A check that failed
// still leaves the older list, and the caller says so.
func (r *installRun) fetchReleases(ctx context.Context) (apitypes.EngineReleases, error) {
	all, err := engineCall(ctx, func(c context.Context) (apitypes.EngineReleases, error) {
		return r.api.EngineReleases(c, r.e.ID, true)
	})
	if err != nil {
		return apitypes.EngineReleases{}, engineError(err)
	}
	return all, nil
}

// pickRelease returns the release that the version names, or the newest one
// when the version is empty. A release that the list does not hold is an error.
func pickRelease(e apitypes.Engine, all apitypes.EngineReleases, version string) (apitypes.EngineRelease, error) {
	// Only a missing VERSION means the newest release. A VERSION that is empty
	// after its v is removed names no release.
	want := all.Latest
	if version != "" {
		want = trimV(version)
	}
	rel := releaseOf(all, want)
	if rel == nil {
		message := fmt.Sprintf("Spork found no release of %s that it can install.", plain(engineName(e)))
		if version != "" {
			message = fmt.Sprintf("Spork found no release %s of %s that it can install.", plain(version), plain(engineName(e)))
		}
		return apitypes.EngineRelease{}, serveError{exit: exitNotFound, code: apitypes.CodeEngineReleaseNotFound, message: message}
	}
	return *rel, nil
}

// releaseRefusal returns the refusal of a release that cannot be installed, or
// nil when it can. It is checked before any request, also with --yes: a
// repository that is not accepted is never accepted by --yes.
func releaseRefusal(e apitypes.Engine, all apitypes.EngineReleases, rel apitypes.EngineRelease) error {
	if rel.Blocked == "" && rel.Installable && rel.Checksum != "" {
		return nil
	}
	switch rel.Blocked {
	case apitypes.EngineReleaseBlockedNoArchive:
		return releaseRefused(apitypes.InstallFailureNoAsset, "This release has no archive for this machine.")
	case apitypes.EngineReleaseBlockedNoChecksum:
		return checksumMissing()
	case apitypes.EngineReleaseBlockedNotAccepted:
		return notAccepted(e, all)
	case "":
		if rel.Checksum == "" {
			return checksumMissing()
		}
	}
	return releaseRefused(codeEngineReleaseBlocked, "Spork cannot install this release.")
}

// releaseRefused is a refusal that exits with 6 before any request.
func releaseRefused(code, message string) error {
	return serveError{exit: exitRefused, code: code, message: message}
}

// checksumMissing is the refusal of a release that has no checksum file.
func checksumMissing() error {
	return releaseRefused(apitypes.InstallFailureChecksumMissing,
		"This release has no checksum file, so Spork cannot check the download. Spork never installs such a release.")
}

// notAccepted is the refusal of a repository that the owner has not accepted.
// The warning comes first, then the one command that accepts the repository.
func notAccepted(e apitypes.Engine, all apitypes.EngineReleases) error {
	repo, id := plain(all.Repository), plain(e.ID)
	return serveError{exit: exitRefused, code: apitypes.InstallFailureRepoNotAccepted,
		message: fmt.Sprintf("Spork cannot verify this release, and the repository %s is not accepted.", repo),
		detail: "\n  Spork checks only that a download is complete. It cannot check who published the release." +
			"\n  Installing a release runs its code on this machine." +
			"\n  To accept the repository, open the Engines tab of the Models page, or run:" +
			fmt.Sprintf("\n  spork config set engines.repos.%s.accepted %s", id, repo)}
}

// installStartError is the error of a request that starts an install. A request
// that ran out of its time may have started the install, so the message says so.
func (r *installRun) installStartError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, client.ErrNoAnswer) {
		return serveError{exit: exitNoAnswer, code: codeNoAnswer,
			message: "Spork did not answer in time. The install may have started. See spork engines list."}
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code == apitypes.CodeEngineRepositoryChanged {
		return serveError{exit: exitRefused, code: ce.Code,
			message: fmt.Sprintf("The repository of %s changed while the command ran. Run the command again.", plain(engineName(r.e)))}
	}
	return engineError(err)
}

// begin reports an install that started, or that runs already. With --no-wait
// the command returns at once. Otherwise it waits for the end.
func (r *installRun) begin(ctx context.Context, job apitypes.EngineInstall) error {
	name, ver, id := plain(engineName(r.e)), plain(job.Version), plain(r.e.ID)
	if r.o.noWait {
		fmt.Fprintf(r.result, "Spork is installing %s %s. See it with spork engines list. Cancel it with spork engines cancel %s.\n", name, ver, id)
		return r.reportEnd(job, outcomeStarted, nil)
	}
	return r.wait(ctx, job)
}

// installStepState words the state of a step that has ended. The labels of the
// steps are in engines.go.
var installStepState = map[string]string{
	apitypes.EngineStepDone:    "done",
	apitypes.EngineStepFailed:  "failed",
	apitypes.EngineStepSkipped: "skipped",
}

// installProgress shows the steps of an install and its warnings. A step that
// has ended gets one line. The running step gets the progress line.
type installProgress struct {
	w        io.Writer
	prog     *progressWriter
	terminal bool
	// printed is the number of steps that have a line of their own.
	printed int
	// warned is the number of warnings that have a line.
	warned int
}

// header names the install before its steps.
func (p *installProgress) header(job apitypes.EngineInstall, name string) {
	fmt.Fprintf(p.w, "Installing %s %s\n", name, plain(job.Version))
}

// look shows one look at the job and reports whether the job has ended. Each
// look holds every step, so a step that ended between two looks still gets its
// line.
func (p *installProgress) look(job apitypes.EngineInstall) bool {
	for ; p.printed < len(job.Steps); p.printed++ {
		s := job.Steps[p.printed]
		if _, ended := installStepState[s.State]; !ended {
			break
		}
		p.prog.clear()
		fmt.Fprintln(p.w, stepLine(s))
	}
	if p.printed < len(job.Steps) {
		if s := job.Steps[p.printed]; s.State == apitypes.EngineStepRunning {
			if line := runningStepLine(s, p.terminal); line != "" {
				p.prog.show(line)
			}
		}
	}
	for ; p.warned < len(job.Warnings); p.warned++ {
		p.prog.clear()
		fmt.Fprintf(p.w, "Warning: %s\n", plain(job.Warnings[p.warned]))
	}
	return job.State != apitypes.EngineInstallRunning
}

// stepLine is the line of a step that has ended: its state, its label and, for
// a skipped step, its note after a colon.
func stepLine(s apitypes.EngineInstallStep) string {
	line := fmt.Sprintf("  %-8s %s", installStepState[s.State], installStepLabel(s.Name))
	if s.State == apitypes.EngineStepSkipped && s.Note != "" {
		line += ": " + plain(s.Note)
	}
	return line
}

// runningStepLine is the progress line of the running step. A step that counts
// bytes shows its percent. In a log, which is not a terminal, the percent goes
// down to a multiple of 10, and a step without a total or a percent has no
// line: the line of its end comes later. A download then has at most 11 lines.
func runningStepLine(s apitypes.EngineInstallStep, terminal bool) string {
	label := installStepLabel(s.Name)
	if terminal {
		if s.TotalBytes <= 0 {
			return "  " + label
		}
		pct := s.DoneBytes * 100 / s.TotalBytes
		return fmt.Sprintf("  %s: %d%% (%s of %s)", label, pct, bytesText(s.DoneBytes), bytesText(s.TotalBytes))
	}
	if s.TotalBytes <= 0 || s.DoneBytes >= s.TotalBytes {
		return ""
	}
	return fmt.Sprintf("  %s: %d%%", label, s.DoneBytes*100/s.TotalBytes/10*10)
}

// wait follows the install until it ends, and then reports the end. A Ctrl+C
// ends the wait and leaves the install as it is.
func (r *installRun) wait(ctx context.Context, job apitypes.EngineInstall) error {
	name := plain(engineName(r.e))
	terminal := r.deps.isTerminal(r.stderr)
	prog := &progressWriter{w: r.stderr, terminal: terminal}
	p := &installProgress{w: r.stderr, prog: prog, terminal: terminal}
	p.header(job, name)
	last := job
	poll := jobPoll[apitypes.EngineInstall]{
		interrupts: r.deps.interrupts,
		every:      r.deps.poll,
		read: func(c context.Context) (apitypes.EngineInstall, error) {
			installs, err := r.api.EngineInstalls(c, r.e.ID)
			if err != nil {
				return apitypes.EngineInstall{}, err
			}
			got, ok := installByID(installs, job.ID)
			if !ok {
				return apitypes.EngineInstall{}, errInstallMissing
			}
			return got, nil
		},
		show: func(got apitypes.EngineInstall) bool {
			last = got
			return p.look(got)
		},
		busy: func() {
			if terminal {
				prog.clear()
				fmt.Fprintln(r.stderr, "Spork is busy. Still waiting.")
			}
		},
	}
	p.look(job)
	got, err := pollJob(ctx, poll, job)
	prog.clear()
	switch {
	case errors.Is(err, errWaitInterrupted):
		return r.reportEnd(got, outcomeInterrupted, serveError{exit: exitInterrupted, code: codeInterrupted,
			message: fmt.Sprintf("Stopped waiting. Spork goes on installing %s %s. Cancel it with spork engines cancel %s.",
				name, plain(got.Version), plain(r.e.ID))})
	case errors.Is(err, errInstallMissing):
		return r.reportEnd(last, outcomeFailed, serveError{exit: exitFailed, code: apitypes.CodeEngineInstallNotFound,
			message: "Spork no longer lists this install. A restart of Spork ends every install."})
	case errors.Is(err, client.ErrNotRunning):
		return r.reportEnd(last, outcomeDaemonStopped, serveError{exit: exitNotRunning, code: codeNotRunning,
			message: fmt.Sprintf("Spork stopped during the install of %s %s. An install ends when Spork stops.", name, plain(last.Version))})
	case err != nil:
		// The install may still run, so its state is not known. The command
		// does not say that it failed.
		return r.reportEnd(last, outcomeUnknown, serveError{exit: ExitError, code: codeReadFailed,
			message: fmt.Sprintf("Spork could not read the install of %s %s: %s. The state of the install is not known. See it with spork engines list.",
				name, plain(last.Version), readFailure(err))})
	}
	return r.reportDone(got)
}

// installByID returns the job with the ID from a list of the jobs of an engine.
func installByID(installs []apitypes.EngineInstall, id string) (apitypes.EngineInstall, bool) {
	for _, job := range installs {
		if job.ID == id {
			return job, true
		}
	}
	return apitypes.EngineInstall{}, false
}

// reportDone reports the end of a job that the daemon has finished. Each end
// has its own exit code and its own outcome.
func (r *installRun) reportDone(job apitypes.EngineInstall) error {
	name, ver, id := plain(engineName(r.e)), plain(job.Version), plain(r.e.ID)
	switch job.State {
	case apitypes.EngineInstallDone:
		if r.o.makeDefault && !job.MadeDefault {
			err := serveError{exit: exitFailed, code: codeEngineDefaultFailed,
				message: fmt.Sprintf("%s %s is installed, but Spork did not make it the default.", name, ver)}
			if job.DefaultError != "" {
				err.detail = "\n  " + plain(job.DefaultError)
			}
			return r.reportEnd(job, outcomeInstalled, err)
		}
		if job.MadeDefault {
			fmt.Fprintf(r.result, "%s %s is installed, and it is the default now.\n", name, ver)
			if job.RunningOnPrevious {
				fmt.Fprintln(r.result, "The model that runs now keeps its engine until it is loaded again.")
			}
			return r.reportEnd(job, outcomeInstalled, nil)
		}
		fmt.Fprintf(r.result, "%s %s is installed.\n", name, ver)
		if job.PreviousDefaultVersion != "" {
			fmt.Fprintf(r.result, "Make it the default with spork engines default %s %s.\n", id, ver)
		}
		return r.reportEnd(job, outcomeInstalled, nil)
	case apitypes.EngineInstallCancelled:
		return r.reportEnd(job, outcomeCancelled, serveError{exit: exitFailed, code: apitypes.InstallFailureCancelled,
			message: fmt.Sprintf("The install of %s %s was cancelled.", name, ver)})
	}
	return r.reportEnd(job, outcomeFailed, failedInstallError(r.e, job))
}

// failedInstallError is the error of a job that failed: its code, the step that
// failed, its message, and the last lines of the program that failed.
func failedInstallError(e apitypes.Engine, job apitypes.EngineInstall) error {
	code := job.Code
	if code == "" {
		code = codeInstallFailed
	}
	var b strings.Builder
	if job.FailedStep != "" {
		fmt.Fprintf(&b, "\n  Step: %s", installStepLabel(job.FailedStep))
	}
	if job.Message != "" {
		fmt.Fprintf(&b, "\n  %s", plain(job.Message))
	}
	for _, line := range strings.Split(strings.TrimRight(job.Detail, "\n"), "\n") {
		if line != "" {
			fmt.Fprintf(&b, "\n  %s", plain(line))
		}
	}
	b.WriteString("\n  Spork removed what it had written.")
	return serveError{exit: exitFailed, code: plain(code),
		message: fmt.Sprintf("%s %s was not installed.", plain(engineName(e)), plain(job.Version)),
		detail:  b.String()}
}

// reportEnd writes the JSON document of the job, when the command has one, and
// returns err. The job is the last one that the command saw.
func (r *installRun) reportEnd(job apitypes.EngineInstall, outcome string, err error) error {
	if r.o.json {
		j := runningJob(job)
		if werr := writeJSON(r.stdout, installOutput{Outcome: outcome, Version: job.Version, Install: &j}); werr != nil {
			return werr
		}
	}
	return err
}

// runEnginesCancel cancels the install of an engine that runs. Without one, the
// command ends with 5 and sends no cancel.
func runEnginesCancel(ctx context.Context, api enginesAPI, engineArg string, stdout io.Writer) error {
	list, err := engineCall(ctx, api.Engines)
	if err != nil {
		return engineError(err)
	}
	e, ok := findEngine(list, engineArg)
	if !ok {
		return engineUnknown(list, engineArg)
	}
	installs, err := engineCall(ctx, func(c context.Context) ([]apitypes.EngineInstall, error) {
		return api.EngineInstalls(c, e.ID)
	})
	if err != nil {
		return engineError(err)
	}
	job, ok := runningInstall(installs)
	if !ok {
		return serveError{exit: exitNotFound, code: apitypes.CodeEngineInstallNotFound,
			message: fmt.Sprintf("No install of %s runs.", plain(engineName(e)))}
	}
	got, err := engineCall(ctx, func(c context.Context) (apitypes.EngineInstall, error) {
		return api.CancelEngineInstall(c, e.ID, job.ID)
	})
	if err != nil {
		return engineError(err)
	}
	name, ver := plain(engineName(e)), plain(got.Version)
	switch got.State {
	case apitypes.EngineInstallCancelled:
		_, err := fmt.Fprintf(stdout, "Cancelled the install of %s %s. Spork removed what it had written.\n", name, ver)
		return err
	case apitypes.EngineInstallRunning:
		_, err := fmt.Fprintf(stdout, "Spork is cancelling the install of %s %s. See it with spork engines list.\n", name, ver)
		return err
	}
	_, err = fmt.Fprintf(stdout, "The install of %s %s had already ended.\n", name, ver)
	return err
}
