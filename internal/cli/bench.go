package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// benchPollInterval is the time between two looks at a benchmark. It is the
// interval of the workbench, so both ways load the machine the same.
const benchPollInterval = time.Second

// benchAPI is what the bench commands ask of the daemon.
type benchAPI interface {
	fleetAPI
	BenchList(ctx context.Context) (apitypes.BenchListResponse, error)
	StartBench(ctx context.Context) (apitypes.BenchRun, error)
	BenchByID(ctx context.Context, id string) (apitypes.BenchRun, error)
	CancelBench(ctx context.Context, id string) (apitypes.BenchRun, error)
}

// benchDeps are the parts of the bench commands that tests replace. The serve
// dependencies give the layout, the interrupts, the load and the completion.
type benchDeps struct {
	*serveDeps
	bench func(config.Layout) (benchAPI, error)
	// every is the time between two looks at a benchmark.
	every time.Duration
}

// defaultBenchDeps returns the real dependencies.
func defaultBenchDeps() *benchDeps {
	return &benchDeps{
		serveDeps: defaultServeDeps(),
		bench: func(layout config.Layout) (benchAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		every: benchPollInterval,
	}
}

// benchOptions are the flags of spork bench.
type benchOptions struct {
	recipe                 string
	replace, replacePinned bool
	json                   bool
}

// newBenchCmd builds spork bench, with its subcommand.
func newBenchCmd(deps *benchDeps) *cobra.Command {
	if deps == nil {
		deps = defaultBenchDeps()
	}
	var o benchOptions
	cmd := &cobra.Command{
		Use:   "bench MODEL",
		Short: "Run a benchmark of a model",
		Long: "Run the benchmark of the workbench on a model, and print the time to the first token\n" +
			"and the speeds of each case. Spork must be running. The command loads the model first\n" +
			"when it is not loaded.\n\n" + modelArgHelp + "\n" +
			"To measure it with a recipe, pass --recipe NAME or MODEL:NAME. Spork loads one model\n" +
			"at a time: pass --replace to unload the loaded model first, after its replies end.\n\n" +
			"The benchmark holds the model for its time. Ctrl+C cancels it. Ctrl+C during the load\n" +
			"ends the command as it ends spork load, and no benchmark starts.\n\n" +
			"Spork saves the result. See the saved ones with spork bench list, and put one in a\n" +
			"device report with spork report --run ID.",
		Args:              usageArgs(1, 1),
		ValidArgsFunction: completeModels(deps.serveDeps, libraryRefs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("recipe") && o.recipe == "" {
				return usageError{errors.New("--recipe needs a name")}
			}
			if o.replacePinned && !o.replace {
				return usageError{errors.New("--replace-pinned needs --replace")}
			}
			return runBench(commandContext(cmd), deps, args[0], o, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&o.json, "json", false, "print the result as JSON")
	cmd.Flags().BoolVar(&o.replace, "replace", false, "unload the loaded model first, after its replies end")
	cmd.Flags().BoolVar(&o.replacePinned, "replace-pinned", false, "with --replace, also when the loaded model is pinned")
	cmd.Flags().StringVar(&o.recipe, "recipe", "", "measure the model with this recipe of it")
	_ = cmd.RegisterFlagCompletionFunc("recipe", completeBenchRecipes(deps.serveDeps))
	cmd.AddCommand(newBenchListCmd(deps))
	return cmd
}

// completeBenchRecipes completes the recipes of the MODEL that the command
// names, which is its first argument. It has the rule of completeRecipes: the
// recipe names of the model, and no file.
func completeBenchRecipes(deps *serveDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) == 0 {
			return nil, directive
		}
		return recipeEntries(commandContext(cmd), deps, args[0]), directive
	}
}

// newBenchListCmd builds spork bench list.
func newBenchListCmd(deps *benchDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the saved benchmarks",
		Long: "List the benchmark that runs, if any, and the saved ones, newest first, with their IDs.\n" +
			"Spork must be running. DECODE SPEED is the median over the generation cases.",
		Args:              usageArgs(0, 0),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBenchList(commandContext(cmd), deps, asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the benchmarks as JSON")
	return cmd
}

// benchLook is one look at a benchmark. held says that the daemon still holds
// the run: it measures, or its file is not written yet.
type benchLook struct {
	run  apitypes.BenchRun
	held bool
}

// runBench loads the model when it is not loaded, starts a benchmark, follows
// it, and prints the saved result.
func runBench(ctx context.Context, deps *benchDeps, arg string, o benchOptions, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.bench(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	model, recipe, err := chooseModel(ctx, api, arg, o.recipe)
	if err != nil {
		return err
	}
	// This look comes before the load: a swap would end the benchmark of
	// another client.
	list, err := bounded(ctx, api.BenchList)
	if err != nil {
		return apiError(err)
	}
	if r := list.Running; r != nil {
		return serveError{exit: exitRefused, code: apitypes.CodeBenchBusy, message: fmt.Sprintf(
			"A benchmark of %s runs already: %s. Wait until it ends, or cancel it on the Bench page of the workbench.",
			benchModel(r.Target), plain(r.ID))}
	}

	inst, err := benchInstance(ctx, deps, api, model, recipe, o, stderr)
	if err != nil {
		return err
	}

	// One source of interrupts serves the start, the wait and the cancel, so
	// no Ctrl+C between them ends the process with the benchmark running.
	interrupts, stop := deps.interrupts()
	defer stop()
	source := func() (<-chan struct{}, func()) { return interrupts, func() {} }

	run, err := bounded(ctx, api.StartBench)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The benchmark may have started. See spork bench list.")
		}
		return apiError(err)
	}
	if run.Target.InstanceID != inst.ID {
		// A run that has ended already is canceled as far as this command goes:
		// its end is the model change that the message names.
		if _, cerr := bounded(ctx, func(c context.Context) (apitypes.BenchRun, error) {
			return api.CancelBench(c, run.ID)
		}); cerr != nil {
			var ce *client.Error
			if !errors.As(cerr, &ce) || ce.Code != apitypes.CodeBenchNotRunning {
				return benchCancelFailed(run.ID, cerr)
			}
		}
		return serveError{exit: exitFailed, code: apitypes.BenchFailureModelChanged,
			message: "The loaded model changed before the benchmark started, so the command canceled the benchmark. Run the command again."}
	}

	fmt.Fprintf(stderr, "Measuring %s with %s. Ctrl+C cancels the benchmark.\n", benchModel(run.Target), benchEngine(run.Target))
	show := &progressWriter{w: stderr, terminal: deps.isTerminal(stderr)}
	look, err := pollJob(ctx, jobPoll[benchLook]{
		interrupts: source,
		every:      deps.every,
		read:       func(c context.Context) (benchLook, error) { return lookAtBench(c, api, run.ID) },
		show: func(l benchLook) bool {
			if l.held {
				show.show(benchProgress(l.run))
			}
			return !l.held
		},
		busy: func() {
			if show.terminal {
				show.show("Spork is busy. Still waiting.")
			}
		},
	}, benchLook{run: run, held: true})
	show.clear()
	if errors.Is(err, errWaitInterrupted) {
		return cancelBench(api, source, run.ID, o.json, stdout)
	}
	if err != nil {
		return benchWaitError(run.ID, err)
	}
	return printBench(stdout, look.run, o.json)
}

// benchInstance returns the ready instance that the benchmark measures. It
// loads the model by the rules of spork load when it is not ready.
func benchInstance(ctx context.Context, deps *benchDeps, api benchAPI, model modelRef, recipe string, o benchOptions, stderr io.Writer) (apitypes.Instance, error) {
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apitypes.Instance{}, apiError(err)
	}
	if inst, ok := findLoad(fleet, model.ID, recipe); ok && inst.State == apitypes.InstanceReady {
		return inst, nil
	}
	load := loadOptions{recipe: recipe, replace: o.replace, replacePinned: o.replacePinned, offerReplace: true}
	// Standard output holds only the result of the benchmark.
	if err := loadModel(ctx, deps.serveDeps, api, model, load, stderr, stderr); err != nil {
		return apitypes.Instance{}, err
	}
	return readyInstance(ctx, api, model, recipe)
}

