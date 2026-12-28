package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/modelname"
)

// Exit codes of the commands that serve models. The codes 2, 3, 4, and 130
// keep the meaning they have in the other commands.
const (
	// exitNotFound: no model fits the name, or more than one does.
	exitNotFound = 5
	// exitRefused: the daemon refused the request.
	exitRefused = 6
	// exitFailed: a load or an unload failed, or ended without an answer.
	exitFailed = 7
)

// The stable codes of the errors of these commands. The daemon's own codes
// are in apitypes.
const (
	codeNoAnswer      = "no_answer"
	codePinFailed     = "pin_failed"
	codeLoadMissing   = "load_missing"
	codeLoadTimeout   = "load_timeout"
	codeLoadStopped   = "load_stopped"
	codeLoadFailed    = "load_failed"
	codeUnloadTimeout = "unload_timeout"
	codeUnloadFailed  = "unload_failed"
	codeInterrupted   = "interrupted"
	codeNoInstance    = "no_instance"
)

const (
	// pollInterval is the time between two looks at the fleet while a
	// command waits. Tests set a shorter one.
	pollInterval = 500 * time.Millisecond
	// pollCallTimeout is the longest wait for one look at the fleet.
	pollCallTimeout = 10 * time.Second
	// instanceMissingLimit is the number of looks in a row without the instance
	// before a load counts as lost.
	instanceMissingLimit = 5
	// quietLimit is the time without a change, beyond the time that the
	// engine allows for its load, before a wait gives up.
	quietLimit = 2 * time.Minute
	// unloadLimit is the longest wait for an instance to stop.
	unloadLimit = 2 * time.Minute
	// listLimit is the most candidates that a refusal of a model name lists.
	listLimit = 10
	// logPollInterval is the time between two reads of the log in spork logs -f.
	// Tests set a shorter one.
	logPollInterval = time.Second
)

// serveError is a message for the user with its exit code and its stable
// code. detail follows the code, on lines of its own.
type serveError struct {
	exit          int
	code, message string
	detail        string
}

// Error returns the message, the code in brackets, and the detail.
func (e serveError) Error() string { return e.message + " [" + e.code + "]" + e.detail }

// ExitCode returns the exit code of the error.
func (e serveError) ExitCode() int { return e.exit }

// fleetAPI is what the serve commands ask of the daemon. *client.Client has
// these methods.
type fleetAPI interface {
	Models(ctx context.Context) ([]apitypes.Model, error)
	Fleet(ctx context.Context) ([]apitypes.Instance, error)
	StartInstance(ctx context.Context, req apitypes.StartInstanceRequest) (apitypes.Instance, error)
	StopInstance(ctx context.Context, id string) (apitypes.Instance, error)
	CancelLoad(ctx context.Context, id string) (apitypes.Instance, error)
	FleetPolicy(ctx context.Context) (apitypes.FleetPolicy, error)
	SetFleetPolicy(ctx context.Context, p apitypes.FleetPolicy) (apitypes.FleetPolicy, error)
	InstanceLog(ctx context.Context, id string, lines int) ([]string, error)
	ModelSettings(ctx context.Context, model string) (apitypes.ModelSettingsResponse, error)
	Events(ctx context.Context, topics []string, each func(client.Event)) error
	Close()
}

// serveDeps are the parts of the serve commands that tests replace.
type serveDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (fleetAPI, error)
	now    func() time.Time
	// open turns the control codes of an output on for a live view.
	open func(io.Writer) (liveTerminal, error)
	// ticks delivers one value each second to a live view until stop is called.
	ticks func() (ch <-chan time.Time, stop func())
	// poll is the time between two looks at the fleet.
	poll time.Duration
	// logEvery is the time between two reads of the log in spork logs -f.
	logEvery time.Duration
	// interrupts delivers one value for each Ctrl+C until stop is called.
	interrupts func() (ch <-chan struct{}, stop func())
	// isTerminal reports whether a reader or a writer is a terminal.
	isTerminal func(f any) bool
	// completeWait is the longest wait for the daemon while a shell completes
	// a model name. Zero means completeLimit.
	completeWait time.Duration
	// interruptRead is the longest wait for the read of a load after a Ctrl+C.
	// Zero means interruptReadLimit.
	interruptRead time.Duration
}

// interruptReadLimit is the longest wait for the read of a load after a Ctrl+C.
// It is short, because the person asked the command to end.
const interruptReadLimit = 2 * time.Second

// defaultServeDeps returns the real dependencies.
func defaultServeDeps() *serveDeps {
	return &serveDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (fleetAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		now:  time.Now,
		open: openLiveTerminal,
		ticks: func() (<-chan time.Time, func()) {
			t := time.NewTicker(time.Second)
			return t.C, t.Stop
		},
		poll:         pollInterval,
		logEvery:     logPollInterval,
		completeWait: completeLimit,
		interrupts:   notifyInterrupts,
		isTerminal: func(f any) bool {
			file, ok := f.(*os.File)
			return ok && isTerminal(file)
		},
	}
}

// notifyInterrupts sends one value on the channel for each Ctrl+C. The stop
// function gives the interrupt back to the system.
func notifyInterrupts() (<-chan struct{}, func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	done := make(chan struct{})
	out := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-sig:
				select {
				case out <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()
	return out, func() {
		signal.Stop(sig)
		close(done)
	}
}

// psEntry is one instance as the JSON of the serve commands shows it. It is
// the CLI's own shape, so a new field of apitypes.Instance does not change it.
type psEntry struct {
	Instance   string `json:"instance"`
	Model      string `json:"model"`
	ModelName  string `json:"model_name"`
	ServedName string `json:"served_name"`
	// Recipe is the recipe that the model was loaded with, or null.
	Recipe    *string    `json:"recipe"`
	Engine    string     `json:"engine"`
	State     string     `json:"state"`
	Progress  *float64   `json:"progress"` // 0 to 1, or null
	Port      int        `json:"port"`
	StartedAt time.Time  `json:"started_at"`
	ReadyAt   *time.Time `json:"ready_at"` // null until ready
	Pinned    bool       `json:"pinned"`
	InFlight  int        `json:"in_flight"`
	Failure   *psFailure `json:"failure"` // null unless the instance failed
	// ReplacedUnload is how far the unload of the model that this load
	// replaces is: not_started, started, or done. It is left out for a load
	// that replaces none.
	ReplacedUnload string `json:"replaced_unload,omitempty"`
	// Detail is why a model that had loaded is starting again. It is left out
	// for any other instance.
	Detail string `json:"detail,omitempty"`
	// StopUnconfirmed says that Spork cannot confirm that the engine ended. It
	// is left out for any other instance.
	StopUnconfirmed *apitypes.InstanceStopUnconfirmed `json:"stop_unconfirmed,omitempty"`
}

// psFailure is why an instance failed, with the advice of the daemon.
type psFailure struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Cause    string `json:"cause"`
	NextStep string `json:"next_step"`
	Action   string `json:"action"`
}

// entryOf returns the JSON shape of an instance.
func entryOf(in apitypes.Instance, pinned bool) psEntry {
	e := psEntry{
		Instance:   in.ID,
		Model:      in.Model,
		ModelName:  in.ModelName,
		ServedName: in.ServedName,
		Recipe:     optString(in.Recipe),
		Engine:     in.EngineName,
		State:      string(in.State),
		Progress:   in.Progress,
		Port:       in.Port,
		StartedAt:  in.StartedAt,
		ReadyAt:    in.ReadyAt,
		Pinned:     pinned,
		InFlight:   in.InFlight,
	}
	if in.Replaces != nil {
		e.ReplacedUnload = string(in.Replaces.Unload)
	}
	e.StopUnconfirmed = in.StopUnconfirmed
	if heldReason(in) != "" {
		e.Detail = in.Detail
	}
	if f := in.Failure; f != nil {
		e.Failure = &psFailure{Code: f.Code, Message: f.Message}
		if a := f.Advice; a != nil {
			e.Failure.Cause, e.Failure.NextStep, e.Failure.Action = a.Cause, a.NextStep, a.Action
		}
	}
	return e
}

// modelArgNames and modelArgHelp say which names a MODEL takes. Every command
// that takes a MODEL of the library shows one of them.
const (
	modelArgNames = "MODEL is the model ID, the served name, the short name, or the display name of\na model"
	modelArgHelp  = modelArgNames + ", or the start of the ID or of the display name when only one\nmodel fits."
)

// modelRef is a model that a command can name: its ID, the name that people
// read, the name that an engine serves it under, and the short name that the
// owner set. Draft marks a draft model of the library, which runs only beside
// another model. Loaded says that spork ps lists the model without --all.
type modelRef struct {
	ID, Name, ServedName, Alias string
	Draft, Loaded               bool
}

// modelRefs returns the models that a command can name: the models of the
// library, and the models of the instances that spork ps lists. A file of an
// unknown type is left out: no command can load it. Only the kind draft marks
// a draft: an empty kind, from an older daemon, is a model. A draft with an
// instance counts as any other model, so that unload can name it.
func modelRefs(models []apitypes.Model, fleet []apitypes.Instance) []modelRef {
	refs := make([]modelRef, 0, len(models))
	index := map[string]int{}
	for _, m := range models {
		if m.Kind == apitypes.ModelKindOther {
			continue
		}
		index[m.ID] = len(refs)
		refs = append(refs, modelRef{ID: m.ID, Name: m.Name, ServedName: m.ServedName, Alias: m.Alias,
			Draft: m.Kind == apitypes.ModelKindDraft})
	}
	for _, in := range fleet {
		if !unloadable(in) {
			continue
		}
		i, ok := index[in.Model]
		if !ok {
			i = len(refs)
			index[in.Model] = i
			refs = append(refs, modelRef{ID: in.Model, Name: displayName(in)})
		}
		refs[i].Loaded, refs[i].Draft = true, false
		if in.ServedName != "" {
			refs[i].ServedName = in.ServedName
		}
	}
	return refs
}

