package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// exitWontFit is the exit code of spork fit for a model that will not fit
// (D1607).
const exitWontFit = 8

// codeFitLabelUnknown is the stable code of a verdict whose label this command
// does not know, as from a newer daemon.
const codeFitLabelUnknown = "fit_label_unknown"

const (
	// fitSettlingWait is the wait between two asks while the daemon has no
	// memory reading, and fitSettlingAsks the most asks. The workbench uses
	// the same numbers.
	fitSettlingWait = 3 * time.Second
	fitSettlingAsks = 6
)

// fitAPI is what spork fit asks of the daemon. It has no method that starts
// or stops an instance, so the command cannot send such a request.
type fitAPI interface {
	fitReader
	Fit(ctx context.Context, model string, options map[string]any) (apitypes.FitAnswer, error)
	Models(ctx context.Context) ([]apitypes.Model, error)
	Fleet(ctx context.Context) ([]apitypes.Instance, error)
	FleetPolicy(ctx context.Context) (apitypes.FleetPolicy, error)
	Close()
}

// fitDeps are the parts of spork fit that tests replace.
type fitDeps struct {
	// serve completes the model names, as for spork load, and gives the layout.
	serve *serveDeps
	api   func(config.Layout) (fitAPI, error)
	// sleep waits, or returns the error of a context that ends first.
	sleep func(ctx context.Context, d time.Duration) error
	// system is the operating system whose words the command prints: a value
	// of runtime.GOOS.
	system string
}