// lookAtBench reads the run from the list while the daemon holds it, and from
// its file after that. So the last look is the saved record.
func lookAtBench(ctx context.Context, api benchAPI, id string) (benchLook, error) {
	list, err := api.BenchList(ctx)
	if err != nil {
		return benchLook{}, err
	}
	if r := list.Running; r != nil && r.ID == id {
		return benchLook{run: *r, held: true}, nil
	}
	run, err := api.BenchByID(ctx, id)
	if err != nil {
		return benchLook{}, err
	}
	return benchLook{run: run}, nil
}

// benchProgress is the line of progress of a benchmark.
func benchProgress(run apitypes.BenchRun) string {
	p := run.Progress
	switch {
	case run.State != apitypes.BenchRunning:
		return "Saving the result"
	case p.Run == 0:
		return fmt.Sprintf("Step %d of %d: warm-up, not counted", p.Step, p.Steps)
	}
	return fmt.Sprintf("Step %d of %d: %s, run %d of %d", p.Step, p.Steps, plain(p.Case), p.Run, p.Runs)
}

// cancelBench cancels the benchmark after a Ctrl+C and waits for the answer. A
// second Ctrl+C ends that wait.
func cancelBench(api benchAPI, source func() (<-chan struct{}, func()), id string, asJSON bool, stdout io.Writer) error {
	ictx, done := untilInterrupt(context.Background(), source)
	defer done()
	run, err := bounded(ictx, func(c context.Context) (apitypes.BenchRun, error) {
		return api.CancelBench(c, id)
	})
	if err != nil {
		var ce *client.Error
		switch {
		case ictx.Err() != nil:
			return benchInterrupted(fmt.Sprintf(
				"Stopped waiting. Spork did not confirm the cancel of the benchmark %s. See spork bench list.", plain(id)))
		case errors.As(err, &ce) && ce.Code == apitypes.CodeBenchNotRunning:
			return benchHadEnded(id)
		}
		return benchCancelFailed(id, err)
	}
	if asJSON {
		if err := writeJSON(stdout, benchDocOf(run)); err != nil {
			return err
		}
	}
	if run.State != apitypes.BenchCancelled {
		return benchHadEnded(id)
	}
	return benchInterrupted(fmt.Sprintf("Canceled the benchmark %s.", plain(id)))
}