// matchModel finds the model that arg names. The first step with a match wins.
// A step with two or more matches ends the search as ambiguous, except that
// one loaded model wins a served name that two models share (see loadedOwner).
//
// The steps are: the model ID; the served name or the short name, by the rule
// of internal/modelname; the name equals arg without regard to case; the ID or
// the name starts with arg without regard to case. The rule of D1698 gives
// this order.
//
// A draft counts only by its exact ID, so it never makes a name ambiguous and
// is never picked by a name or a prefix. Its exact ID reaches the daemon, which
// refuses it with its own code.
func matchModel(cands []modelRef, arg string) (modelRef, error) {
	entries := make([]modelname.Entry, len(cands))
	for i, c := range cands {
		entries[i] = modelname.Entry{ID: c.ID, Served: c.ServedName, Alias: c.Alias, Draft: c.Draft}
	}
	var exact []modelRef
	for _, i := range modelname.Resolve(entries, arg) {
		// Resolve also gives a draft by its served name. Here a draft counts
		// only by its ID.
		if cands[i].Draft && cands[i].ID != arg {
			continue
		}
		exact = append(exact, cands[i])
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		if ref, ok := loadedOwner(exact, arg); ok {
			return ref, nil
		}
		return modelRef{}, sharedName(arg, exact)
	}
	lower := strings.ToLower(arg)
	steps := []func(modelRef) bool{
		func(m modelRef) bool { return !m.Draft && strings.EqualFold(m.Name, arg) },
		func(m modelRef) bool {
			return !m.Draft && (strings.HasPrefix(strings.ToLower(m.ID), lower) || strings.HasPrefix(strings.ToLower(m.Name), lower))
		},
	}
	for _, step := range steps {
		var hits []modelRef
		for _, c := range cands {
			if step(c) {
				hits = append(hits, c)
			}
		}
		switch len(hits) {
		case 0:
			continue
		case 1:
			return hits[0], nil
		default:
			return modelRef{}, ambiguousModel(arg, hits)
		}
	}
	return modelRef{}, unknownModel(arg, servable(cands))
}

// servable returns the candidates that are not drafts, in their order. The
// refusal of an unknown name lists only models that a load can take.
func servable(cands []modelRef) []modelRef {
	var out []modelRef
	for _, c := range cands {
		if !c.Draft {
			out = append(out, c)
		}
	}
	return out
}

// unknownModel is the refusal for a name that fits no model. It lists up to
// listLimit candidates.
func unknownModel(arg string, cands []modelRef) error {
	return serveError{exit: exitNotFound, code: apitypes.CodeModelNotFound,
		message: fmt.Sprintf("Spork knows no model %q.", arg),
		detail:  listModels(cands)}
}

// ambiguousModel is the refusal for a name that fits more than one model.
func ambiguousModel(arg string, hits []modelRef) error {
	return serveError{exit: exitNotFound, code: codeModelAmbiguous,
		message: fmt.Sprintf("%q fits %d models. Pass more of the ID.", arg, len(hits)),
		detail:  listModels(hits)}
}

// loadedOwner returns the one loaded model whose served name is name, among
// the models that have the name. It returns false when another of them has the
// name as its short name, or when no model or more than one is loaded (D1698).
func loadedOwner(hits []modelRef, name string) (modelRef, bool) {
	var owner modelRef
	n := 0
	for _, h := range hits {
		switch {
		case h.Loaded && h.ServedName == name:
			owner = h
			n++
		case h.Alias == name:
			return modelRef{}, false
		}
	}
	return owner, n == 1
}

// sharedName is the refusal for a served name or a short name that two or more
// models have.
func sharedName(arg string, hits []modelRef) error {
	return serveError{exit: exitNotFound, code: codeModelAmbiguous,
		message: fmt.Sprintf("%q is a name of %d models. Pass the ID of one of them.", arg, len(hits)),
		detail:  listModels(hits)}
}

// matchLibrary runs match on the models of the library. When the name fits no
// model or more than one, it reads the instances once and runs match again: a
// loaded model can own a shared name. The first refusal stays when the
// instances cannot be read or none is listed, so a command that matches by the
// library makes no extra call.
func matchLibrary(ctx context.Context, models []apitypes.Model,
	readFleet func(context.Context) ([]apitypes.Instance, error), match func([]modelRef) error) error {
	err := match(modelRefs(models, nil))
	var se serveError
	if !errors.As(err, &se) || se.exit != exitNotFound {
		return err
	}
	fleet, ferr := bounded(ctx, readFleet)
	if ferr != nil || len(fleet) == 0 {
		return err
	}
	return match(modelRefs(models, fleet))
}

// apiError turns an error of a call to the daemon into the error of the
// command, with its exit code and its stable code.
func apiError(err error) error {
	if errors.Is(err, client.ErrNotRunning) {
		return serveError{exit: exitNotRunning, code: codeNotRunning,
			message: "Spork is not running. Start it with spork start, then run this command again."}
	}
	if errors.Is(err, client.ErrNoAnswer) {
		return serveError{exit: exitNoAnswer, code: codeNoAnswer, message: noAnswerError(err).Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return lateError(serveCallTimeout)
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code != "" {
		return refusal(ce)
	}
	return fmt.Errorf("talk to Spork: %w", err)
}

// commandContext returns the context of a command, or a background context
// when the command has none.
func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

// usageArgs checks the number of arguments of a serve command. A wrong
// number is a wrong use, with exit code 2.
func usageArgs(lo, hi int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < lo || len(args) > hi {
			return usageError{fmt.Errorf("%s takes %s", cmd.CommandPath(), argsText(lo, hi))}
		}
		for _, a := range args {
			if strings.TrimSpace(a) == "" {
				return usageError{fmt.Errorf("%s: a MODEL is empty", cmd.CommandPath())}
			}
		}
		return nil
	}
}

// argsText describes how many arguments a command takes.
func argsText(lo, hi int) string {
	switch {
	case lo == 1 && hi == 1:
		return "one MODEL"
	case lo == hi:
		return "no arguments"
	default:
		return "MODEL or --all"
	}
}

// findActive returns the instance of the model that is ready, or else the
// one that is starting or loading. A stopped or a failed instance is not
// loaded.
func findActive(fleet []apitypes.Instance, model string) (apitypes.Instance, bool) {
	var found apitypes.Instance
	ok := false
	for _, in := range fleet {
		if in.Model != model {
			continue
		}
		if in.State == apitypes.InstanceReady {
			return in, true
		}
		// A queued load is a load that waits, so a second load of the model
		// attaches to it.
		if !ok && (in.State == apitypes.InstanceQueued || in.State == apitypes.InstanceStarting || in.State == apitypes.InstanceLoading) {
			found, ok = in, true
		}
	}
	return found, ok
}

// findLoad returns the instance that a load of the model with the recipe
// attaches to. A load with no recipe takes the model as it is loaded. A load
// with one takes only an instance with that recipe (D1606). So a queued swap
// to the recipe is found while the model is still loaded with other settings.
func findLoad(fleet []apitypes.Instance, model, recipe string) (apitypes.Instance, bool) {
	if recipe == "" {
		return findActive(fleet, model)
	}
	var same []apitypes.Instance
	for _, in := range fleet {
		if in.Recipe == recipe {
			same = append(same, in)
		}
	}
	return findActive(same, model)
}

// isEnded reports whether an instance has ended.
func isEnded(in apitypes.Instance) bool {
	return in.State == apitypes.InstanceStopped || in.State == apitypes.InstanceFailed
}

// stopUnconfirmed reports whether Spork cannot confirm that the engine of the
// instance ended.
func stopUnconfirmed(in apitypes.Instance) bool { return in.StopUnconfirmed != nil }

// unloadable reports whether spork unload can name the instance: it has not
// ended, or Spork cannot confirm that it ended.
func unloadable(in apitypes.Instance) bool { return !isEnded(in) || stopUnconfirmed(in) }

// progressWriter shows one line of progress. On a terminal it rewrites the
// line. Elsewhere it writes a line for each change.
type progressWriter struct {
	w        io.Writer
	terminal bool
	last     string
	width    int
	drawn    bool
}

// show shows the line. Nothing is written when the line did not change.
func (p *progressWriter) show(line string) {
	if line == p.last {
		return
	}
	p.last = line
	if !p.terminal {
		fmt.Fprintln(p.w, line)
		return
	}
	n := utf8.RuneCountInString(line)
	pad := max(p.width-n, 0)
	fmt.Fprint(p.w, "\r"+line+strings.Repeat(" ", pad))
	p.width = n
	p.drawn = true
}

// clear removes the progress line of a terminal, so that a result starts on
// a line of its own.
func (p *progressWriter) clear() {
	if p.terminal && p.drawn {
		fmt.Fprint(p.w, "\r"+strings.Repeat(" ", p.width)+"\r")
		p.drawn = false
		p.width = 0
		p.last = ""
	}
}

// progressLine is the line of progress for an instance that loads. fleet is
// the list that the look at the daemon gave, so the line can count the
// replies of a model that a queued load waits for.
func progressLine(in apitypes.Instance, fleet []apitypes.Instance) string {
	if reason := heldReason(in); reason != "" {
		return "Waiting for " + displayName(in) + ": " + reason
	}
	if in.Replaces != nil {
		switch {
		case in.State == apitypes.InstanceQueued:
			return queuedLine(in, fleet)
		case in.Replaces.Unload == apitypes.ReplaceUnloadStarted:
			return "Unloading " + plain(in.Replaces.ModelName)
		}
	}
	var parts []string
	if in.Progress != nil {
		parts = append(parts, fmt.Sprintf("%d%%", int(math.Round(*in.Progress*100))))
	}
	if in.Detail != "" {
		parts = append(parts, plain(in.Detail))
	}
	line := "Loading " + displayName(in)
	if len(parts) > 0 {
		line += ": " + strings.Join(parts, " ")
	}
	return line
}

// heldReason is why a model that had loaded is starting again: the text of
// the daemon for an engine whose key file it cannot read. It is empty for any
// other instance. The detail of a normal load comes from the engine, and the
// detail of a failed one from the engine log, so neither is printed here.
func heldReason(in apitypes.Instance) string {
	if in.State != apitypes.InstanceStarting || in.ReadyAt == nil {
		return ""
	}
	return plain(in.Detail)
}

// notReadyYet is the error of a wait that ended for such a model. lead is its
// first sentence.
func notReadyYet(in apitypes.Instance, lead string, exit int, code string) error {
	return serveError{exit: exit, code: code, message: lead,
		detail: fmt.Sprintf("\n  %s\n  Check it with spork ps, or unload it with spork unload %s.", heldReason(in), plain(in.Model))}
}

// writeHeld prints the reason of each model that had loaded and waits for its
// key file: one line for each, with the name of the model.
func writeHeld(w io.Writer, rows []apitypes.Instance) error {
	for _, in := range rows {
		reason := heldReason(in)
		if reason == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", displayName(in), reason); err != nil {
			return err
		}
	}
	return nil
}