// defaultFitDeps returns the real dependencies.
func defaultFitDeps() *fitDeps {
	return &fitDeps{
		serve: defaultServeDeps(),
		api: func(layout config.Layout) (fitAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		sleep:  sleepFor,
		system: runtime.GOOS,
	}
}

// sleepFor waits for d, or returns the error of a context that ends first.
func sleepFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// fitOptions are the flags of spork fit.
type fitOptions struct {
	all, details, json bool
	recipe             string
}

// check reports the wrong uses of the flags and the arguments. recipeSet says
// that --recipe was given, even with an empty value.
func (o fitOptions) check(args int, recipeSet bool) error {
	switch {
	case o.all && args > 0:
		return usageError{errors.New("fit takes a MODEL or --all, and not both")}
	case o.all && recipeSet:
		return usageError{errors.New("--recipe needs a MODEL")}
	case o.all && o.details:
		return usageError{errors.New("--details needs a MODEL")}
	case !o.all && args == 0 && recipeSet:
		return usageError{errors.New("--recipe needs a MODEL")}
	case !o.all && args == 0 && o.details:
		return usageError{errors.New("--details needs a MODEL")}
	case !o.all && args == 0:
		return usageError{errors.New("fit needs a MODEL or --all")}
	case recipeSet && o.recipe == "":
		return usageError{errors.New("--recipe needs a name")}
	}
	return nil
}

// newFitCmd builds spork fit.
func newFitCmd(deps *fitDeps) *cobra.Command {
	if deps == nil {
		deps = defaultFitDeps()
	}
	var o fitOptions
	cmd := &cobra.Command{
		Use:   "fit [MODEL] [--all]",
		Short: "Say whether a model fits before a load",
		Long: "Say whether a model fits this machine, with the launch settings that a load would use.\n" +
			"The command loads nothing and unloads nothing. Spork must be running.\n\n" +
			"MODEL is matched as in spork load. To check a recipe, pass --recipe NAME or MODEL:NAME.\n\n" +
			"Exit codes:\n" +
			"  0  the model fits, streams from disk, or is tight, unless the engine does not support it; --all has its list\n" +
			"  1  an error, or Spork has no verdict\n" +
			"  3  Spork is not running\n" +
			"  4  Spork did not answer in time\n" +
			"  5  no model fits the name, or more than one does\n" +
			"  6  Spork refused the request, such as for an unknown recipe, or a model the engine does not support\n" +
			"  8  the model will not fit, unless the engine does not support it",
		Args:              usageArgs(0, 1),
		ValidArgsFunction: completeModels(deps.serve, libraryRefs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.check(len(args), cmd.Flags().Changed("recipe")); err != nil {
				return err
			}
			ctx := commandContext(cmd)
			if o.all {
				return runFitAll(ctx, deps, o, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			return runFit(ctx, deps, args[0], o, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&o.all, "all", false, "check every installed model")
	cmd.Flags().StringVar(&o.recipe, "recipe", "", "check the fit with this recipe of the model")
	cmd.Flags().BoolVar(&o.details, "details", false, "also print the parts of each limit and where each number comes from")
	cmd.Flags().BoolVar(&o.json, "json", false, "print as JSON")
	return cmd
}

// fitRefs returns the models that a fit can name: every model of the library
// except the files of an unknown kind. A draft is kept, so that the command
// can say why it is refused.
func fitRefs(models []apitypes.Model) []modelRef {
	var refs []modelRef
	for _, m := range models {
		if m.Kind == apitypes.ModelKindOther {
			continue
		}
		refs = append(refs, modelRef{ID: m.ID, Name: m.Name, Draft: m.Kind == apitypes.ModelKindDraft})
	}
	return refs
}

// fitModelsOf returns the models that --all lists: no drafts and no files of
// an unknown kind, as on the Models page.
func fitModelsOf(models []apitypes.Model) []apitypes.Model {
	var out []apitypes.Model
	for _, m := range models {
		if m.Kind == apitypes.ModelKindOther || m.Kind == apitypes.ModelKindDraft {
			continue
		}
		out = append(out, m)
	}
	return out
}

// fitSettings reads the launch settings of the model. A model whose engine
// has no copy has no settings: the command then checks the fit without them,
// as a start does. With a recipe, the settings are needed, so the error stays.
func fitSettings(ctx context.Context, api fitAPI, model, recipe string) (apitypes.ModelSettingsResponse, bool, error) {
	s, err := bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
		return api.ModelSettings(c, model)
	})
	if err != nil {
		var ce *client.Error
		if recipe == "" && errors.As(err, &ce) && ce.Code == apitypes.CodeEngineUnknown {
			return apitypes.ModelSettingsResponse{}, false, nil
		}
		return apitypes.ModelSettingsResponse{}, false, apiError(err)
	}
	return s, true, nil
}

// recipeNamed returns the recipe with the name.
func recipeNamed(recipes []apitypes.LaunchRecipe, name string) (apitypes.LaunchRecipe, bool) {
	for _, r := range recipes {
		if r.Name == name {
			return r, true
		}
	}
	return apitypes.LaunchRecipe{}, false
}

// unknownRecipe is the refusal for a recipe that the model does not have. It
// lists the recipes of the model, one on each line.
func unknownRecipe(name, recipe string, recipes []apitypes.LaunchRecipe) error {
	detail := "\nThe model has no saved recipes."
	if len(recipes) > 0 {
		var b strings.Builder
		b.WriteString("\nSaved recipes:")
		for _, r := range recipes {
			b.WriteString("\n  " + plain(r.Name))
		}
		detail = b.String()
	}
	return serveError{exit: exitRefused, code: apitypes.CodeRecipeNotFound,
		message: fmt.Sprintf("%s has no recipe %q.", name, recipe), detail: detail}
}

// fitCallError turns an error of the fit request. A recipe with a setting that
// the engine no longer takes gets a message of its own: the message of the
// daemon speaks of a save, and this command only checks.
func fitCallError(err error, recipe, name string) error {
	var ce *client.Error
	if recipe != "" && errors.As(err, &ce) && ce.Code == apitypes.CodeOptionValueInvalid {
		key, _ := ce.Detail["key"].(string)
		return serveError{exit: exitRefused, code: apitypes.CodeOptionValueInvalid,
			message: fmt.Sprintf("The recipe %q of %s holds a setting that the engine no longer takes: %s. Spork cannot check its fit. Save the recipe again without it.", recipe, name, plain(key))}
	}
	return apiError(err)
}

// untilSettled asks until the answer is no longer settling, or until
// fitSettlingAsks asks have been made. It says once on stderr that it waits.
// ask bounds each of its own calls. The context ends at a Ctrl+C, and then the
// wait ends with interruptedFit.
func untilSettled[T any](ctx context.Context, deps *fitDeps, stderr io.Writer, ask func(context.Context) (T, error), settling func(T) bool) (T, error) {
	var got T
	for n := 1; ; n++ {
		var err error
		got, err = ask(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return got, interruptedFit()
			}
			return got, err
		}
		if !settling(got) || n >= fitSettlingAsks {
			return got, nil
		}
		if n == 1 {
			fmt.Fprintln(stderr, "Waiting for a memory reading.")
		}
		if err := deps.sleep(ctx, fitSettlingWait); err != nil {
			return got, interruptedFit()
		}
	}
}

// interruptedFit is the end of a wait for a memory reading that a Ctrl+C
// stopped. The command has changed nothing, so it says so.
func interruptedFit() error {
	return serveError{exit: exitInterrupted, code: codeInterrupted,
		message: "Stopped waiting for a memory reading. Spork changed nothing."}
}

// waitContext returns the context of a wait that a Ctrl+C ends, and the
// function that releases the interrupt.
func waitContext(ctx context.Context, deps *fitDeps) (context.Context, func()) {
	return untilInterrupt(ctx, deps.serve.interrupts)
}

// answerSettling reports whether a fit answer waits for a memory reading.
func answerSettling(a apitypes.FitAnswer) bool {
	return a.Unavailable != nil && *a.Unavailable == apitypes.FitUnavailableMachineSettling
}

// listSettling reports whether a list of labels waits for a memory reading.
func listSettling(l apitypes.FitListResponse) bool {
	for _, e := range l.Models {
		if e.Unavailable != nil && *e.Unavailable == apitypes.FitUnavailableMachineSettling {
			return true
		}
	}
	return false
}

// loadedNow returns the instance that holds the place: the ready one, or else
// one that is queued, starts or loads. An instance that stops or has failed
// does not count.
func loadedNow(fleet []apitypes.Instance) (apitypes.Instance, bool) {
	var best apitypes.Instance
	found := false
	for _, in := range fleet {
		switch in.State {
		case apitypes.InstanceReady:
			return in, true
		case apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading:
			if !found {
				best, found = in, true
			}
		}
	}
	return best, found
}

// unloads reports whether a load of the model with the recipe unloads the
// instance. A load with no recipe takes the loaded model as it is (D1440-2).
func unloads(in apitypes.Instance, model, recipe string) bool {
	return in.Model != model || (recipe != "" && in.Recipe != recipe)
}

// verdictLabel returns the label of an answer, or "" when there is no verdict
// or the label is not one that this command knows.
func verdictLabel(a apitypes.FitAnswer) string {
	if a.Verdict == nil {
		return ""
	}
	label := string(a.Verdict.Label)
	if _, ok := fitLabelWords[label]; !ok {
		return ""
	}
	return label
}

// noVerdictError is the error of an answer with no verdict. It has the code
// of the reason, or the code of an unknown label.
func noVerdictError(a apitypes.FitAnswer, system string) error {
	if a.Unavailable != nil {
		code := string(*a.Unavailable)
		return serveError{exit: ExitError, code: code,
			message: fitText(fitUnavailableLines, code, system, fitLines["unknown.line"])}
	}
	return serveError{exit: ExitError, code: codeFitLabelUnknown, message: fitLines["unknown.line"].on(system)}
}

// fitSettingRow is one launch setting of a load: its key, its value and the
// source of the value, as the daemon names it.
type fitSettingRow struct {
	Key    string `json:"key"`
	Value  any    `json:"value"`
	Source string `json:"source"`
}

// settingRows returns the launch settings of a load. Without a recipe they
// are what a start sends. With one, they are the options of the recipe, plus
// the full context when the recipe names none (D1440).
func settingRows(s apitypes.ModelSettingsResponse, recipe *apitypes.LaunchRecipe) []fitSettingRow {
	rows := make([]fitSettingRow, 0)
	if recipe == nil {
		for _, e := range s.Effective {
			rows = append(rows, fitSettingRow{Key: e.Key, Value: e.Value, Source: e.Source})
		}
		return rows
	}
	for k, v := range recipe.Options {
		rows = append(rows, fitSettingRow{Key: k, Value: v, Source: "recipe"})
	}
	if _, held := recipe.Options[s.ContextKey]; s.ContextKey != "" && !held && s.ContextDefault > 0 {
		rows = append(rows, fitSettingRow{Key: s.ContextKey, Value: s.ContextDefault, Source: "default_context"})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	return rows
}

// fitLoadedDoc is the loaded instance in the JSON of one model.
type fitLoadedDoc struct {
	Instance  string  `json:"instance"`
	Model     string  `json:"model"`
	ModelName string  `json:"model_name"`
	Recipe    *string `json:"recipe"`
	Pinned    *bool   `json:"pinned"`
}

// fitDocument is the JSON of spork fit for one model.
type fitDocument struct {
	Model       string               `json:"model"`
	ModelName   string               `json:"model_name"`
	Engine      string               `json:"engine"`
	Recipe      *string              `json:"recipe"`
	SizeBytes   int64                `json:"size_bytes"`
	Label       *string              `json:"label"`
	Unavailable *string              `json:"unavailable"`
	Basis       *string              `json:"basis"`
	Verdict     *apitypes.FitVerdict `json:"verdict"`
	Shown       *apitypes.FitShown   `json:"shown"`
	Settings    []fitSettingRow      `json:"settings"`
	Loaded      *fitLoadedDoc        `json:"loaded"`
	Unloads     bool                 `json:"unloads"`
	Unsupported bool                 `json:"unsupported"`
}

// optString returns a pointer to s, or nil when s is empty.
func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// fitShow is what the words of one model are made from.
type fitShow struct {
	system string
	// name is the name of the model, as people read it.
	name   string
	recipe string
	// modelID is the ID of the model that the command checks.
	modelID     string
	answer      apitypes.FitAnswer
	size        int64
	unsupported string
	// loaded is the instance that holds the place, or nil.
	loaded  *apitypes.Instance
	unloads bool
	// pinned is the pin of the loaded model, or nil when the policy is unknown.
	pinned *bool
	// settings are the launch settings, or nil when they are not known.
	settings []fitSettingRow
	details  bool
}

// runFit prints the fit of one model, and ends with the code of its label.
func runFit(ctx context.Context, deps *fitDeps, arg string, o fitOptions, stdout, stderr io.Writer) error {
	layout, err := deps.serve.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	models, err := bounded(ctx, api.Models)
	if err != nil {
		return apiError(err)
	}
	ref, recipe, err := matchModelRecipe(fitRefs(models), arg, o.recipe)
	if err != nil {
		return err
	}
	name := displayRef(ref)
	if ref.Draft {
		return serveError{exit: exitRefused, code: apitypes.CodeModelIsDraft,
			message: fmt.Sprintf("%s is a draft model for speculative decoding. It runs only beside another model, so Spork does not load it alone.", name)}
	}

	settings, known, err := fitSettings(ctx, api, ref.ID, recipe)
	if err != nil {
		return err
	}
	var chosen *apitypes.LaunchRecipe
	var options map[string]any
	if recipe != "" {
		r, ok := recipeNamed(settings.Recipes, recipe)
		if !ok {
			return unknownRecipe(name, recipe, settings.Recipes)
		}
		chosen = &r
		options = r.Options
	}

	wctx, release := waitContext(ctx, deps)
	defer release()
	answer, err := untilSettled(wctx, deps, stderr, func(c context.Context) (apitypes.FitAnswer, error) {
		a, err := bounded(c, func(cc context.Context) (apitypes.FitAnswer, error) {
			return api.Fit(cc, ref.ID, options)
		})
		if err != nil {
			return a, fitCallError(err, recipe, name)
		}
		return a, nil
	}, answerSettling)
	if err != nil {
		return err
	}

	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apiError(err)
	}
	var policy *apitypes.FleetPolicy
	if p, err := bounded(ctx, api.FleetPolicy); err == nil {
		policy = &p
	}
	inst, hasLoaded := loadedNow(fleet)
	swap := hasLoaded && unloads(inst, ref.ID, recipe)
	var pinned *bool
	if hasLoaded && policy != nil {
		p := slices.Contains(policy.Pinned, inst.Model)
		pinned = &p
	}

	byID := modelsByID(models)
	m := byID[ref.ID]
	label := verdictLabel(answer)
	show := fitShow{
		system:      deps.system,
		name:        name,
		recipe:      recipe,
		modelID:     ref.ID,
		answer:      answer,
		size:        m.SizeBytes,
		unsupported: unsupportedMessage(m),
		unloads:     swap,
		pinned:      pinned,
		details:     o.details,
	}
	var settingsDoc []fitSettingRow
	if known {
		settingsDoc = settingRows(settings, chosen)
		show.settings = settingsDoc
	}
	var loadedDoc *fitLoadedDoc
	if hasLoaded {
		loadedDoc = &fitLoadedDoc{Instance: inst.ID, Model: inst.Model, ModelName: inst.ModelName,
			Recipe: optString(inst.Recipe), Pinned: pinned}
		show.loaded = &inst
	}
	if o.json {
		doc := fitDocument{
			Model:       ref.ID,
			ModelName:   ref.Name,
			Engine:      answer.Engine,
			Recipe:      optString(recipe),
			SizeBytes:   m.SizeBytes,
			Verdict:     answer.Verdict,
			Shown:       answer.Shown,
			Settings:    settingsDoc,
			Loaded:      loadedDoc,
			Unloads:     swap,
			Label:       optString(label),
			Unavailable: unavailableOpt(answer.Unavailable),
			Basis:       basisOpt(answer.Basis),
			Unsupported: m.Unsupported != nil,
		}
		if err := writeJSON(stdout, doc); err != nil {
			return err
		}
	}
	// The engine cannot load this model, whatever the memory says. A load
	// refuses it with the same code (D1635).
	if show.unsupported != "" {
		if !o.json && label != "" {
			writeFit(stdout, show)
		}
		return serveError{exit: exitRefused, code: apitypes.CodeModelNotSupported, message: plain(show.unsupported)}
	}
	if label == "" {
		return noVerdictError(answer, deps.system)
	}
	if !o.json {
		writeFit(stdout, show)
	}
	if label == string(apitypes.FitLabelWillNotFit) {
		return exitError(exitWontFit)
	}
	return nil
}

// displayRef returns the name of a model for people, or its ID when it has
// no name.
func displayRef(ref modelRef) string {
	if ref.Name != "" {
		return plain(ref.Name)
	}
	return plain(ref.ID)
}

// modelsByID indexes the models by ID.
func modelsByID(models []apitypes.Model) map[string]apitypes.Model {
	out := make(map[string]apitypes.Model, len(models))
	for _, m := range models {
		out[m.ID] = m
	}
	return out
}

// unsupportedMessage returns the message of a model that the engine copy
// cannot load, or "" when it can.
func unsupportedMessage(m apitypes.Model) string {
	if m.Unsupported == nil {
		return ""
	}
	return m.Unsupported.Message
}

// unavailableOpt returns the code of an unavailable answer, or nil.
func unavailableOpt(u *apitypes.FitUnavailable) *string {
	if u == nil {
		return nil
	}
	s := string(*u)
	return &s
}

// basisOpt returns the basis of an answer, or nil.
func basisOpt(b *apitypes.FitBasis) *string {
	if b == nil {
		return nil
	}
	s := string(*b)
	return &s
}

// writeFit prints the verdict of one model for people.
func writeFit(w io.Writer, s fitShow) {
	v := s.answer.Verdict
	sys := s.system
	head := s.name
	if s.recipe != "" {
		head += ", recipe " + plain(s.recipe)
	}
	label := string(v.Label)
	fmt.Fprintf(w, "%s: %s\n", head, fitText(fitLabelWords, label, sys, fitLines["unknown"]))

	shown := apitypes.FitShown{}
	if s.answer.Shown != nil {
		shown = *s.answer.Shown
	}
	room := func() {
		if shown.Tokens != nil {
			fmt.Fprintln(w, fitSays(sys, "room", "{tokens}", tokensText(*shown.Tokens)))
		}
	}
	nextStep := func() {
		if shown.NextStep != nil {
			fmt.Fprintln(w, fitSays(sys, "nextStep")+" "+stepText(sys, shown))
		}
	}
	switch v.Label {
	case apitypes.FitLabelFits:
		fmt.Fprintln(w, fitSays(sys, "fits"))
		room()
	case apitypes.FitLabelStreams:
		fmt.Fprintln(w, fitSays(sys, "streams", "{size}", bytesText(v.StreamedBytes)))
		room()
		nextStep()
	default:
		if v.Label == apitypes.FitLabelTight {
			fmt.Fprintln(w, fitSays(sys, "tight"))
		} else {
			fmt.Fprintln(w, fitSays(sys, "willNotFit"))
		}
		if text, ok := explanation(sys, v, shown); ok {
			fmt.Fprintln(w, text)
		}
		nextStep()
		for _, line := range longestLines(sys, v.LargestContext, false) {
			fmt.Fprintln(w, line)
		}
		if v.Label == apitypes.FitLabelWillNotFit {
			if s.unloads {
				fmt.Fprintln(w, "Spork refuses to replace the loaded model with this one. To try the load, unload the loaded model first.")
			} else if s.unsupported == "" {
				// A model that the engine does not support does not load beside
				// the model, so the sentence that says it can be loaded is left out.
				fmt.Fprintln(w, fitSays(sys, "besideLoad"))
			}
		}
	}

	fmt.Fprintf(w, "Model size: %s\n", sizeWord(sys, s.size))
	if shown.ContextTokens != nil {
		fmt.Fprintln(w, fitSays(sys, "trail.context", "{tokens}", tokensText(*shown.ContextTokens)))
	}
	if s.answer.Basis != nil {
		fmt.Fprintln(w, fitText(fitBasisLines, string(*s.answer.Basis), sys, fitLines["unknown.line"]))
	}
	if s.loaded != nil {
		for _, line := range loadedLines(s) {
			fmt.Fprintln(w, line)
		}
	}

	if len(v.Limits) > 0 {
		fmt.Fprintln(w)
		writeLimits(w, sys, v.Limits)
	}
	if s.details {
		writeDetails(w, sys, v)
	}
	if s.settings != nil {
		fmt.Fprintln(w)
		writeFitSettings(w, sys, s.settings)
	}
}

// explanation returns the sentence that explains a tight or a refused label:
// the reason, or else the sentence of the binding limit.
func explanation(sys string, v *apitypes.FitVerdict, shown apitypes.FitShown) (string, bool) {
	if shown.Reason != nil {
		return fitText(fitReasonLines, string(*shown.Reason), sys, fitLines["unknown.line"]), true
	}
	if shown.Limit == nil {
		return "", false
	}
	status := "over"
	for _, l := range v.Limits {
		if l.Code == *shown.Limit {
			status = string(l.Status)
			break
		}
	}
	return fitText(fitLimitLines, string(*shown.Limit)+"."+status, sys, fitLines["unknown.line"]), true
}

// stepText returns the words of the next step. A shorter context names its
// tokens; without them, the step is the unknown line, as the page shows it.
func stepText(sys string, shown apitypes.FitShown) string {
	step := string(*shown.NextStep)
	if step != string(apitypes.FitNextStepShorterContext) {
		return fitText(fitStepLines, step, sys, fitLines["unknown.line"])
	}
	if shown.Tokens == nil {
		return fitLines["unknown.line"].on(sys)
	}
	return strings.NewReplacer("{tokens}", tokensText(*shown.Tokens)).Replace(fitText(fitStepLines, step, sys, fitLines["unknown.line"]))
}

// longestLines returns the lines of the longest context of each cache type.
// Without detail, a type with no answer has no line.
func longestLines(sys string, entries []apitypes.FitContext, detail bool) []string {
	var out []string
	for _, e := range entries {
		name := plain(e.KType)
		if e.KType != e.VType {
			name = plain(e.KType) + " / " + plain(e.VType)
		}
		if e.Tokens == nil {
			if detail {
				out = append(out, fitSays(sys, "trail.largestNone", "{type}", name))
			}
			continue
		}
		out = append(out, fitSays(sys, "trail.largest", "{type}", name, "{tokens}", tokensText(*e.Tokens)))
	}
	return out
}

// loadedLines returns the lines about the loaded model: what a load of this
// model does to it.
func loadedLines(s fitShow) []string {
	in := *s.loaded
	loaded := displayName(in)
	var out []string
	if s.answer.Verdict != nil && s.answer.Verdict.Label == apitypes.FitLabelWillNotFit && s.unloads {
		// Spork refuses this replacement (checkReplaceFit), so the loaded model stays.
		return append(out, fmt.Sprintf("Loaded now: %s.", loaded))
	}
	switch {
	case s.unloads && in.Model != s.modelID:
		out = append(out, fmt.Sprintf("Loaded now: %s. A load of %s unloads it first.", loaded, s.name))
	case s.unloads:
		out = append(out, fmt.Sprintf("Loaded now: %s. A load with the recipe %s unloads it first.", s.name, plain(s.recipe)))
	default:
		out = append(out, fmt.Sprintf("%s is loaded now.", s.name))
	}
	if s.unloads && s.pinned != nil && *s.pinned {
		out = append(out, fmt.Sprintf("%s is pinned, so a load on demand does not unload it.", loaded))
	}
	return out
}

// writeLimits prints the table of the limits: the name, the status, the sum
// that the load needs and the capacity.
func writeLimits(w io.Writer, sys string, limits []apitypes.FitLimit) {
	tw := newTable(w)
	fmt.Fprintln(tw, "LIMIT\tSTATUS\tNEEDS\tOF")
	for _, l := range limits {
		of := fitLines["unknown"].on(sys)
		if l.CapacityBytes != nil {
			of = bytesText(*l.CapacityBytes)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
			fitText(fitLimitNames, string(l.Code), sys, fitLines["unknown"]),
			fitText(fitStatusWords, string(l.Status), sys, fitLines["unknown"]),
			bytesText(l.SumBytes), of)
	}
	_ = tw.Flush()
}

// writeDetails prints the parts of each limit, the longest contexts, the plan
// of the engine and the reasons, below the table of the limits.
func writeDetails(w io.Writer, sys string, v *apitypes.FitVerdict) {
	fmt.Fprintln(w)
	for _, l := range v.Limits {
		if _, known := fitLimitNames[string(l.Code)]; !known {
			fmt.Fprintln(w, fitText(fitLimitLines, string(l.Code)+"."+string(l.Status), sys, fitLines["unknown.line"]))
			continue
		}
		fmt.Fprintf(w, "%s: %s\n", fitText(fitLimitNames, string(l.Code), sys, fitLines["unknown"]),
			fitText(fitStatusWords, string(l.Status), sys, fitLines["unknown"]))
		if l.TightAboveBytes != nil {
			fmt.Fprintln(w, fitSays(sys, "trail.tightAbove", "{size}", bytesText(*l.TightAboveBytes)))
		}
		for _, t := range l.Terms {
			label := strings.NewReplacer(
				"{term}", fitText(fitTermWords, string(t.Code), sys, fitLines["unknown"]),
				"{source}", fitText(fitSourceWords, string(t.Source), sys, fitLines["unknown"]),
			).Replace(fitLines["trail.termSource"].on(sys))
			value := fitLines["unknown"].on(sys)
			if t.Bytes != nil {
				value = bytesText(*t.Bytes)
			}
			fmt.Fprintf(w, "  %s: %s\n", label, value)
		}
	}
	for _, line := range longestLines(sys, v.LargestContext, true) {
		fmt.Fprintln(w, line)
	}
	fmt.Fprintln(w, fitText(fitPlanLines, string(v.EnginePlan), sys, fitLines["unknown.line"]))
	for _, r := range v.Reasons {
		fmt.Fprintln(w, fitText(fitReasonLines, string(r), sys, fitLines["unknown.line"]))
	}
}

// writeSettings prints the table of the launch settings of the load.
func writeFitSettings(w io.Writer, sys string, rows []fitSettingRow) {
	if len(rows) == 0 {
		fmt.Fprintln(w, fitSays(sys, "launch.defaults"))
		return
	}
	tw := newTable(w)
	fmt.Fprintln(tw, "SETTING\tVALUE\tFROM")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", plain(r.Key), valueText(r.Value),
			fitText(fitSettingSources, r.Source, sys, fitLines["unknown"]))
	}
	_ = tw.Flush()
}