// benchInterrupted is the end of a benchmark command after a Ctrl+C.
func benchInterrupted(message string) error {
	return serveError{exit: exitInterrupted, code: codeInterrupted, message: message}
}

// benchHadEnded is the end of a Ctrl+C that came after the last request.
func benchHadEnded(id string) error {
	return benchInterrupted(fmt.Sprintf("The benchmark %s had ended before the cancel. See spork bench list.", plain(id)))
}

// benchCancelFailed is the error of a cancel that Spork did not confirm. The
// exit code is 3 when Spork is stopped, and 4 when it gives no answer.
func benchCancelFailed(id string, err error) error {
	exit, code := exitFailed, codeNoAnswer
	var se serveError
	if errors.As(apiError(err), &se) {
		exit, code = se.exit, se.code
	}
	message := fmt.Sprintf("Could not cancel the benchmark %s. It may go on. See spork bench list, or cancel it on the Bench page of the workbench.", plain(id))
	if exit == exitNotRunning {
		message = fmt.Sprintf("Spork is not running, so the command could not cancel the benchmark %s.", plain(id))
	}
	return serveError{exit: exit, code: code, message: message}
}

// benchWaitError is the error of a wait that ended without the saved record.
func benchWaitError(id string, err error) error {
	var ce *client.Error
	switch {
	case errors.Is(err, client.ErrNotRunning):
		return serveError{exit: exitNotRunning, code: codeNotRunning,
			message: fmt.Sprintf("Spork stopped during the benchmark %s.", plain(id))}
	case errors.As(err, &ce) && ce.Code == apitypes.CodeBenchNotFound:
		return serveError{exit: exitFailed, code: apitypes.CodeBenchNotFound,
			message: fmt.Sprintf("The benchmark %s ended, and Spork has no saved result of it. The log of the daemon can hold the reason.", plain(id))}
	}
	return apiError(err)
}