// loadTimeout is the error of a wait that ran out of time.
func loadTimeout(last apitypes.Instance) error {
	if heldReason(last) != "" {
		return notReadyYet(last, "The wait ended, and "+displayName(last)+" is not ready yet.", exitFailed, codeLoadTimeout)
	}
	return serveError{exit: exitFailed, code: codeLoadTimeout,
		message: fmt.Sprintf("%s did not finish loading in time. See spork ps.", displayName(last))}
}

// queuedLine is the line of progress for a queued load. It counts the requests
// that the replaced model still answers.
func queuedLine(in apitypes.Instance, fleet []apitypes.Instance) string {
	name := plain(in.Replaces.ModelName)
	replies := 0
	for _, other := range fleet {
		if other.ID == in.Replaces.Instance {
			replies = other.InFlight
		}
	}
	switch replies {
	case 0:
		return "Waiting to unload " + name
	case 1:
		return "Waiting for 1 reply of " + name + " to end"
	default:
		return fmt.Sprintf("Waiting for %d replies of %s to end", replies, name)
	}
}

// instanceByID finds the instance with the ID.
func instanceByID(fleet []apitypes.Instance, id string) (apitypes.Instance, bool) {
	for _, in := range fleet {
		if in.ID == id {
			return in, true
		}
	}
	return apitypes.Instance{}, false
}

