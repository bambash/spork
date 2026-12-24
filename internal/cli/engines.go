package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// enginesAPI is what the engine commands ask of the daemon. *client.Client
// has these methods.
type enginesAPI interface {
	Engines(ctx context.Context) ([]apitypes.Engine, error)
	EngineReleases(ctx context.Context, engine string, refresh bool) (apitypes.EngineReleases, error)
	EngineInstalls(ctx context.Context, engine string) ([]apitypes.EngineInstall, error)
	InstallEngine(ctx context.Context, engine string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error)
	CancelEngineInstall(ctx context.Context, engine, job string) (apitypes.EngineInstall, error)
	SetDefaultEngineCopy(ctx context.Context, engine, copyID string) error
	CheckEngineCopy(ctx context.Context, engine, copyID string) (apitypes.EngineInstallation, error)
	RemoveEngineCopy(ctx context.Context, engine, copyID string) error
	Close()
}

// enginesDeps are the parts of the engine commands that tests replace.
type enginesDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (enginesAPI, error)
	// poll is the time between two looks at an install.
	poll time.Duration
	// interrupts delivers one value for each Ctrl+C until stop is called.
	interrupts func() (ch <-chan struct{}, stop func())
	// isTerminal reports whether a reader or a writer is a terminal.
	isTerminal func(f any) bool
}

// engineCallTimeout is the longest wait for one engine call. A list can probe
// a folder, a refresh asks the publisher, and a check takes up to 30 seconds.
const engineCallTimeout = 60 * time.Second

// defaultEnginesDeps returns the real dependencies.
func defaultEnginesDeps() *enginesDeps {
	return &enginesDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (enginesAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		poll:       pollInterval,
		interrupts: notifyInterrupts,
		isTerminal: func(f any) bool {
			file, ok := f.(*os.File)
			return ok && isTerminal(file)
		},
	}
}

// newEnginesCmd returns the command spork engines, with its subcommands.
func newEnginesCmd(deps *enginesDeps) *cobra.Command {
	if deps == nil {
		deps = defaultEnginesDeps()
	}
	cmd := &cobra.Command{
		Use:   "engines",
		Short: "Manage the inference engines",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newEnginesListCmd(deps))
	cmd.AddCommand(newEnginesDefaultCmd(deps))
	cmd.AddCommand(newEnginesCheckCmd(deps))
	cmd.AddCommand(newEnginesRmCmd(deps))
	cmd.AddCommand(newEnginesInstallCmd(deps))
	cmd.AddCommand(newEnginesCancelCmd(deps))
	cmd.AddCommand(newEnginesUpdateCmd(deps))
	return cmd
}

// newEnginesListCmd returns spork engines list.
func newEnginesListCmd(deps *enginesDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the engines and their copies",
		Long: "List the engines, their copies, the default copy, and a newer release that\n" +
			"Spork knows of. The list does not ask the publisher. It starts nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, err := openEngines(deps)
			if err != nil {
				return err
			}
			defer api.Close()
			return runEnginesList(commandContext(cmd), api, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the answer as one JSON document")
	return cmd
}

// openEngines reads the layout and makes the client of the daemon.
func openEngines(deps *enginesDeps) (enginesAPI, error) {
	layout, err := deps.layout()
	if err != nil {
		return nil, err
	}
	api, err := deps.api(layout)
	if err != nil {
		return nil, engineError(err)
	}
	return api, nil
}

// engineCall runs one call to the daemon with engineCallTimeout.
func engineCall[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	cctx, cancel := context.WithTimeout(ctx, engineCallTimeout)
	defer cancel()
	return call(cctx)
}

// noAnswerWords is the text of a call that ran out of its time. The other
// commands of Spork word it the same way.
func noAnswerWords() string {
	return fmt.Sprintf("the Spork daemon did not answer within %d seconds, the time limit of this command. Try again",
		int(engineCallTimeout/time.Second))
}

// engineError turns an error of an engine call into the error of the command.
// A wait that ran out says that Spork did not answer in time.
func engineError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return serveError{exit: exitNoAnswer, code: codeNoAnswer,
			message: fmt.Sprintf("The Spork daemon did not answer within %d seconds, the time limit of this command. Try again.",
				int(engineCallTimeout/time.Second))}
	}
	return apiError(err)
}