// benchFailure is the error of a benchmark that did not finish. It never
// prints the message of the record, which can hold words of the engine
// (D1608-2).
func benchFailure(run apitypes.BenchRun) error {
	id := plain(run.ID)
	code := string(run.State)
	if run.Failure != nil && run.Failure.Code != "" {
		code = plain(run.Failure.Code)
	}
	message := fmt.Sprintf("The benchmark %s did not finish. The Bench page of the workbench shows the reason.", id)
	switch code {
	case apitypes.BenchFailureCancelled:
		message = fmt.Sprintf("The benchmark %s was canceled before it ended.", id)
	case apitypes.BenchFailureModelChanged:
		message = fmt.Sprintf("The loaded model changed during the benchmark %s, so it stopped. Run the command again.", id)
	case apitypes.BenchFailureRequest:
		message = fmt.Sprintf("The benchmark %s failed: the model did not answer a request as it should. The Bench page of the workbench shows the reason.", id)
	}
	return serveError{exit: exitFailed, code: code, message: message}
}

// benchModel is the name of the model of a benchmark, as people read it.
func benchModel(t apitypes.BenchTarget) string {
	if t.ModelName != "" {
		return plain(t.ModelName)
	}
	return plain(t.Model)
}

// benchEngine is the engine of a benchmark with its version, when Spork knows
// the version.
func benchEngine(t apitypes.BenchTarget) string {
	if t.EngineVersion == "" {
		return plain(t.EngineName)
	}
	return plain(t.EngineName) + " " + plain(t.EngineVersion)
}

// benchCaseDoc is one case of a benchmark in the JSON. Each number is the
// median of the measured requests, or null.
type benchCaseDoc struct {
	ID                    string   `json:"id"`
	Kind                  string   `json:"kind"`
	PromptWords           int      `json:"prompt_words"`
	MaxTokens             int      `json:"max_tokens"`
	Requests              int      `json:"requests"`
	TTFTSeconds           *float64 `json:"ttft_seconds"`
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second"`
	PromptTokensPerSecond *float64 `json:"prompt_tokens_per_second"`
}

// benchDoc is the JSON of spork bench. It is the CLI's own shape. It holds no
// value of a launch setting and no text of the engine (D1608-2).
type benchDoc struct {
	ID            string     `json:"id"`
	State         string     `json:"state"`
	FailureCode   *string    `json:"failure_code"` // null for a finished run
	StartedAt     time.Time  `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at"`
	Model         string     `json:"model"`
	ModelName     string     `json:"model_name"`
	Engine        string     `json:"engine"`
	EngineVersion string     `json:"engine_version"`
	ContextLength int        `json:"context_length"`
	Suite         string     `json:"suite"`
	// Runs is the number of measured requests that each case plans.
	Runs  int            `json:"runs"`
	Cases []benchCaseDoc `json:"cases"`
}

// benchDocOf returns the JSON shape of a run.
func benchDocOf(run apitypes.BenchRun) benchDoc {
	d := benchDoc{
		ID: run.ID, State: string(run.State), StartedAt: run.StartedAt, EndedAt: run.EndedAt,
		Model: run.Target.Model, ModelName: run.Target.ModelName,
		Engine: run.Target.EngineName, EngineVersion: run.Target.EngineVersion,
		ContextLength: run.Target.ContextLength, Suite: run.Suite, Runs: run.Settings.Runs,
		Cases: []benchCaseDoc{},
	}
	if run.Failure != nil {
		d.FailureCode = optString(run.Failure.Code)
	}
	for _, c := range run.Cases {
		d.Cases = append(d.Cases, benchCaseDoc{
			ID: c.ID, Kind: string(c.Kind), PromptWords: c.PromptWords, MaxTokens: c.MaxTokens, Requests: len(c.Samples),
			TTFTSeconds: c.Median.TTFTSeconds, DecodeTokensPerSecond: c.Median.DecodeTokensPerSecond,
			PromptTokensPerSecond: c.Median.PromptTokensPerSecond,
		})
	}
	return d
}