// newLoadCmd builds spork load.
func newLoadCmd(deps *serveDeps) *cobra.Command {
	if deps == nil {
		deps = defaultServeDeps()
	}
	var o loadOptions
	cmd := &cobra.Command{
		Use:   "load MODEL",
		Short: "Load a model and wait until Spork serves it",
		Long: "Load a model. " + modelArgHelp + " To load it with a recipe, pass --recipe NAME or MODEL:NAME.\n" +
			"A draft model for speculative decoding fits only\n" +
			"by its ID, and Spork refuses to load it alone. The command waits until the model is\n" +
			"ready, and shows the progress on standard error. Spork loads one model at a\n" +
			"time: pass --replace to unload the loaded model first, after its replies end.\n\n" +
			"Ctrl+C ends the wait only, and Spork goes on loading the model. The one exception: " +
			"Ctrl+C during the wait of a load that this command sent with --replace cancels that " +
			"load, before Spork unloads the loaded model. After Spork has begun to unload the " +
			"loaded model, Ctrl+C cancels nothing, and Spork goes on loading the new model. " +
			"When the load had already failed or stopped, the command says how it ended, and it exits with 7.",
		Args:              usageArgs(1, 1),
		ValidArgsFunction: completeModels(deps, libraryRefs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("recipe") && o.recipe == "" {
				return usageError{errors.New("--recipe needs a name")}
			}
			if o.replacePinned && !o.replace {
				return usageError{errors.New("--replace-pinned needs --replace")}
			}
			return runLoad(commandContext(cmd), deps, args[0], o, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&o.pin, "pin", false, "pin the model, so that Spork does not unload it by itself")
	cmd.Flags().BoolVar(&o.noWait, "no-wait", false, "start the load and return at once")
	cmd.Flags().BoolVar(&o.json, "json", false, "print the instance as JSON")
	cmd.Flags().BoolVar(&o.ignoreUnsupported, "ignore-unsupported", false, "load the model also when the engine does not know its architecture")
	cmd.Flags().BoolVar(&o.replace, "replace", false, "unload the loaded model first, after its replies end")
	cmd.Flags().BoolVar(&o.replacePinned, "replace-pinned", false, "as --replace, also when the loaded model is pinned")
	cmd.Flags().StringVar(&o.recipe, "recipe", "", "load the model with this recipe of it")
	_ = cmd.RegisterFlagCompletionFunc("recipe", completeRecipes(deps, 0))
	o.offerReplace = true
	return cmd
}

// loadOptions are the flags of spork load.
type loadOptions struct {
	pin, noWait, json bool
	// ignoreUnsupported starts the model also when the engine copy does not
	// know its architecture.
	ignoreUnsupported bool
	// replace asks for the replacement of the loaded model, and replacePinned
	// also allows it for a pinned model.
	replace, replacePinned bool
	// offerReplace is set by newLoadCmd only. The refusals then name the flag
	// --replace, which spork run does not have.
	offerReplace bool
	// recipe is the name of the recipe that the load uses, or empty.
	recipe string
}

// newUnloadCmd builds spork unload.
func newUnloadCmd(deps *serveDeps) *cobra.Command {
	if deps == nil {
		deps = defaultServeDeps()
	}
	var all, noWait, asJSON bool
	cmd := &cobra.Command{
		Use:   "unload [MODEL] [--all]",
		Short: "Unload a model, or every loaded model",
		Long: "Unload a model. " + modelArgHelp + "\n" +
			"Pass --all to unload every loaded model.\n\n" +
			"The command waits until the model has stopped. Ctrl+C ends the wait, and the\n" +
			"unload goes on.",
		Args:              usageArgs(0, 1),
		ValidArgsFunction: completeModels(deps, unloadRefs()),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return usageError{errors.New("unload takes a MODEL or --all, and not both")}
			}
			var arg string
			if len(args) == 1 {
				arg = args[0]
			}
			return runUnload(commandContext(cmd), deps, arg, all, noWait, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "unload every loaded model")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "ask for the unload and return at once")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the unloaded instances as JSON")
	return cmd
}

// unloadRefs lists the models that spork unload can name: the instances that
// have not ended, and those whose end Spork cannot confirm. It is the list of
// instanceRefs with the rule of unloadable.
func unloadRefs() refLister {
	return func(ctx context.Context, api fleetAPI) ([]modelRef, error) {
		fleet, err := api.Fleet(ctx)
		if err != nil {
			return nil, err
		}
		var refs []modelRef
		for _, in := range fleet {
			if !unloadable(in) {
				continue
			}
			refs = append(refs, modelRef{ID: in.Model, Name: displayName(in), ServedName: in.ServedName})
		}
		return refs, nil
	}
}

// loadedTarget is the model that an unload names.
type loadedTarget struct {
	id, name string
}

// newPsCmd builds spork ps.
func newPsCmd(deps *serveDeps) *cobra.Command {
	if deps == nil {
		deps = defaultServeDeps()
	}
	var all, asJSON, watch bool
	cmd := &cobra.Command{
		Use:   "ps",
		Short: "List the loaded models and their state",
		Long: "List the instances of the models that Spork runs: the model, its state, how long\n" +
			"it has been up, and whether it is pinned. --all adds the instances that ended.\n" +
			"A RECIPE column shows when a model was loaded with a recipe.\n\n" +
			"--watch keeps the list on the screen and updates it until Ctrl+C. It needs a terminal.",
		Args: usageArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if watch && asJSON {
				return usageError{errors.New("ps takes --watch or --json, and not both")}
			}
			if watch && !deps.isTerminal(cmd.OutOrStdout()) {
				return usageError{errors.New("ps --watch needs a terminal. Run spork ps to print the list once")}
			}
			if watch {
				return runPsWatch(commandContext(cmd), deps, all, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			return runPs(commandContext(cmd), deps, all, asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "also list the instances that ended")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the instances as JSON")
	cmd.Flags().BoolVar(&watch, "watch", false, "keep the list on the screen and update it until Ctrl+C")
	return cmd
}

// upText is the time since the instance became ready, such as 45s, 12m, or
// 3h05m. It is "-" before the instance is ready.
func upText(in apitypes.Instance, now time.Time) string {
	if in.ReadyAt == nil {
		return "-"
	}
	d := max(now.Sub(*in.ReadyAt), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	default:
		h := int(d / time.Hour)
		m := int(d%time.Hour) / int(time.Minute)
		return fmt.Sprintf("%dh%02dm", h, m)
	}
}

// displayName is the name that people read for an instance's model.
func displayName(in apitypes.Instance) string {
	if in.ModelName != "" {
		return plain(in.ModelName)
	}
	return plain(in.Model)
}

// listModels writes the candidates, one on each line, up to listLimit.
func listModels(cands []modelRef) string {
	var b strings.Builder
	for i, c := range cands {
		if i == listLimit {
			fmt.Fprintf(&b, "\n  and %d more", len(cands)-listLimit)
			break
		}
		fmt.Fprintf(&b, "\n  %s  %s", plain(c.ID), plain(c.Name))
	}
	return b.String()
}

// refusal turns an error answer of the daemon into the error of the command.
// The advice of the daemon, when it has one, follows on lines of its own.
func refusal(ce *client.Error) error {
	message := plain(ce.Message)
	if ce.Code == apitypes.CodeModelNotFound {
		return serveError{exit: exitNotFound, code: ce.Code, message: message}
	}
	if ce.Status >= 500 && ce.Code != apitypes.CodeNoFreePort {
		return serveError{exit: ExitError, code: plain(ce.Code), message: message}
	}
	detail := ""
	if a, ok := adviceOf(ce.Detail); ok {
		detail = fmt.Sprintf("\n  Cause: %s\n  Next step: %s", a.Cause, a.NextStep)
	}
	return serveError{exit: exitRefused, code: plain(ce.Code), message: message, detail: detail}
}

// adviceOf reads the advice of a refusal from its detail. The texts are made
// safe for a terminal.
func adviceOf(detail map[string]any) (apitypes.FailureAdvice, bool) {
	raw, ok := detail["advice"]
	if !ok || raw == nil {
		return apitypes.FailureAdvice{}, false
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return apitypes.FailureAdvice{}, false
	}
	var a apitypes.FailureAdvice
	if err := json.Unmarshal(data, &a); err != nil {
		return apitypes.FailureAdvice{}, false
	}
	a.Cause = plain(a.Cause)
	a.NextStep = plain(a.NextStep)
	a.ReportURL = plain(a.ReportURL)
	return a, a.Cause != "" || a.NextStep != ""
}

// pinModel adds the model to the pinned models of the policy. It sends no
// policy when the model is pinned already, and keeps the other values. A
// failure says that the load goes on, because the daemon keeps it.
func pinModel(ctx context.Context, api fleetAPI, model string) error {
	p, err := bounded(ctx, api.FleetPolicy)
	if err == nil && slices.Contains(p.Pinned, model) {
		return nil
	}
	if err == nil {
		p.Pinned = append(p.Pinned, model)
		slices.Sort(p.Pinned)
		_, err = bounded(ctx, func(c context.Context) (apitypes.FleetPolicy, error) {
			return api.SetFleetPolicy(c, p)
		})
	}
	if noAnswer(err) {
		return serveError{exit: ExitError, code: codePinFailed, message: fmt.Sprintf(
			"Spork did not confirm the pin of %s: it did not answer in time. Spork goes on loading it. See spork ps.", plain(model))}
	}
	if err != nil {
		return serveError{exit: ExitError, code: codePinFailed, message: fmt.Sprintf(
			"Spork did not pin %s: %s. Spork goes on loading it. See spork ps.", plain(model), plain(err.Error()))}
	}
	return nil
}

// pinnedFlag reports whether the policy pins the model. A policy that cannot
// be read pins nothing here.
func pinnedFlag(ctx context.Context, api fleetAPI, model string) bool {
	p, err := bounded(ctx, api.FleetPolicy)
	if err != nil {
		return false
	}
	return slices.Contains(p.Pinned, model)
}

// loadFailure is the error of a load that ended without a ready engine. The
// block names the cause and the next step, and never the log of the engine.
func loadFailure(in apitypes.Instance) error {
	// The log is the place for the engine's own words, so the block points to it.
	logLine := "\n  The engine log: spork logs " + plain(in.Model)
	// A replacement that failed before its process started has no log to name.
	if in.Replaces != nil && in.PID == 0 {
		logLine = ""
	}
	replaced := ""
	if r := in.Replaces; r != nil {
		switch r.Unload {
		case apitypes.ReplaceUnloadDone:
			replaced = "\n  Spork unloaded " + plain(r.ModelName) + " for this load and did not load it again."
		case apitypes.ReplaceUnloadNotStarted:
			replaced = "\n  " + plain(r.ModelName) + " was not unloaded by this load."
		case apitypes.ReplaceUnloadStarted:
			// The end of the unload is not confirmed, so the old engine may run.
			replaced = "\n  " + plain(r.ModelName) + " may still run: Spork could not confirm that it ended. Check it with spork ps."
		}
	}
	f := in.Failure
	if f == nil {
		return serveError{exit: exitFailed, code: codeLoadStopped, message: loadEnd(in), detail: logLine + replaced}
	}
	code := plain(f.Code)
	if code == "" {
		code = codeLoadFailed
	}
	var b strings.Builder
	if a := f.Advice; a != nil {
		fmt.Fprintf(&b, "\n  Cause: %s\n  Next step: %s", plain(a.Cause), plain(a.NextStep))
		switch a.Action {
		case apitypes.AdviceActionDoctor:
			b.WriteString("\n  Run spork doctor.")
		case apitypes.AdviceActionReport:
			fmt.Fprintf(&b, "\n  Report it: %s", plain(a.ReportURL))
		}
	} else if f.Message != "" {
		b.WriteString("\n  " + plain(f.Message))
	}
	b.WriteString(logLine)
	b.WriteString(replaced)
	return serveError{exit: exitFailed, code: code, message: loadEnd(in), detail: b.String()}
}

// loadedThenUnloading is the end of an interrupted wait for a model that had
// loaded and that Spork was already told to unload. It names no author of the
// unload: a person, another client, or the idle rule can ask for it.
func loadedThenUnloading(in apitypes.Instance, exit int, code string) error {
	return serveError{exit: exit, code: code,
		message: fmt.Sprintf("Stopped waiting. %s loaded, and Spork then began to unload it. Check it with spork ps.", displayName(in))}
}

// loadEnd is the first sentence of a load that ended. ReadyAt is null for an
// instance that never was ready, so it tells a load that failed from a model
// that loaded and then ended.
func loadEnd(in apitypes.Instance) string {
	name := displayName(in)
	switch {
	case in.ReadyAt == nil:
		return name + " did not load."
	case in.State == apitypes.InstanceStopped && in.Failure == nil:
		return name + " loaded, and it was then unloaded."
	}
	return name + " loaded, but it is no longer ready."
}

// waitReady polls the daemon until the started instance is ready. It returns
// the last instance that it saw, and an error when the load did not end in
// ready. The seed is the instance that the start answered: it names the model
// even when the first look at the fleet fails. Ctrl+C cancels the look in
// flight, and ends the wait; the load goes on in the daemon.
func waitReady(ctx context.Context, deps *serveDeps, api fleetAPI, seed apitypes.Instance, progress io.Writer, sentReplace bool) (apitypes.Instance, error) {
	ictx, done := interruptible(ctx, deps)
	defer done()
	show := &progressWriter{w: progress, terminal: deps.isTerminal(progress)}
	defer show.clear()

	id := seed.ID
	last := seed
	var lastKey string
	changed := deps.now()
	missing := 0
	for {
		callCtx, cancel := context.WithTimeout(ictx, pollCallTimeout)
		fleet, err := api.Fleet(callCtx)
		cancel()
		if ictx.Err() != nil {
			return interruptedWait(deps, api, last, sentReplace)
		}
		switch {
		case err == nil:
			inst, found := instanceByID(fleet, id)
			if !found {
				missing++
				if missing >= instanceMissingLimit {
					return last, loadMissing(last)
				}
				break
			}
			missing = 0
			last = inst
			if inst.State == apitypes.InstanceReady {
				show.clear()
				return inst, nil
			}
			if inst.State == apitypes.InstanceFailed || inst.State == apitypes.InstanceStopped {
				show.clear()
				return inst, loadFailure(inst)
			}
			line := progressLine(inst, fleet)
			if key := string(inst.State) + "|" + line; key != lastKey {
				lastKey = key
				changed = deps.now()
			}
			show.show(line)
		case errors.Is(err, client.ErrNotRunning):
			return last, serveError{exit: exitNotRunning, code: codeNotRunning,
				message: fmt.Sprintf("Spork stopped while %s was loading.", displayName(last))}
		case errors.Is(err, client.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded):
			if show.terminal {
				show.show("Spork is busy. Still waiting.")
			}
		default:
			return last, apiError(err)
		}
		// A daemon that reports no ready timeout has no limit of its own, so
		// the wait ends only with the load or with Ctrl+C.
		if last.ReadyTimeoutSeconds > 0 &&
			deps.now().Sub(changed) > time.Duration(last.ReadyTimeoutSeconds*float64(time.Second))+quietLimit {
			return last, loadTimeout(last)
		}
		timer := time.NewTimer(deps.poll)
		select {
		case <-ictx.Done():
			timer.Stop()
			return interruptedWait(deps, api, last, sentReplace)
		case <-timer.C:
		}
	}
}

// interruptedLoad is the error of a wait that a Ctrl+C ended.
func interruptedLoad(last apitypes.Instance) error {
	if heldReason(last) != "" {
		return notReadyYet(last, "Stopped waiting. "+displayName(last)+" is not ready yet.", exitInterrupted, codeInterrupted)
	}
	if last.State == apitypes.InstanceStopping {
		if last.ReadyAt != nil {
			return loadedThenUnloading(last, exitInterrupted, codeInterrupted)
		}
		return serveError{exit: exitInterrupted, code: codeInterrupted,
			message: fmt.Sprintf("Stopped waiting. Spork had begun to stop the load of %s. Check it with spork ps.", displayName(last))}
	}
	return serveError{exit: exitInterrupted, code: codeInterrupted,
		message: fmt.Sprintf("Stopped waiting. Spork goes on loading %s. Stop it with spork unload %s.", displayName(last), plain(last.Model))}
}

// loadMissing is the error of a load that ended and that Spork no longer lists.
func loadMissing(last apitypes.Instance) error {
	return serveError{exit: exitFailed, code: codeLoadMissing,
		message: fmt.Sprintf("The load of %s ended, and Spork no longer lists it.", displayName(last))}
}

// pastCancel is the end of the wait for a load that a cancel must not claim:
// it has started, it is ready, or it ended by itself. A queued load whose
// unload has started goes on, so the wait ends with the load going on. It
// returns nil for a queued load whose unload has not started, and for a load
// that is stopping and never was ready.
func pastCancel(in apitypes.Instance) error {
	switch in.State {
	case apitypes.InstanceQueued:
		r := in.Replaces
		if r == nil || r.Unload == apitypes.ReplaceUnloadNotStarted {
			return nil
		}
		return serveError{exit: exitInterrupted, code: codeInterrupted,
			message: fmt.Sprintf("Stopped waiting. Spork had begun to unload %s, so it goes on loading %s. Stop it with spork unload %s. Then no model is loaded.",
				plain(r.ModelName), displayName(in), plain(in.Model))}
	case apitypes.InstanceStarting, apitypes.InstanceLoading:
		return interruptedLoad(in)
	case apitypes.InstanceReady:
		return serveError{exit: exitInterrupted, code: codeInterrupted,
			message: fmt.Sprintf("Stopped waiting. %s is ready, and it stays loaded. Unload it with spork unload %s.", displayName(in), plain(in.Model))}
	case apitypes.InstanceFailed, apitypes.InstanceStopped:
		return loadFailure(in)
	case apitypes.InstanceStopping:
		if in.ReadyAt == nil {
			return nil
		}
		// The exit code is the one of a canceled load with the same unload mark.
		if r := in.Replaces; r != nil && r.Unload != apitypes.ReplaceUnloadNotStarted {
			return loadedThenUnloading(in, exitFailed, codeLoadStopped)
		}
		return loadedThenUnloading(in, exitInterrupted, codeInterrupted)
	}
	return nil
}

// cancelFailed is the error of a Ctrl+C whose cancel did not run: the read
// failed, or the cancel did not reach Spork. No claim about the models is
// made. The last poll may be stale, so the JSON leaves its unload mark out.
// The exit code is the one of the other commands for this error: 3 when
// Spork is stopped, 4 when it gives no answer.
func cancelFailed(last apitypes.Instance, err error) (apitypes.Instance, error) {
	stale := last
	stale.Replaces = nil
	exit, code := exitFailed, codeNoAnswer
	var se serveError
	if errors.As(apiError(err), &se) {
		exit, code = se.exit, se.code
	}
	return stale, serveError{exit: exit, code: code,
		message: fmt.Sprintf("Could not cancel the load of %s. Spork may go on loading it. Check what is loaded with spork ps.", displayName(last))}
}

// interruptedRead ends an interrupted wait for a load that is not canceled. The
// last poll may be old, so it reads the fleet once and says what it found. A
// load that is stopping never goes on, so it is not read again. The read has
// its own short limit, and it does not come from the canceled context.
func interruptedRead(read func(context.Context) ([]apitypes.Instance, error), limit time.Duration, last apitypes.Instance, sentReplace bool) (apitypes.Instance, error) {
	now := last
	if last.State != apitypes.InstanceStopping {
		if limit <= 0 {
			limit = interruptReadLimit
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		fleet, err := read(ctx)
		found := false
		if err == nil {
			now, found = instanceByID(fleet, last.ID)
		}
		if !found {
			stale := last
			stale.Replaces = nil // The unload mark may be old.
			return stale, serveError{exit: exitInterrupted, code: codeInterrupted, message: fmt.Sprintf(
				"Stopped waiting. Spork did not say how far the load of %s is. Check it with spork ps.", displayName(last))}
		}
	}
	switch now.State {
	case apitypes.InstanceReady, apitypes.InstanceFailed, apitypes.InstanceStopped:
		return now, pastCancel(now)
	case apitypes.InstanceStopping:
		// A load of this command keeps the exit code of its unload mark.
		if sentReplace && now.ReadyAt != nil {
			return now, pastCancel(now)
		}
	default:
		// A queued load whose unload has started goes on, and says so.
		if err := pastCancel(now); err != nil {
			return now, err
		}
	}
	return now, interruptedLoad(now)
}

// interruptedWait ends a wait that a Ctrl+C ended. Only a load that this command
// sent with --replace is canceled, and only while it is still queued and its
// unload has not started. Any other load goes on in the daemon, and its wait
// ends with the read of interruptedRead. A queued load
// whose unload has started goes on too, and the wait ends with exit 130.
//
// The last poll may be old, so the command reads the fleet once more before it
// cancels. It sends no cancel for a load that is past queued, and none when it
// cannot read the state. The cancel itself asks the daemon to stop the load only
// while it is still queued, so a load that turns ready in between is kept. The
// answer of the cancel says how far the unload of the replaced model is, and the
// message and the JSON field take that answer. The instance it returns is the
// one that the command prints.
func interruptedWait(deps *serveDeps, api fleetAPI, last apitypes.Instance, sentReplace bool) (apitypes.Instance, error) {
	if !sentReplace || last.State != apitypes.InstanceQueued || last.Replaces == nil {
		return interruptedRead(api.Fleet, deps.interruptRead, last, sentReplace)
	}
	ctx, cancel := context.WithTimeout(context.Background(), pollCallTimeout)
	defer cancel()
	fleet, err := api.Fleet(ctx)
	if err != nil {
		return cancelFailed(last, err)
	}
	now, found := instanceByID(fleet, last.ID)
	if !found {
		stale := last
		stale.Replaces = nil
		return stale, loadMissing(last)
	}
	if err := pastCancel(now); err != nil {
		return now, err
	}
	answer, err := api.CancelLoad(ctx, last.ID)
	if err != nil {
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == apitypes.CodeInstanceNotFound {
			stale := last
			stale.Replaces = nil
			return stale, loadMissing(last)
		}
		return cancelFailed(last, err)
	}
	if answer.ID == "" {
		answer = now
	}
	// A cancel that took effect answers stopping. A failed or stopped load
	// means that the load ended first.
	if err := pastCancel(answer); err != nil {
		return answer, err
	}
	name := plain(last.Replaces.ModelName)
	// The texts below are for a stopping answer. Another request stopped the
	// load after its unload began, or the daemon is older. A queued answer
	// whose unload began was ended by pastCancel above, with exit 130.
	if answer.Replaces != nil {
		switch answer.Replaces.Unload {
		case apitypes.ReplaceUnloadStarted:
			// The unload runs, and a cancel does not undo it. It may still be
			// under way when this text is printed, so the text does not claim
			// that it ended.
			return answer, serveError{exit: exitFailed, code: codeLoadStopped,
				message: fmt.Sprintf("Canceled the load of %s. Spork had begun to unload %s. Check it with spork ps.", displayName(last), name)}
		case apitypes.ReplaceUnloadDone:
			// The unload ended, and the new model does not load: no model is
			// loaded.
			return answer, serveError{exit: exitFailed, code: codeLoadStopped,
				message: fmt.Sprintf("Canceled the load of %s. Spork unloaded %s, and no model is loaded.", displayName(last), name)}
		}
	}
	return answer, serveError{exit: exitInterrupted, code: codeInterrupted,
		message: fmt.Sprintf("Stopped waiting. Canceled the load of %s. Spork did not unload %s.", displayName(last), name)}
}

// replaceTarget returns the ID of the instance that a load with --replace
// replaces: an instance that has not ended and has another model. The same
// model is replaced only by a load with another recipe (D1606). A ready
// instance is preferred. It returns "" when none is loaded, and then the
// load is a plain start.
func replaceTarget(fleet []apitypes.Instance, model, recipe string) string {
	id := ""
	for _, in := range fleet {
		// The same model is replaced only by a load with another recipe.
		if isEnded(in) || (in.Model == model && (recipe == "" || in.Recipe == recipe)) {
			continue
		}
		if id == "" || in.State == apitypes.InstanceReady {
			id = in.ID
		}
		if in.State == apitypes.InstanceReady {
			break
		}
	}
	return id
}

// busyRefusal is the refusal of a start while another instance runs. It names
// the model that is loaded, when the daemon gives its instance. A queued
// instance is a load that waits. With offerReplace the refusal names the flag
// that replaces the loaded model. A load with a recipe that finds the same
// model loaded with other settings names that difference (D1606).
func busyRefusal(ctx context.Context, api fleetAPI, ce *client.Error, model modelRef, o loadOptions) error {
	id, _ := ce.Detail["instance"].(string)
	// The refusal names an unconfirmed unload by its reason. The loaded model
	// text would be false: no model is loaded, and Spork loads none until the
	// unload works. No --replace is offered, because it would stop the same
	// engine again.
	if ce.Detail["reason"] == apitypes.BusyReasonStopUnconfirmed {
		if fleet, err := bounded(ctx, api.Fleet); err == nil && id != "" {
			if in, ok := instanceByID(fleet, id); ok {
				return serveError{exit: exitRefused, code: plain(ce.Code),
					message: fmt.Sprintf("Spork could not confirm that %s was unloaded, so it loads no model. Try the unload again with spork unload %s.",
						displayName(in), plain(in.Model))}
			}
		}
		return serveError{exit: exitRefused, code: plain(ce.Code),
			message: "Spork could not confirm that a model was unloaded, so it loads no model. Try the unload again with spork unload --all."}
	}
	if id != "" {
		if fleet, err := bounded(ctx, api.Fleet); err == nil {
			if in, ok := instanceByID(fleet, id); ok {
				if in.State == apitypes.InstanceQueued {
					return serveError{exit: exitRefused, code: plain(ce.Code),
						message: fmt.Sprintf("Spork waits to load %s. Cancel it with spork unload %s.", displayName(in), plain(in.Model))}
				}
				next := fmt.Sprintf("Unload it first with spork unload %s.", plain(in.Model))
				if o.offerReplace {
					next = fmt.Sprintf("Unload it first with spork unload %s, or pass --replace.", plain(in.Model))
				}
				if o.recipe != "" && in.Model == model.ID {
					has := "without a recipe"
					if in.Recipe != "" {
						has = fmt.Sprintf("with the recipe %q", in.Recipe)
					}
					return serveError{exit: exitRefused, code: plain(ce.Code),
						message: fmt.Sprintf("%s is loaded %s. %s", displayName(in), has, next)}
				}
				return serveError{exit: exitRefused, code: plain(ce.Code),
					message: fmt.Sprintf("Another model is loaded: %s. %s", displayName(in), next)}
			}
		}
	}
	return serveError{exit: exitRefused, code: plain(ce.Code),
		message: "Another model is loaded. Unload it first with spork unload --all."}
}

// pinnedRefusal is the refusal of a replacement of a pinned model that the
// request did not confirm. It names the flag that confirms it.
func pinnedRefusal(ctx context.Context, api fleetAPI, ce *client.Error) error {
	name := "The loaded model"
	if fleet, err := bounded(ctx, api.Fleet); err == nil {
		if id, _ := ce.Detail["instance"].(string); id != "" {
			if in, ok := instanceByID(fleet, id); ok {
				name = displayName(in)
			}
		}
	}
	return serveError{exit: exitRefused, code: plain(ce.Code),
		message: name + " is pinned. Pass --replace-pinned to unload it for this load."}
}

// runLoad matches arg against the library, then loads the model and waits for
// it. The model is matched once, here.
func runLoad(ctx context.Context, deps *serveDeps, arg string, o loadOptions, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	model, recipe, err := chooseModel(ctx, api, arg, o.recipe)
	if err != nil {
		return err
	}
	o.recipe = recipe
	return loadModel(ctx, deps, api, model, o, stdout, stderr)
}

// loadModel starts the model, or attaches to its load, and waits for it. The
// caller has matched the model already, and keeps api open.
func loadModel(ctx context.Context, deps *serveDeps, api fleetAPI, model modelRef, o loadOptions, stdout, stderr io.Writer) error {
	// Human text goes to standard error when the output is JSON.
	result := stdout
	if o.json {
		result = stderr
	}

	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apiError(err)
	}
	cur, attached := findLoad(fleet, model.ID, o.recipe)
	if attached && cur.State == apitypes.InstanceReady {
		fmt.Fprintf(result, "%s is already loaded.\n", plain(model.Name))
	}
	// Ctrl+C cancels a queued load only when this command sent its request with
	// --replace. A command that attached to a load that another one sent ends
	// its own wait only.
	sentReplace := false
	if !attached {
		req := apitypes.StartInstanceRequest{Model: model.ID, IgnoreUnsupported: o.ignoreUnsupported, Recipe: o.recipe}
		if o.replace || o.replacePinned {
			req.Replace = replaceTarget(fleet, model.ID, o.recipe)
			req.ReplacePinned = o.replacePinned
		}
		sentReplace = req.Replace != ""
		started, err := bounded(ctx, func(c context.Context) (apitypes.Instance, error) {
			return api.StartInstance(c, req)
		})
		if err != nil {
			var ce *client.Error
			if o.recipe != "" && errors.As(err, &ce) && ce.Code == apitypes.CodeRecipeNotFound {
				return missingRecipe(ctx, api, model, o.recipe, err)
			}
			if errors.As(err, &ce) && ce.Code == apitypes.CodeBusy {
				return busyRefusal(ctx, api, ce, model, o)
			}
			if errors.As(err, &ce) && ce.Code == apitypes.CodeModelPinned {
				return pinnedRefusal(ctx, api, ce)
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return lateAction("The load may have started. See spork ps.")
			}
			return apiError(err)
		}
		cur = started
	}
	if o.pin {
		if err := pinModel(ctx, api, model.ID); err != nil {
			if o.json {
				if werr := writeJSON(stdout, entryOf(cur, false)); werr != nil {
					return werr
				}
			}
			return err
		}
	}

	final := cur
	var waitErr error
	switch {
	case final.State == apitypes.InstanceReady:
	case o.noWait:
		if heldReason(final) != "" {
			fmt.Fprintf(result, "%s is not ready yet. %s\n", displayName(final), heldReason(final))
		} else if o.recipe != "" {
			fmt.Fprintf(result, "Spork is loading %s with the recipe %q. See it with spork ps.\n", displayName(final), o.recipe)
		} else {
			fmt.Fprintf(result, "Spork is loading %s. See it with spork ps.\n", displayName(final))
		}
		if o.json {
			return writeJSON(stdout, entryOf(final, o.pin))
		}
		return nil
	default:
		var got apitypes.Instance
		got, waitErr = waitReady(ctx, deps, api, final, stderr, sentReplace)
		if got.ID != "" {
			final = got
		}
	}

	pinned := pinnedFlag(ctx, api, model.ID)
	if o.json && final.ID != "" {
		if err := writeJSON(stdout, entryOf(final, pinned)); err != nil {
			return err
		}
	}
	if waitErr != nil {
		return waitErr
	}
	line := fmt.Sprintf("%s is ready. Clients call it as %s.", displayName(final), plain(final.ServedName))
	if o.recipe != "" {
		line = fmt.Sprintf("%s is ready with the recipe %q. Clients call it as %s.", displayName(final), o.recipe, plain(final.ServedName))
	}
	if !attached && final.LoadSeconds != nil {
		line += fmt.Sprintf(" It loaded in %.1f s.", *final.LoadSeconds)
	}
	fmt.Fprintln(result, line)
	if pinned {
		fmt.Fprintln(result, "Pinned: Spork does not unload it by itself.")
	}
	return nil
}

// missingRecipe is the refusal of a load with a recipe that the model does
// not have. It lists the recipes of the model. When they cannot be read, the
// refusal of the daemon stays.
func missingRecipe(ctx context.Context, api fleetAPI, model modelRef, recipe string, refused error) error {
	s, err := bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
		return api.ModelSettings(c, model.ID)
	})
	if err != nil {
		return apiError(refused)
	}
	return unknownRecipe(displayRef(model), recipe, s.Recipes)
}

// resolveModel matches MODEL against the models that Spork knows, and the
// models of the instances that have not ended. The library is searched first
// by the same steps as load: an exact match on a library model wins over a
// prefix of a loaded one, and a prefix counts only when it is unique across
// both.
func resolveModel(ctx context.Context, api fleetAPI, fleet []apitypes.Instance, arg string) (loadedTarget, error) {
	models, err := bounded(ctx, api.Models)
	if err != nil {
		return loadedTarget{}, apiError(err)
	}
	ref, err := matchModel(modelRefs(models, fleet), arg)
	if err != nil {
		return loadedTarget{}, err
	}
	return loadedTarget{id: ref.ID, name: ref.Name}, nil
}

// waitStopped polls the daemon until the instance has ended. An instance that
// the daemon no longer lists has ended too. An instance that failed to stop
// is an error. Ctrl+C cancels the look in flight and ends the wait; the stop
// goes on in the daemon.
func waitStopped(ctx context.Context, deps *serveDeps, api fleetAPI, in apitypes.Instance) (apitypes.Instance, error) {
	ictx, done := interruptible(ctx, deps)
	defer done()
	name := displayName(in)
	deadline := deps.now().Add(unloadLimit)
	last := in
	for {
		callCtx, cancel := context.WithTimeout(ictx, pollCallTimeout)
		fleet, err := api.Fleet(callCtx)
		cancel()
		if ictx.Err() != nil {
			return last, interruptedUnload(name)
		}
		switch {
		case err == nil:
			got, found := instanceByID(fleet, in.ID)
			if !found {
				return last, nil
			}
			last = got
			if u := got.StopUnconfirmed; u != nil {
				if u.Retrying {
					break // The try goes on: look again after the pause.
				}
				return got, serveError{exit: exitFailed, code: apitypes.FailureStopFailed,
					message: fmt.Sprintf("Spork could not confirm that %s unloaded.", name),
					detail:  "\n  " + plain(u.Message)}
			}
			if stopUnconfirmed(in) && isEnded(got) {
				return got, nil // A later stop confirmed the end.
			}
			if got.State == apitypes.InstanceStopped {
				return got, nil
			}
			if got.State == apitypes.InstanceFailed {
				detail := ""
				if got.Failure != nil && got.Failure.Message != "" {
					detail = "\n  " + plain(got.Failure.Message)
				}
				code := codeUnloadFailed
				if got.Failure != nil && got.Failure.Code != "" {
					code = plain(got.Failure.Code)
				}
				return got, serveError{exit: exitFailed, code: code,
					message: fmt.Sprintf("Spork could not confirm that %s unloaded.", name), detail: detail}
			}
		case errors.Is(err, client.ErrNotRunning):
			return last, serveError{exit: exitNotRunning, code: codeNotRunning,
				message: fmt.Sprintf("Spork stopped while %s was unloading.", name)}
		case errors.Is(err, client.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded):
			// A busy daemon: the wait goes on until the limit.
		default:
			return last, apiError(err)
		}
		if deps.now().After(deadline) {
			return last, serveError{exit: exitFailed, code: codeUnloadTimeout,
				message: fmt.Sprintf("%s did not unload in time. See spork ps.", name)}
		}
		timer := time.NewTimer(deps.poll)
		select {
		case <-ictx.Done():
			timer.Stop()
			return last, interruptedUnload(name)
		case <-timer.C:
		}
	}
}

// interruptedUnload is the error of a wait for an unload that a Ctrl+C ended.
// The unload goes on in the daemon.
func interruptedUnload(name string) error {
	return serveError{exit: exitInterrupted, code: codeInterrupted,
		message: fmt.Sprintf("Stopped waiting. Spork goes on unloading %s. See spork ps.", name)}
}

// unloadEntry is one target of spork unload in its JSON: the psEntry of the
// instance, and what happened to it.
type unloadEntry struct {
	psEntry
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

// The outcomes of one target of spork unload.
const (
	outcomeStopped       = "stopped"
	outcomeRequested     = "requested"
	outcomeGone          = "gone"
	outcomeInterrupted   = "interrupted"
	outcomeFailed        = "failed"
	outcomeDaemonStopped = "daemon_stopped"
)

// runUnload stops the instances of the model, or of every model. It asks each
// target to stop and waits for each, so one failure does not end the others.
// Every outcome is printed, and the exit code is the worst one.
func runUnload(ctx context.Context, deps *serveDeps, arg string, all, noWait, asJSON bool, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	result := stdout
	if asJSON {
		result = stderr
	}
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apiError(err)
	}
	var targets []apitypes.Instance
	if all {
		for _, in := range fleet {
			if unloadable(in) {
				targets = append(targets, in)
			}
		}
		if len(targets) == 0 {
			fmt.Fprintln(result, "No model is loaded.")
			return writeUnloaded(stdout, asJSON, nil)
		}
	} else {
		target, err := resolveModel(ctx, api, fleet, arg)
		if err != nil {
			return err
		}
		for _, in := range fleet {
			if unloadable(in) && in.Model == target.id {
				targets = append(targets, in)
			}
		}
		if len(targets) == 0 {
			fmt.Fprintf(result, "%s is not loaded.\n", plain(target.name))
			return writeUnloaded(stdout, asJSON, nil)
		}
	}

	pins := map[string]bool{}
	pinnedOf := func(model string) bool {
		v, ok := pins[model]
		if !ok {
			v = pinnedFlag(ctx, api, model)
			pins[model] = v
		}
		return v
	}
	var entries []unloadEntry
	var worst error
	interrupted := false
loop:
	for _, in := range targets {
		name := displayName(in)
		if in.InFlight > 0 {
			fmt.Fprintln(stderr, replyLine(name, in.InFlight))
		}
		got, err := bounded(ctx, func(c context.Context) (apitypes.Instance, error) {
			return api.StopInstance(c, in.ID)
		})
		if err != nil {
			var ce *client.Error
			if errors.As(err, &ce) && ce.Code == apitypes.CodeInstanceNotFound {
				entries = append(entries, unloadEntry{psEntry: entryOf(in, pinnedOf(in.Model)), Outcome: outcomeGone})
				continue
			}
			reason := apiError(err)
			var se serveError
			if errors.As(reason, &se) && se.exit == exitNotRunning {
				fmt.Fprintln(stderr, "spork: "+reason.Error())
				entries = append(entries, unloadEntry{psEntry: entryOf(in, false), Outcome: outcomeDaemonStopped, Error: reason.Error()})
				worst = worseOf(worst, reason)
				break loop
			}
			var failure error = serveError{exit: exitFailed, code: codeUnloadFailed,
				message: name + " did not stop.", detail: "\n  " + reason.Error()}
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				// The stop request may have reached the daemon, which goes on with it.
				failure = serveError{exit: exitNoAnswer, code: codeNoAnswer,
					message: "Spork did not answer in time. The unload of " + name + " may go on. See spork ps."}
			case errors.Is(err, client.ErrNoAnswer):
				// The daemon did not answer, so the text is the one of apiError.
				failure = reason
			}
			fmt.Fprintln(stderr, "spork: "+failure.Error())
			entries = append(entries, unloadEntry{psEntry: entryOf(in, pinnedOf(in.Model)), Outcome: outcomeFailed, Error: failure.Error()})
			worst = worseOf(worst, failure)
			continue
		}
		if got.ID == "" || got.Model == "" {
			got = in
		}
		if noWait || interrupted {
			fmt.Fprintf(result, "Spork is unloading %s.\n", name)
			if pinnedOf(got.Model) {
				fmt.Fprintf(result, "%s stays pinned for its next load.\n", name)
			}
			entries = append(entries, unloadEntry{psEntry: entryOf(got, pinnedOf(got.Model)), Outcome: outcomeRequested})
			continue
		}

		final, werr := waitStopped(ctx, deps, api, got)
		if final.ID == "" {
			final = got
		}
		pinned := pinnedOf(final.Model)
		entry := unloadEntry{psEntry: entryOf(final, pinned), Outcome: outcomeStopped}
		if werr == nil {
			fmt.Fprintf(result, "Unloaded %s.\n", name)
			if pinned {
				fmt.Fprintf(result, "%s stays pinned for its next load.\n", name)
			}
			entries = append(entries, entry)
			continue
		}
		var se serveError
		entry.Error = werr.Error()
		fmt.Fprintln(stderr, "spork: "+werr.Error())
		worst = worseOf(worst, werr)
		switch {
		case errors.As(werr, &se) && se.exit == exitInterrupted:
			entry.Outcome = outcomeInterrupted
			interrupted = true
		case errors.As(werr, &se) && se.exit == exitNotRunning:
			entry.Outcome = outcomeDaemonStopped
			entries = append(entries, entry)
			break loop
		default:
			entry.Outcome = outcomeFailed
		}
		entries = append(entries, entry)
	}
	if err := writeUnloaded(stdout, asJSON, entries); err != nil {
		return err
	}
	if worst == nil {
		return nil
	}
	return exitOnly(exitOf(worst))
}

// writeUnloaded prints the JSON of an unload. Without --json it prints nothing.
func writeUnloaded(w io.Writer, asJSON bool, entries []unloadEntry) error {
	if !asJSON {
		return nil
	}
	if entries == nil {
		entries = []unloadEntry{}
	}
	return writeJSON(w, map[string][]unloadEntry{"unloaded": entries})
}

// replyLine says how many replies a stop cuts off.
func replyLine(name string, n int) string {
	if n == 1 {
		return fmt.Sprintf("%s has 1 reply in flight. It ends now.", name)
	}
	return fmt.Sprintf("%s has %d replies in flight. They end now.", name, n)
}

// psList is one read of the model list: the instances, and the pins of the
// policy.
type psList struct {
	fleet []apitypes.Instance
	pins  []string
	// pinsKnown is false when the policy could not be read. The list then shows
	// the pins as unknown.
	pinsKnown bool
}

// readPs reads the instances and the pins. A policy that cannot be read is no
// error: the list shows its pins as unknown.
func readPs(ctx context.Context, api fleetAPI) (psList, error) {
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return psList{}, err
	}
	policy, perr := bounded(ctx, api.FleetPolicy)
	return psList{fleet: fleet, pins: policy.Pinned, pinsKnown: perr == nil}, nil
}