// engineView is what the list reads of one engine. releases is nil when the
// releases could not be read, and the list shows no update for the engine.
type engineView struct {
	engine   apitypes.Engine
	releases *apitypes.EngineReleases
	installs []apitypes.EngineInstall
}

// findEngine returns the engine that an argument names. The ID is tried
// first. Then the ID or the name is compared without regard to case.
func findEngine(list []apitypes.Engine, arg string) (apitypes.Engine, bool) {
	for _, e := range list {
		if e.ID == arg {
			return e, true
		}
	}
	for _, e := range list {
		if strings.EqualFold(e.ID, arg) || strings.EqualFold(e.Name, arg) {
			return e, true
		}
	}
	return apitypes.Engine{}, false
}

// runEnginesList reads the engines and writes the table, or the JSON
// document. A release or an install that cannot be read is one line on
// standard error, and the list goes on. Spork that is not running is an error.
func runEnginesList(ctx context.Context, api enginesAPI, asJSON bool, stdout, stderr io.Writer) error {
	engines, err := engineCall(ctx, api.Engines)
	if err != nil {
		return engineError(err)
	}
	views, err := readEngineViews(ctx, api, engines, stderr)
	if err != nil {
		return engineError(err)
	}
	if asJSON {
		return writeJSON(stdout, enginesDocument(views))
	}
	if err := writeEnginesTable(stdout, views); err != nil {
		return err
	}
	return writeEngineNotes(stdout, views)
}

// readEngineViews reads the releases and the installs of each engine. Neither
// read ends the command, except a daemon that is not running.
func readEngineViews(ctx context.Context, api enginesAPI, engines []apitypes.Engine, stderr io.Writer) ([]engineView, error) {
	views := make([]engineView, 0, len(engines))
	for _, e := range engines {
		v := engineView{engine: e}
		rel, err := engineCall(ctx, func(c context.Context) (apitypes.EngineReleases, error) {
			return api.EngineReleases(c, e.ID, false)
		})
		switch {
		case err == nil:
			v.releases = &rel
		case errors.Is(err, client.ErrNotRunning):
			return nil, err
		case quietRead(err):
		default:
			fmt.Fprintf(stderr, "Spork could not read the releases of %s: %s\n", plain(engineName(e)), readFailure(err))
		}
		installs, err := engineCall(ctx, func(c context.Context) ([]apitypes.EngineInstall, error) {
			return api.EngineInstalls(c, e.ID)
		})
		switch {
		case err == nil:
			v.installs = installs
		case errors.Is(err, client.ErrNotRunning):
			return nil, err
		case quietRead(err):
		default:
			fmt.Fprintf(stderr, "Spork could not read the installs of %s: %s\n", plain(engineName(e)), readFailure(err))
		}
		views = append(views, v)
	}
	return views, nil
}

// quietRead reports whether an error of a release or an install read is one
// that the list does not show: the daemon has no such service, or the engine
// has no release channel.
func quietRead(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && (ce.Code == apitypes.CodeNotAvailable || ce.Code == apitypes.CodeEngineChannelNotFound)
}

// readFailure is the text of an error of a read, with its code when it has one.
// A call that ran out of its time has the words of a command that did not get
// an answer.
func readFailure(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, client.ErrNoAnswer) {
		return noAnswerWords()
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code != "" {
		return fmt.Sprintf("%s [%s]", plain(ce.Message), plain(ce.Code))
	}
	return plain(err.Error())
}