// benchNumber writes a number of a benchmark, or "-" for one that was not
// measured. The formats are the ones of the device report.
func benchNumber(format string, v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf(format, *v)
}

// benchPromptSpeed writes a prompt speed as a whole number.
func benchPromptSpeed(v *float64) string {
	if v == nil {
		return "-"
	}
	return tokensText(int64(math.Round(*v))) + " tok/s"
}

// printBench prints the saved record. A run that did not finish prints its
// JSON, and no table, and ends with an error.
func printBench(stdout io.Writer, run apitypes.BenchRun, asJSON bool) error {
	if asJSON {
		if err := writeJSON(stdout, benchDocOf(run)); err != nil {
			return err
		}
	}
	if run.State != apitypes.BenchDone {
		return benchFailure(run)
	}
	if asJSON {
		return nil
	}
	t := run.Target
	head := benchModel(t) + " with " + benchEngine(t)
	if t.ContextLength > 0 {
		head += ", context " + tokensText(int64(t.ContextLength)) + " tokens"
	}
	fmt.Fprintf(stdout, "%s\n\n", head)
	tw := newTable(stdout)
	fmt.Fprintln(tw, "CASE\tFIRST TOKEN\tDECODE SPEED\tPROMPT SPEED")
	for _, c := range run.Cases {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", plain(c.ID), benchNumber("%.2f s", c.Median.TTFTSeconds),
			benchNumber("%.1f tok/s", c.Median.DecodeTokensPerSecond), benchPromptSpeed(c.Median.PromptTokensPerSecond))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(stdout, "\nEach value is the median of %d requests. The warm-up does not count.\nBenchmark: %s\n"+
		"Make a device report with it: spork report --run %s\n", run.Settings.Runs, plain(run.ID), plain(run.ID))
	return err
}

// benchEntry is one benchmark of spork bench list in the JSON.
type benchEntry struct {
	ID            string    `json:"id"`
	State         string    `json:"state"`
	StartedAt     time.Time `json:"started_at"`
	Model         string    `json:"model"`
	ModelName     string    `json:"model_name"`
	Engine        string    `json:"engine"`
	EngineVersion string    `json:"engine_version"`
	// DecodeTokensPerSecond is null for a benchmark that runs.
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second"`
}

// runBenchList prints the benchmark that the daemon holds and the saved ones.
func runBenchList(ctx context.Context, deps *benchDeps, asJSON bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.bench(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()
	list, err := bounded(ctx, api.BenchList)
	if err != nil {
		return apiError(err)
	}
	rows := list.Results
	if r := list.Running; r != nil {
		held := apitypes.BenchSummary{ID: r.ID, State: r.State, StartedAt: r.StartedAt, Target: r.Target}
		rows = append([]apitypes.BenchSummary{held}, rows...)
	}
	if asJSON {
		entries := make([]benchEntry, 0, len(rows))
		for _, r := range rows {
			entries = append(entries, benchEntry{ID: r.ID, State: string(r.State), StartedAt: r.StartedAt,
				Model: r.Target.Model, ModelName: r.Target.ModelName, Engine: r.Target.EngineName,
				EngineVersion: r.Target.EngineVersion, DecodeTokensPerSecond: r.DecodeTokensPerSecond})
		}
		return writeJSON(stdout, map[string][]benchEntry{"benchmarks": entries})
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(stdout, "No benchmark is saved. Run one with spork bench MODEL.")
		return err
	}
	tw := newTable(stdout)
	fmt.Fprintln(tw, "ID\tSTARTED\tMODEL\tENGINE\tSTATE\tDECODE SPEED")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", plain(r.ID), r.StartedAt.Local().Format(time.DateTime),
			benchModel(r.Target), benchEngine(r.Target), plain(string(r.State)), benchNumber("%.1f tok/s", r.DecodeTokensPerSecond))
	}
	return tw.Flush()
}