// rows returns the instances that the list shows: all of them with all, and
// otherwise the ones that unload can name.
func (l psList) rows(all bool) []apitypes.Instance {
	var rows []apitypes.Instance
	for _, in := range l.fleet {
		if all || unloadable(in) {
			rows = append(rows, in)
		}
	}
	return rows
}

// pinnedOf reports whether the model is pinned, and whether the list knows it.
func (l psList) pinnedOf(model string) (pinned, known bool) {
	return slices.Contains(l.pins, model), l.pinsKnown
}

// runPs prints the instances of the daemon.
func runPs(ctx context.Context, deps *serveDeps, all, asJSON bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	list, err := readPs(ctx, api)
	if err != nil {
		return apiError(err)
	}
	if asJSON {
		rows := list.rows(all)
		entries := make([]psEntry, 0, len(rows))
		for _, in := range rows {
			pinned, _ := list.pinnedOf(in.Model)
			entries = append(entries, entryOf(in, pinned))
		}
		return writeJSON(stdout, map[string][]psEntry{"instances": entries})
	}
	if err := writePsTable(stdout, list, all, deps.now()); err != nil {
		return err
	}
	return writePsNotes(stdout, list, all)
}

// writePsTable prints the table of the rows, or the sentence of an empty list.
func writePsTable(w io.Writer, l psList, all bool, now time.Time) error {
	rows := l.rows(all)
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "No model is loaded. Load one with spork load MODEL.")
		return err
	}
	tw := newTable(w)
	// The RECIPE column shows only when a listed model has a recipe.
	withRecipe := slices.ContainsFunc(rows, func(in apitypes.Instance) bool { return in.Recipe != "" })
	recipeCell := func(text string) string {
		if !withRecipe {
			return ""
		}
		return "\t" + text
	}
	fmt.Fprintln(tw, "MODEL\tSERVED AS"+recipeCell("RECIPE")+"\tENGINE\tSTATE\tUP\tPINNED\tINSTANCE")
	for _, in := range rows {
		pinned, known := l.pinnedOf(in.Model)
		pin := "-"
		switch {
		case !known:
			pin = "?"
		case pinned:
			pin = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			plain(in.Model), plain(in.ServedName)+recipeCell(orDash(in.Recipe)), plain(in.EngineName), stateText(in), upText(in, now), pin, plain(in.ID))
	}
	return tw.Flush()
}