// runFitAll prints the fit label of every model of the library.
func runFitAll(ctx context.Context, deps *fitDeps, o fitOptions, stdout, stderr io.Writer) error {
	layout, err := deps.serve.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	models, err := bounded(ctx, api.Models)
	if err != nil {
		return apiError(err)
	}
	shown := fitModelsOf(models)
	wctx, release := waitContext(ctx, deps)
	defer release()
	list, err := untilSettled(wctx, deps, stderr, func(c context.Context) (apitypes.FitListResponse, error) {
		l, err := readFitList(c, api, shown)
		if err != nil {
			return l, apiError(err)
		}
		return l, nil
	}, listSettling)
	if err != nil {
		return err
	}
	if list.Truncated {
		fmt.Fprintln(stderr, "Spork checks 512 models at most. The list leaves out the others.")
	}
	if o.json {
		return writeFitAllJSON(stdout, shown, list)
	}
	if len(shown) == 0 {
		fmt.Fprintln(stdout, "No model is installed.")
		return nil
	}
	writeFitAll(stdout, deps.system, shown, list)
	return nil
}

// fitListRow is one model of the JSON of --all.
type fitListRow struct {
	Model       string  `json:"model"`
	ModelName   string  `json:"model_name"`
	Engine      string  `json:"engine"`
	SizeBytes   int64   `json:"size_bytes"`
	Label       *string `json:"label"`
	Unavailable *string `json:"unavailable"`
	Reason      *string `json:"reason"`
	Unsupported bool    `json:"unsupported"`
}