// engineName is the name that people read, or the ID when the engine has none.
func engineName(e apitypes.Engine) string {
	if e.Name != "" {
		return e.Name
	}
	return e.ID
}

// versionText is the version of a copy, or "?" when the copy did not report one.
func versionText(version string) string {
	if version == "" {
		return "?"
	}
	return plain(version)
}

// orDash is the text of a field, or "-" when the field is empty.
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return plain(s)
}

// healthText is the state of a copy as people read it.
func healthText(health string) string {
	switch health {
	case apitypes.EngineHealthOK:
		return "can run"
	case apitypes.EngineHealthDegraded:
		return "can run, with a problem"
	case apitypes.EngineHealthBroken:
		return "cannot run"
	}
	return "?"
}

// writeEnginesTable writes one row for each copy. An engine without a copy
// that Spork knows, but that a start finds on the search path, has one row
// for it. An engine with no copy has one row that says so.
func writeEnginesTable(w io.Writer, views []engineView) error {
	tw := newTable(w)
	fmt.Fprintln(tw, "ENGINE\tVERSION\tDEFAULT\tSTATE\tSOURCE\tID\tFOLDER")
	for _, v := range views {
		e := v.engine
		name := plain(engineName(e))
		if len(e.Installations) > 0 {
			for _, in := range e.Installations {
				def, source := "-", "Spork"
				if in.Default {
					def = "yes"
				}
				if in.Adopted {
					source = "added"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					name, versionText(in.Version), def, healthText(in.Health), source, orDash(in.ID), orDash(in.Folder))
			}
			continue
		}
		switch e.State {
		case apitypes.EngineStateWorking:
			fmt.Fprintf(tw, "%s\t%s\t-\tcan run\tPath\t-\t%s\n", name, versionText(e.Version), orDash(e.Folder))
		case apitypes.EngineStateFailed:
			fmt.Fprintf(tw, "%s\t%s\t-\tcannot run\tPath\t-\t%s\n", name, versionText(e.Version), orDash(e.Folder))
		default:
			fmt.Fprintf(tw, "%s\t-\t-\tnot found\t-\t-\t-\n", name)
		}
	}
	return tw.Flush()
}