// writePsNotes prints the lines under the table: the reason of each held model,
// each unconfirmed unload, and each process that Spork left running.
func writePsNotes(w io.Writer, l psList, all bool) error {
	rows := l.rows(all)
	if err := writeHeld(w, rows); err != nil {
		return err
	}
	if err := writeUnconfirmed(w, rows); err != nil {
		return err
	}
	return writeLeftRunning(w, l.fleet)
}

// writeUnconfirmed prints one line for each instance whose unload Spork cannot
// confirm. The line is the message of the daemon: it names the processes that
// may still run and the next step.
func writeUnconfirmed(w io.Writer, rows []apitypes.Instance) error {
	for _, in := range rows {
		if !stopUnconfirmed(in) {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", displayName(in), plain(in.StopUnconfirmed.Message)); err != nil {
			return err
		}
	}
	return nil
}

// wasLeftRunning reports whether Spork left an engine process of the instance
// running.
func wasLeftRunning(in apitypes.Instance) bool {
	return in.State == apitypes.InstanceStopped && in.Failure != nil &&
		in.Failure.Code == apitypes.FailureLeftRunning
}

// writeLeftRunning prints one line for each instance whose process Spork left
// running, whatever ps lists: such a process can hold the memory of the next
// load.
func writeLeftRunning(w io.Writer, fleet []apitypes.Instance) error {
	for _, in := range fleet {
		if !wasLeftRunning(in) {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", displayName(in), plain(in.Failure.Message)); err != nil {
			return err
		}
	}
	return nil
}