// fitListDoc is the JSON of --all.
type fitListDoc struct {
	Basis     *string      `json:"basis"`
	Truncated bool         `json:"truncated"`
	Models    []fitListRow `json:"models"`
}

// fitPair is a model with its entry of the list of labels. A model that the
// list does not hold has an empty entry.
type fitPair struct {
	model apitypes.Model
	entry apitypes.FitListEntry
}

// listEntries pairs each model with its entry of the list, in the order of
// the models.
func listEntries(models []apitypes.Model, list apitypes.FitListResponse) []fitPair {
	byID := make(map[string]apitypes.FitListEntry, len(list.Models))
	for _, e := range list.Models {
		byID[e.Model] = e
	}
	out := make([]fitPair, 0, len(models))
	for _, m := range models {
		out = append(out, fitPair{model: m, entry: byID[m.ID]})
	}
	return out
}

// writeFitAllJSON prints the JSON of --all.
func writeFitAllJSON(w io.Writer, models []apitypes.Model, list apitypes.FitListResponse) error {
	doc := fitListDoc{Truncated: list.Truncated, Models: make([]fitListRow, 0, len(models))}
	if list.Basis != nil {
		doc.Basis = optString(string(*list.Basis))
	}
	for _, p := range listEntries(models, list) {
		row := fitListRow{Model: p.model.ID, ModelName: p.model.Name, Engine: p.model.Engine, SizeBytes: p.model.SizeBytes,
			Unavailable: unavailableOpt(p.entry.Unavailable), Unsupported: p.model.Unsupported != nil}
		if p.entry.Label != nil {
			if _, ok := fitLabelWords[string(*p.entry.Label)]; ok {
				row.Label = optString(string(*p.entry.Label))
			}
		}
		if p.entry.Reason != nil {
			row.Reason = optString(string(*p.entry.Reason))
		}
		doc.Models = append(doc.Models, row)
	}
	return writeJSON(w, doc)
}