// writeEngineNotes writes the lines under the table: the problems of the
// copies, the installs that run, and what the releases say. Each group keeps
// the order of the engines.
func writeEngineNotes(w io.Writer, views []engineView) error {
	var lines []string
	for _, v := range views {
		lines = append(lines, problemLines(v)...)
	}
	for _, v := range views {
		lines = append(lines, runningLines(v)...)
	}
	for _, v := range views {
		if v.releases != nil {
			lines = append(lines, releaseLines(v.engine, *v.releases)...)
		}
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// problemLines returns one line for each problem of a copy.
func problemLines(v engineView) []string {
	name := plain(engineName(v.engine))
	var lines []string
	if len(v.engine.Installations) == 0 && v.engine.Problem != "" {
		lines = append(lines, fmt.Sprintf("%s %s: %s", name, versionText(v.engine.Version), plain(v.engine.Problem)))
	}
	for _, in := range v.engine.Installations {
		for _, p := range in.Problems {
			lines = append(lines, fmt.Sprintf("%s %s: %s", name, versionText(in.Version), plain(p.Message)))
		}
	}
	return lines
}

// runningLines returns one line for each install that runs. The line names
// the step that runs, and its percent when the step counts bytes.
func runningLines(v engineView) []string {
	var lines []string
	for _, job := range v.installs {
		if job.State != apitypes.EngineInstallRunning {
			continue
		}
		line := fmt.Sprintf("Installing %s %s", plain(engineName(v.engine)), versionText(job.Version))
		for _, step := range job.Steps {
			if step.State != apitypes.EngineStepRunning {
				continue
			}
			line += ": " + installStepLabel(step.Name)
			if step.TotalBytes > 0 {
				line += fmt.Sprintf(" %d%%", step.DoneBytes*100/step.TotalBytes)
			}
			break
		}
		lines = append(lines, line)
	}
	return lines
}

// installStepLabels are the names that the workbench shows for the steps of an
// install. The words are the English strings of the workbench.
var installStepLabels = map[string]string{
	apitypes.EngineInstallStepRelease:     "Read and verify the release",
	apitypes.EngineInstallStepPreflight:   "Check the disk and the driver",
	apitypes.EngineInstallStepDownload:    "Download the archive",
	apitypes.EngineInstallStepUnpack:      "Unpack and check the files",
	apitypes.EngineInstallStepLibraries:   "Get the NVIDIA libraries",
	apitypes.EngineInstallStepUV:          "Get the Python tool",
	apitypes.EngineInstallStepPlace:       "Move the copy to its folder",
	apitypes.EngineInstallStepEnvironment: "Make the Python environment",
	apitypes.EngineInstallStepDoctor:      "Run the engine's own check",
	apitypes.EngineInstallStepRegister:    "Add the copy to Spork",
	apitypes.EngineInstallStepMakeDefault: "Make it the default",
}

// installStepLabel returns the words of a step of an install.
func installStepLabel(name string) string {
	if label, ok := installStepLabels[name]; ok {
		return label
	}
	return "Another step"
}

// releaseOf returns the release with the version, or nil when the list has none.
func releaseOf(rel apitypes.EngineReleases, version string) *apitypes.EngineRelease {
	if version == "" {
		return nil
	}
	for i := range rel.Releases {
		if rel.Releases[i].Version == version {
			return &rel.Releases[i]
		}
	}
	return nil
}

// releaseLines returns the lines that say what the releases of an engine hold
// for the person: a newer release, a release that can be installed as the
// first copy, the time of the last check, and the error of the last check.
func releaseLines(e apitypes.Engine, rel apitypes.EngineReleases) []string {
	name := plain(engineName(e))
	var lines []string
	latest := releaseOf(rel, rel.Latest)
	switch {
	case latest != nil && latest.Newer:
		lines = append(lines, fmt.Sprintf("%s %s is available. The default copy is %s. Install it with spork engines update %s.",
			name, plain(rel.Latest), versionText(rel.DefaultVersion), plain(e.ID)))
	case latest != nil && !latest.Installed && rel.DefaultVersion == "":
		lines = append(lines, fmt.Sprintf("%s %s can be installed.", name, plain(rel.Latest)))
	}
	if rel.CheckedAt == nil {
		lines = append(lines, fmt.Sprintf("Spork has not checked the releases of %s yet.", name))
	}
	if rel.CheckError != "" {
		lines = append(lines, plain(rel.CheckError))
	}
	return lines
}

// enginesOutput is the JSON document of spork engines list.
type enginesOutput struct {
	// Engines is the list of GET /api/v1/engines, as the daemon sent it.
	Engines []apitypes.Engine `json:"engines"`
	// Updates holds what the daemon knows of the releases of each engine that it can install.
	Updates []engineUpdate `json:"updates"`
	// Installs holds the installs that run now, as the daemon sent them.
	Installs []apitypes.EngineInstall `json:"installs"`
}

// engineUpdate is what the daemon knows of the releases of one engine. It is
// a shape of the command: the notes of the releases are left out.
type engineUpdate struct {
	Engine         string     `json:"engine"`
	DefaultVersion string     `json:"default_version"`
	Latest         string     `json:"latest"`
	Newer          bool       `json:"newer"`
	Repository     string     `json:"repository"`
	Trust          string     `json:"trust"`
	CheckedAt      *time.Time `json:"checked_at"`
}

// enginesDocument returns the JSON document of the views. No list in it is null.
func enginesDocument(views []engineView) enginesOutput {
	out := enginesOutput{
		Engines:  make([]apitypes.Engine, 0, len(views)),
		Updates:  []engineUpdate{},
		Installs: []apitypes.EngineInstall{},
	}
	for _, v := range views {
		e := v.engine
		if e.Formats == nil {
			e.Formats = []string{}
		}
		if e.Installations == nil {
			e.Installations = []apitypes.EngineInstallation{}
		}
		for i := range e.Installations {
			if e.Installations[i].Problems == nil {
				e.Installations[i].Problems = []apitypes.EngineProblem{}
			}
		}
		out.Engines = append(out.Engines, e)
		if v.releases != nil {
			out.Updates = append(out.Updates, updateOf(e.ID, *v.releases))
		}
		for _, job := range v.installs {
			if job.State == apitypes.EngineInstallRunning {
				out.Installs = append(out.Installs, runningJob(job))
			}
		}
	}
	return out
}

// runningJob returns the install job with its lists set to empty lists, so
// that the document holds no null.
func runningJob(job apitypes.EngineInstall) apitypes.EngineInstall {
	if job.Steps == nil {
		job.Steps = []apitypes.EngineInstallStep{}
	}
	if job.LogTail == nil {
		job.LogTail = []string{}
	}
	if job.Warnings == nil {
		job.Warnings = []string{}
	}
	return job
}

// updateOf returns the update shape of the releases of an engine.
func updateOf(engine string, rel apitypes.EngineReleases) engineUpdate {
	latest := releaseOf(rel, rel.Latest)
	return engineUpdate{
		Engine:         engine,
		DefaultVersion: rel.DefaultVersion,
		Latest:         rel.Latest,
		Newer:          latest != nil && latest.Newer,
		Repository:     rel.Repository,
		Trust:          rel.Trust,
		CheckedAt:      rel.CheckedAt,
	}
}

// completeEngines returns the ValidArgsFunction for the first argument of a
// command that takes an ENGINE. It offers the engine IDs. It offers nothing
// when a read fails, and it never starts the daemon.
func completeEngines(deps *enginesDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) > 0 {
			return nil, directive
		}
		engines, ok := completionEngines(commandContext(cmd), deps)
		if !ok {
			return nil, directive
		}
		var entries []string
		for _, e := range engines {
			if entry, ok := completionEntry(modelRef{ID: e.ID, Name: e.Name}); ok {
				entries = append(entries, entry)
			}
		}
		return entries, directive
	}
}