// stateText is the state of an instance for people: the progress of a load,
// and the code of a failure. For a failed load whose unload is not confirmed,
// it holds both the code and the note.
func stateText(in apitypes.Instance) string {
	if stopUnconfirmed(in) {
		note := "unload not confirmed"
		if in.StopUnconfirmed.Retrying {
			note = "unload runs again"
		}
		if f := in.Failure; in.State == apitypes.InstanceFailed && f != nil && f.Code != "" {
			note = plain(f.Code) + ", " + note
		}
		return string(in.State) + " (" + note + ")"
	}
	switch in.State {
	case apitypes.InstanceReady:
		if in.EngineFault != nil {
			switch in.EngineFault.Phase {
			case apitypes.EngineFaultStopped:
				return "ready (engine stopped)"
			case apitypes.EngineFaultStarting:
				return "ready (engine starts again)"
			}
		}
	case apitypes.InstanceStarting, apitypes.InstanceLoading:
		if heldReason(in) != "" {
			return string(in.State)
		}
		if in.Progress != nil {
			return fmt.Sprintf("%s %d%%", in.State, int(math.Round(*in.Progress*100)))
		}
	case apitypes.InstanceStopped:
		if wasLeftRunning(in) {
			return "stopped (" + plain(in.Failure.Code) + ")"
		}
	case apitypes.InstanceFailed:
		if in.Failure != nil && in.Failure.Code != "" {
			return "failed (" + plain(in.Failure.Code) + ")"
		}
	}
	return string(in.State)
}