// writeFitAll prints the table of --all, and one line for each engine and
// unavailable code, in the order of the models.
func writeFitAll(w io.Writer, system string, models []apitypes.Model, list apitypes.FitListResponse) {
	tw := newTable(w)
	fmt.Fprintln(tw, "MODEL\tNAME\tENGINE\tSIZE\tFIT")
	pairs := listEntries(models, list)
	for _, p := range pairs {
		fit := fitLines["unknown"].on(system)
		if p.entry.Label != nil {
			fit = fitText(fitLabelWords, string(*p.entry.Label), system, fitLines["unknown"])
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", plain(p.model.ID), plain(p.model.Name), plain(p.model.Engine),
			sizeWord(system, p.model.SizeBytes), fit)
	}
	_ = tw.Flush()

	seen := make(map[string]bool)
	for _, p := range pairs {
		if p.entry.Unavailable == nil {
			continue
		}
		key := p.model.Engine + "\x00" + string(*p.entry.Unavailable)
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(w, "Not known for %s: %s\n", plain(p.model.Engine),
			fitText(fitUnavailableLines, string(*p.entry.Unavailable), system, fitLines["unknown.line"]))
	}
	for _, p := range pairs {
		if text := unsupportedMessage(p.model); text != "" {
			fmt.Fprintf(w, "%s: %s [%s]\n", displayRef(modelRef{ID: p.model.ID, Name: p.model.Name}), plain(text), apitypes.CodeModelNotSupported)
		}
	}
}

// fitSays returns the sentence of a key of fitLines for the system, with its
// marks filled in from the pairs of old and new text.
func fitSays(system, key string, pairs ...string) string {
	w, ok := fitLines[key]
	if !ok {
		w = fitLines["unknown.line"]
	}
	return strings.NewReplacer(pairs...).Replace(w.on(system))
}

// sizeWord returns a size for people, or the word for an unknown size.
func sizeWord(system string, n int64) string {
	if n <= 0 {
		return fitLines["unknown"].on(system)
	}
	return bytesText(n)
}

// tokensText writes a number of tokens with a comma between the thousands.
func tokensText(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// valueText writes a value of a launch setting for people. A whole number
// has no decimal point.
func valueText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return plain(fmt.Sprint(v))
}