// completeCopies returns the ValidArgsFunction for the second argument of a
// command that takes an ENGINE and a VERSION. It offers the version of each
// copy of the engine. A version that two copies share is offered as the ID of
// each of them. It never refreshes anything.
func completeCopies(deps *enginesDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) != 1 {
			return nil, directive
		}
		engines, ok := completionEngines(commandContext(cmd), deps)
		if !ok {
			return nil, directive
		}
		e, ok := findEngine(engines, args[0])
		if !ok {
			return nil, directive
		}
		shared := map[string]int{}
		for _, in := range e.Installations {
			if in.Version != "" {
				shared[in.Version]++
			}
		}
		var entries []string
		for _, in := range e.Installations {
			ref := modelRef{ID: in.Version}
			if in.Version == "" || shared[in.Version] > 1 {
				ref = modelRef{ID: in.ID, Name: versionText(in.Version)}
			}
			if entry, ok := completionEntry(ref); ok {
				entries = append(entries, entry)
			}
		}
		return entries, directive
	}
}

// completionEngines returns the engines of the daemon for a completion. It
// returns false when any step fails: no daemon, no token, or a late answer.
func completionEngines(ctx context.Context, deps *enginesDeps) ([]apitypes.Engine, bool) {
	layout, err := deps.layout()
	if err != nil {
		return nil, false
	}
	api, err := deps.api(layout)
	if err != nil {
		return nil, false
	}
	defer api.Close()
	cctx, cancel := context.WithTimeout(ctx, completeLimit)
	defer cancel()
	engines, err := api.Engines(cctx)
	if err != nil {
		return nil, false
	}
	return engines, true
}