// plain makes a text that comes from the daemon or from a model file safe for
// a terminal. It writes every control character as a plain escape, such as
// \u001b, so that no escape sequence reaches the screen.
func plain(s string) string {
	if utf8.ValidString(s) && strings.IndexFunc(s, plainEscape) < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case plainEscape(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// plainEscape reports whether plain writes a rune as an escape. A line break
// and a tab are escaped too, because plain keeps a text on one line. The
// other runes are the ones that unsafeRune names.
func plainEscape(r rune) bool { return r == '\n' || r == '\t' || unsafeRune(r) }

// bounded runs one call to the daemon with the call timeout, so that a call
// that hangs cannot hold the command.
func bounded[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	cctx, cancel := context.WithTimeout(ctx, serveCallTimeout)
	defer cancel()
	return call(cctx)
}

// interruptible returns a context that ends at a Ctrl+C, and a function that
// releases the interrupt. A Ctrl+C is a cancel of the context.
func interruptible(ctx context.Context, deps *serveDeps) (context.Context, func()) {
	return untilInterrupt(ctx, deps.interrupts)
}

// exitOnly ends the command with a code. The command has printed its lines,
// so the error has no text.
type exitOnly int

// Error returns no text.
func (e exitOnly) Error() string { return "" }

// ExitCode returns the code.
func (e exitOnly) ExitCode() int { return int(e) }

// exitOf returns the exit code of an error.
func exitOf(err error) int {
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}
	return ExitError
}

// rankExit orders the exit codes of an unload: a daemon that stopped is the
// worst, then a failure, then a call that ran out of its time, then an
// interrupt.
func rankExit(code int) int {
	switch code {
	case exitNotRunning:
		return 4
	case exitFailed:
		return 3
	case exitNoAnswer:
		return 2
	case exitInterrupted:
		return 1
	}
	return 0
}

// worseOf returns the error whose exit code ranks worse.
func worseOf(a, b error) error {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if rankExit(exitOf(b)) > rankExit(exitOf(a)) {
		return b
	}
	return a
}

// serveCallTimeout is the longest wait for one call to the daemon that is not a
// look in a wait.
const serveCallTimeout = 30 * time.Second

// logsOptions are the flags of spork logs.
type logsOptions struct {
	lines  int
	follow bool
	json   bool
}

// logsOutput is the JSON of spork logs.
type logsOutput struct {
	Instance string   `json:"instance"`
	Model    string   `json:"model"`
	Lines    []string `json:"lines"`
}

// newLogsCmd builds spork logs.
func newLogsCmd(deps *serveDeps) *cobra.Command {
	if deps == nil {
		deps = defaultServeDeps()
	}
	var o logsOptions
	cmd := &cobra.Command{
		Use:   "logs MODEL",
		Short: "Print the engine log of a model",
		Long: "Print the last lines of the engine log of the newest instance of a model.\n" +
			modelArgHelp + "\n" +
			"A model that failed to load prints the last lines of its failure.\n\n" +
			"The lines come from the engine. The command writes them nowhere else.\n" +
			"With -f, the command keeps printing the new lines until the instance ends.",
		Args:              usageArgs(1, 1),
		ValidArgsFunction: completeModels(deps, instanceRefs(true)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.lines < 1 || o.lines > apitypes.InstanceLogMaxLines {
				return usageError{fmt.Errorf("logs: -n must be a whole number from 1 to %d", apitypes.InstanceLogMaxLines)}
			}
			if o.follow && o.json {
				return usageError{errors.New("logs takes -f or --json, and not both")}
			}
			return runLogs(commandContext(cmd), deps, args[0], o, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().IntVarP(&o.lines, "lines", "n", apitypes.InstanceLogDefaultLines, "print this many lines, from 1 to 2000")
	cmd.Flags().BoolVarP(&o.follow, "follow", "f", false, "keep printing the new lines until the instance ends")
	cmd.Flags().BoolVar(&o.json, "json", false, "print the lines as JSON")
	return cmd
}

// runLogs prints the last lines of the engine log of the newest instance of a
// model, or follows the log with -f.
func runLogs(ctx context.Context, deps *serveDeps, arg string, o logsOptions, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apiError(err)
	}
	// The name is resolved as unload resolves it: the library and the instances
	// together, so an exact library ID wins over a prefix of a loaded model.
	target, err := resolveModel(ctx, api, fleet, arg)
	if err != nil {
		return err
	}
	// The fleet lists the newest instance first, so the first instance of a
	// model is its newest.
	inst, found := newestInstance(fleet, target.id)
	if !found {
		return serveError{exit: exitNotFound, code: codeNoInstance, message: fmt.Sprintf(
			"%s has no engine log: it has not been loaded since Spork started. Load it with spork load %s.",
			plain(target.name), plain(target.id))}
	}

	if o.follow {
		return followLog(ctx, deps, api, inst, o.lines, stdout, stderr)
	}
	lines, err := instanceLines(ctx, api, inst, o.lines)
	if err != nil {
		return apiError(err)
	}
	if o.json {
		return writeJSON(stdout, logsOutput{Instance: inst.ID, Model: inst.Model, Lines: lines})
	}
	printLines(stdout, lines)
	return nil
}

// newestInstance returns the first instance of the model in the fleet, which is
// the newest one: the fleet lists the newest instance first.
func newestInstance(fleet []apitypes.Instance, model string) (apitypes.Instance, bool) {
	for _, in := range fleet {
		if in.Model == model {
			return in, true
		}
	}
	return apitypes.Instance{}, false
}

// instanceLines returns the last n lines of the engine log of an instance. A
// failed instance keeps the last lines of its failure, so the daemon sends them
// without a read of the log file. The error is the error of the call, and the
// caller turns it into the error of the command.
func instanceLines(ctx context.Context, api fleetAPI, in apitypes.Instance, n int) ([]string, error) {
	if in.State == apitypes.InstanceFailed {
		var kept []string
		if in.Failure != nil {
			kept = in.Failure.LogTail
		}
		return lastLines(kept, n), nil
	}
	lines, err := bounded(ctx, func(c context.Context) ([]string, error) {
		return api.InstanceLog(c, in.ID, n)
	})
	if err != nil {
		return nil, err
	}
	return lastLines(lines, n), nil
}

// lastLines returns the last n lines of a read.
func lastLines(lines []string, n int) []string {
	if len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}

// printLines writes each line of the log on a line of its own. The control
// characters of a line are written as plain escapes.
func printLines(w io.Writer, lines []string) {
	for _, l := range lines {
		fmt.Fprintln(w, plain(l))
	}
}

// newLogLines returns the lines of a read that the previous read did not
// print. It finds the largest k for which the last k lines of prev equal the
// first k lines of next. When no k fits and prev holds lines, the window has
// moved past the last line that was printed: skipped is true and the whole
// read is new.
func newLogLines(prev, next []string) (fresh []string, skipped bool) {
	for k := min(len(prev), len(next)); k > 0; k-- {
		if slices.Equal(prev[len(prev)-k:], next[:k]) {
			return next[k:], false
		}
	}
	return next, len(prev) > 0
}

// followLog prints the new lines of the log of an instance until the instance
// ends. The first read prints the last n lines. Each later read prints only the
// lines that the previous read did not hold. A Ctrl+C ends the follow with 130.
// The engine can write more than one window of lines in one poll, so a follow
// can skip lines in a burst; it is for reading the log, not for a copy of it.
func followLog(ctx context.Context, deps *serveDeps, api fleetAPI, in apitypes.Instance, n int, stdout, stderr io.Writer) error {
	ictx, done := interruptible(ctx, deps)
	defer done()
	name := displayName(in)
	every := deps.logEvery
	if every <= 0 {
		every = logPollInterval
	}
	started := false
	var prev []string
	for {
		cur, found, lines, err := followRead(ictx, api, in.ID)
		if ictx.Err() != nil {
			return interruptedFollow(name)
		}
		switch {
		case err == nil && !found:
			fmt.Fprintln(stderr, "The instance ended, and Spork no longer lists it.")
			return nil
		case err == nil:
			if !started {
				printLines(stdout, lastLines(lines, n))
				started = true
			} else {
				fresh, skipped := newLogLines(prev, lines)
				if skipped {
					fmt.Fprintln(stderr, "... lines skipped ...")
				}
				printLines(stdout, fresh)
			}
			prev = lines
			if isEnded(cur) {
				fmt.Fprintf(stderr, "The instance ended: %s.\n", cur.State)
				return nil
			}
		case errors.Is(err, client.ErrNotRunning):
			return apiError(err)
		case errors.Is(err, client.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded):
			// A busy daemon: the next read tries again.
		default:
			return apiError(err)
		}
		timer := time.NewTimer(every)
		select {
		case <-ictx.Done():
			timer.Stop()
			return interruptedFollow(name)
		case <-timer.C:
		}
	}
}

// followRead reads the state of an instance, and then its lines. The state
// comes first, so a read that finds the instance ended holds its last lines.
// found is false when the fleet no longer lists the instance.
func followRead(ctx context.Context, api fleetAPI, id string) (cur apitypes.Instance, found bool, lines []string, err error) {
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apitypes.Instance{}, false, nil, err
	}
	cur, found = instanceByID(fleet, id)
	if !found {
		return cur, false, nil, nil
	}
	lines, err = instanceLines(ctx, api, cur, apitypes.InstanceLogMaxLines)
	return cur, true, lines, err
}

// interruptedFollow is the end of a follow that a Ctrl+C ended. The model
// goes on, so the message says so.
func interruptedFollow(name string) error {
	return serveError{exit: exitInterrupted, code: codeInterrupted,
		message: fmt.Sprintf("Stopped following the log of %s. The model keeps running.", name)}
}
