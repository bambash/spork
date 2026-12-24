package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
)

// fakeFit is a fitAPI that answers from fixed values and records what the
// command asks. Each call is recorded as "method:model" in calls.
type fakeFit struct {
	mu sync.Mutex

	models    []apitypes.Model
	modelsErr error
	fleet     []apitypes.Instance
	policy    apitypes.FleetPolicy
	policyErr error
	settings  apitypes.ModelSettingsResponse
	// settingsErr, when set, is the error of a settings read.
	settingsErr error
	// answers answer the fit calls in turn; the last one repeats.
	answers []apitypes.FitAnswer
	fitErr  error
	// lists answer the list calls in turn; the last one repeats.
	lists []apitypes.FitListResponse

	calls      []string
	fitOptions []map[string]any
	sleeps     int
	fitCalls   int
	listCalls  int
}

func (f *fakeFit) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeFit) Models(context.Context) ([]apitypes.Model, error) {
	f.record("models")
	return f.models, f.modelsErr
}

func (f *fakeFit) Fleet(context.Context) ([]apitypes.Instance, error) {
	f.record("fleet")
	return f.fleet, nil
}

func (f *fakeFit) FleetPolicy(context.Context) (apitypes.FleetPolicy, error) {
	f.record("policy")
	return f.policy, f.policyErr
}

func (f *fakeFit) Close() {}

func (f *fakeFit) ModelSettings(_ context.Context, model string) (apitypes.ModelSettingsResponse, error) {
	f.record("settings:" + model)
	s := f.settings
	s.Model = model
	return s, f.settingsErr
}

func (f *fakeFit) Fit(_ context.Context, model string, options map[string]any) (apitypes.FitAnswer, error) {
	f.record("fit:" + model)
	f.fitOptions = append(f.fitOptions, options)
	i := min(f.fitCalls, len(f.answers)-1)
	f.fitCalls++
	if f.fitErr != nil {
		return apitypes.FitAnswer{}, f.fitErr
	}
	return f.answers[i], nil
}

func (f *fakeFit) FitList(context.Context) (apitypes.FitListResponse, error) {
	f.record("list")
	i := min(f.listCalls, len(f.lists)-1)
	f.listCalls++
	return f.lists[i], nil
}

// fitTestDeps returns the dependencies of the command with the fake. The
// sleep only counts, so that no test waits.
func fitTestDeps(t *testing.T, f *fakeFit) *fitDeps {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	return &fitDeps{
		api: func(config.Layout) (fitAPI, error) { return f, nil },
		sleep: func(context.Context, time.Duration) error {
			f.sleeps++
			return nil
		},
		serve: &serveDeps{
			layout:     func() (config.Layout, error) { return layout, nil },
			interrupts: func() (<-chan struct{}, func()) { return make(chan struct{}), func() {} },
		},
		system: "windows",
	}
}

// fitTestLibrary returns three models: two of the engine one, and one of the
// engine two.
func fitTestLibrary() []apitypes.Model {
	return []apitypes.Model{
		{ID: "demo-a", Name: "Demo A", Engine: "one", Kind: apitypes.ModelKindModel, SizeBytes: 4_100_000_000},
		{ID: "demo-b", Name: "Demo B", Engine: "one", Kind: apitypes.ModelKindModel, SizeBytes: 15_200_000_000},
		{ID: "demo-c", Name: "Demo C", Engine: "two", Kind: apitypes.ModelKindModel, SizeBytes: 5_000_000_000},
	}
}

// fitTestLimit returns a limit of the verdict with a sum and a capacity.
func fitTestLimit(code, status string, sum, capacity int64) apitypes.FitLimit {
	return apitypes.FitLimit{
		Code:          apitypes.FitLimitCode(code),
		Status:        apitypes.FitStatus(status),
		SumBytes:      sum,
		CapacityBytes: &capacity,
		Terms:         []apitypes.FitTerm{},
	}
}

// fitTestAnswer returns the answer of a verdict with one limit.
func fitTestAnswer(model string, label apitypes.FitLabel) apitypes.FitAnswer {
	basis := apitypes.FitBasisCurrent
	ctxTokens := int64(32768)
	return apitypes.FitAnswer{
		Model:  model,
		Engine: "basalt",
		Basis:  &basis,
		Verdict: &apitypes.FitVerdict{
			Label:          label,
			Limits:         []apitypes.FitLimit{fitTestLimit("gpu_memory", "pass", 6_200_000_000, 80_000_000_000)},
			EnginePlan:     apitypes.FitPlanUse("none"),
			Reasons:        []apitypes.FitReason{},
			LargestContext: []apitypes.FitContext{},
		},
		Shown: &apitypes.FitShown{ContextTokens: &ctxTokens},
	}
}

// fitTestSettling returns the answer of a fit with no memory reading yet.
func fitTestSettling(model string) apitypes.FitAnswer {
	u := apitypes.FitUnavailableMachineSettling
	return apitypes.FitAnswer{Model: model, Engine: "basalt", Unavailable: &u}
}

// runFitTest runs spork fit with the dependencies and returns its result.
func runFitTest(t *testing.T, deps *fitDeps, args ...string) result {
	t.Helper()
	return runCmd(t, newFitCmd(deps), args...)
}

// TestFitPrintsTheVerdict checks the first lines and the exit code of each
// label: the codes 0 and 8 are the ones of D1607.
func TestFitPrintsTheVerdict(t *testing.T) {
	tests := []struct {
		label apitypes.FitLabel
		head  string
		code  int
	}{
		{apitypes.FitLabelFits, "Demo A: Fits", 0},
		{apitypes.FitLabelStreams, "Demo A: Streams from disk", 0},
		{apitypes.FitLabelTight, "Demo A: Tight", 0},
		{apitypes.FitLabelWillNotFit, "Demo A: Will not fit", exitWontFit},
	}
	for _, tt := range tests {
		t.Run(string(tt.label), func(t *testing.T) {
			f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", tt.label)}}
			r := runFitTest(t, fitTestDeps(t, f), "demo-a")
			r.wantCode(t, tt.code)
			if first := strings.SplitN(r.stdout, "\n", 2)[0]; first != tt.head {
				t.Errorf("first line = %q, want %q", first, tt.head)
			}
			if tt.code == exitWontFit && r.stderr != "" {
				t.Errorf("stderr = %q, want none for code 8", r.stderr)
			}
		})
	}
}

// TestFitSendsTheSettingsOfTheRecipe checks that a recipe, by the flag or after
// the colon, sends its options, and that a model without a recipe sends none.
func TestFitSendsTheSettingsOfTheRecipe(t *testing.T) {
	recipe := apitypes.LaunchRecipe{Name: "long", Options: map[string]any{"max-context": float64(16384)}}
	for _, args := range [][]string{{"demo-a", "--recipe", "long"}, {"demo-a:long"}} {
		f := &fakeFit{models: fitTestLibrary(), settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{recipe}},
			answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
		runFitTest(t, fitTestDeps(t, f), args...).wantCode(t, 0)
		want := map[string]any{"max-context": float64(16384)}
		if len(f.fitOptions) != 1 || !reflect.DeepEqual(f.fitOptions[0], want) {
			t.Errorf("%v: fit options = %v, want %v", args, f.fitOptions, want)
		}
	}
}

// TestFitWithoutARecipeSendsNoOptions checks that the check without a recipe
// sends no options, so that the daemon uses the settings of a start.
func TestFitWithoutARecipeSendsNoOptions(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	runFitTest(t, fitTestDeps(t, f), "demo-a").wantCode(t, 0)
	if len(f.fitOptions) != 1 || f.fitOptions[0] != nil {
		t.Errorf("fit options = %v, want nil", f.fitOptions)
	}
}

// TestFitUnknownRecipe checks that a recipe the model does not have is
// refused with code 6 before the fit is asked.
func TestFitUnknownRecipe(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--recipe", "short")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "["+apitypes.CodeRecipeNotFound+"]") {
		t.Errorf("stderr = %q, want the code %s", r.stderr, apitypes.CodeRecipeNotFound)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "fit:") {
			t.Errorf("the command asked for a fit with an unknown recipe")
		}
	}
}

// TestFitRecipeWithAnOldSetting checks that a recipe that holds a setting
// the engine no longer takes names the setting, gives no verdict and does not
// repeat the words of the daemon about a save.
func TestFitRecipeWithAnOldSetting(t *testing.T) {
	recipe := apitypes.LaunchRecipe{Name: "long", Options: map[string]any{"old-flag": true}}
	f := &fakeFit{models: fitTestLibrary(), settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{recipe}},
		fitErr: &client.Error{Status: 400, Code: apitypes.CodeOptionValueInvalid,
			Message: "Nothing was saved.", Detail: map[string]any{"key": "old-flag"}},
		answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a:long")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "old-flag") {
		t.Errorf("stderr = %q, want the setting old-flag", r.stderr)
	}
	if strings.Contains(r.stderr, "Nothing was saved") {
		t.Errorf("stderr = %q, the text of the daemon leaked", r.stderr)
	}
}

// TestFitNamesTheModelThatASwapUnloads checks which loaded model a load
// unloads, and which words the command uses for it.
func TestFitNamesTheModelThatASwapUnloads(t *testing.T) {
	ready := func(model, recipe string) []apitypes.Instance {
		return []apitypes.Instance{{ID: "i-1", Model: model, ModelName: strings.ToUpper(model[:1]) + model[1:],
			Recipe: recipe, State: apitypes.InstanceReady}}
	}
	recipe := apitypes.LaunchRecipe{Name: "long", Options: map[string]any{"max-context": float64(16384)}}
	settings := apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{recipe}}
	pinned := apitypes.FleetPolicy{Pinned: []string{"demo-b"}}
	tests := []struct {
		name    string
		args    []string
		fleet   []apitypes.Instance
		policy  apitypes.FleetPolicy
		want    []string
		notWant []string
	}{
		{name: "another model", args: []string{"demo-a"}, fleet: ready("demo-b", ""),
			want: []string{"Loaded now: Demo-b. A load of Demo A unloads it first."}},
		{name: "the same model with another recipe", args: []string{"demo-a", "--recipe", "long"}, fleet: ready("demo-a", ""),
			want: []string{"Loaded now: Demo A. A load with the recipe long unloads it first."}},
		{name: "the same model and no recipe", args: []string{"demo-a"}, fleet: ready("demo-a", ""),
			want: []string{"Demo A is loaded now."}, notWant: []string{"unloads"}},
		{name: "a pinned model", args: []string{"demo-a"}, fleet: ready("demo-b", ""), policy: pinned,
			want: []string{"Demo-b is pinned, so a load on demand does not unload it."}},
		{name: "a stopping model", args: []string{"demo-a"}, fleet: []apitypes.Instance{{ID: "i-1", Model: "demo-b", State: apitypes.InstanceStopping}},
			notWant: []string{"Loaded now", "is loaded now"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFit{models: fitTestLibrary(), fleet: tt.fleet, policy: tt.policy, settings: settings,
				answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
			r := runFitTest(t, fitTestDeps(t, f), tt.args...)
			r.wantCode(t, 0)
			for _, w := range tt.want {
				if !strings.Contains(r.stdout, w) {
					t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(r.stdout, w) {
					t.Errorf("stdout has %q:\n%s", w, r.stdout)
				}
			}
		})
	}
}

// TestFitWontFitInASwap checks that a refused swap says so, and does not say
// that the model can still be loaded.
func TestFitWontFitInASwap(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(),
		fleet:   []apitypes.Instance{{ID: "i-1", Model: "demo-b", ModelName: "Demo B", State: apitypes.InstanceReady}},
		policy:  apitypes.FleetPolicy{Pinned: []string{"demo-b"}},
		answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelWillNotFit)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a")
	r.wantCode(t, exitWontFit)
	if !strings.Contains(r.stdout, "Spork refuses to replace the loaded model with this one.") {
		t.Errorf("stdout lacks the refusal:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "unloads it first") {
		t.Errorf("stdout says that a refused load unloads the model:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "Loaded now: Demo B.\n") || strings.Contains(r.stdout, "pinned") {
		t.Errorf("stdout must name the loaded model and nothing more about it:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "You can still load it.") {
		t.Errorf("stdout says the model can still be loaded:\n%s", r.stdout)
	}
}

// TestFitWaitsForAReading checks that the command asks again while the daemon
// has no memory reading, and gives up after fitSettlingAsks asks.
func TestFitWaitsForAReading(t *testing.T) {
	t.Run("a reading comes", func(t *testing.T) {
		f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{
			fitTestSettling("demo-a"), fitTestSettling("demo-a"), fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
		r := runFitTest(t, fitTestDeps(t, f), "demo-a")
		r.wantCode(t, 0)
		if f.fitCalls != 3 || f.sleeps != 2 {
			t.Errorf("asks = %d, waits = %d; want 3 and 2", f.fitCalls, f.sleeps)
		}
		if !strings.Contains(r.stderr, "Waiting for a memory reading.") {
			t.Errorf("stderr = %q, want the wait", r.stderr)
		}
	})
	t.Run("no reading comes", func(t *testing.T) {
		f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestSettling("demo-a")}}
		r := runFitTest(t, fitTestDeps(t, f), "demo-a")
		r.wantCode(t, ExitError)
		if f.fitCalls != fitSettlingAsks {
			t.Errorf("asks = %d, want %d", f.fitCalls, fitSettlingAsks)
		}
		if !strings.Contains(r.stderr, "["+string(apitypes.FitUnavailableMachineSettling)+"]") {
			t.Errorf("stderr = %q, want the code machine_settling", r.stderr)
		}
	})
}

// TestFitNoVerdictPrintsJSON checks that an answer with no verdict prints
// the document on standard output, and ends with 1 and the code of the reason.
func TestFitNoVerdictPrintsJSON(t *testing.T) {
	u := apitypes.FitUnavailableEngineNotChecked
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{{Model: "demo-a", Engine: "basalt", Unavailable: &u}}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--json")
	r.wantCode(t, ExitError)
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if doc["label"] != nil || doc["unavailable"] != "engine_not_checked" {
		t.Errorf("label = %v, unavailable = %v", doc["label"], doc["unavailable"])
	}
	if !strings.Contains(r.stderr, "["+string(u)+"]") {
		t.Errorf("stderr = %q, want the code", r.stderr)
	}
}

// TestFitJSON checks the closed values of the JSON of one model, and that
// the numbers are numbers.
func TestFitJSON(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelTight)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--json")
	r.wantCode(t, 0)
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	checks := map[string]any{"label": "tight", "unavailable": nil, "basis": "current", "recipe": nil,
		"size_bytes": float64(4_100_000_000), "loaded": nil, "unloads": false, "settings": []any{}}
	for k, want := range checks {
		if !reflect.DeepEqual(doc[k], want) {
			t.Errorf("%s = %v, want %v", k, doc[k], want)
		}
	}
	if _, ok := doc["verdict"].(map[string]any); !ok {
		t.Errorf("verdict = %v, want the object of the daemon", doc["verdict"])
	}
}

// TestFitAll checks that --all lists each model without drafts and files of
// an unknown kind, that a model that will not fit is still exit 0, and that
// an engine without a copy gets its line.
func TestFitAll(t *testing.T) {
	models := append(fitTestLibrary(),
		apitypes.Model{ID: "demo-d", Name: "Demo D", Engine: "one", Kind: apitypes.ModelKindDraft},
		apitypes.Model{ID: "demo-e", Name: "Demo E", Engine: "one", Kind: apitypes.ModelKindOther})
	unchecked := apitypes.FitUnavailableEngineNotChecked
	wnf := apitypes.FitLabelWillNotFit
	list := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		{Model: "demo-a", Label: &wnf},
		{Model: "demo-b", Unavailable: &unchecked},
		{Model: "demo-c", Unavailable: &unchecked},
	}}
	f := &fakeFit{models: models, lists: []apitypes.FitListResponse{list}}
	r := runFitTest(t, fitTestDeps(t, f), "--all")
	r.wantCode(t, 0)
	if strings.Contains(r.stdout, "Demo D") || strings.Contains(r.stdout, "Demo E") {
		t.Errorf("stdout lists a draft or an other file:\n%s", r.stdout)
	}
	for _, w := range []string{"Demo A", "Will not fit", "Not known for two:"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
		}
	}
	if strings.Count(r.stdout, "Not known for one:") != 1 {
		t.Errorf("want one line for each engine and code:\n%s", r.stdout)
	}
}

// TestFitUsage checks the wrong uses of the flags and the arguments: each
// one ends with 2, and asks the daemon for nothing.
func TestFitUsage(t *testing.T) {
	tests := [][]string{
		{"--all", "demo-a"},
		{"--all", "--recipe", "long"},
		{"--all", "--details"},
		{"--recipe", "long"},
		{"--details"},
		{},
		{"demo-a", "--recipe", ""},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &fakeFit{models: fitTestLibrary()}
			r := runFitTest(t, fitTestDeps(t, f), args...)
			r.wantCode(t, ExitUsage)
			if len(f.calls) != 0 {
				t.Errorf("the command called the daemon: %v", f.calls)
			}
		})
	}
}

// TestFitLinuxWords checks that the words of Linux name the RAM of the system,
// and not the RAM of Windows.
func TestFitLinuxWords(t *testing.T) {
	answer := fitTestAnswer("demo-a", apitypes.FitLabelFits)
	answer.Verdict.Limits = append(answer.Verdict.Limits, fitTestLimit("windows_ram", "pass", 2_100_000_000, 18_400_000_000))
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{answer}}
	deps := fitTestDeps(t, f)
	deps.system = "linux"
	r := runFitTest(t, deps, "demo-a")
	r.wantCode(t, 0)
	if strings.Contains(r.stdout, "Windows") || !strings.Contains(r.stdout, "Free RAM") {
		t.Errorf("stdout has the wrong words for Linux:\n%s", r.stdout)
	}
}

// TestFitEscapesNames checks that a control character in a name is written
// as an escape, so that no escape sequence reaches the terminal.
func TestFitEscapesNames(t *testing.T) {
	models := fitTestLibrary()
	models[0].Name = "Demo\x1b[31m A"
	f := &fakeFit{models: models, answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a")
	r.wantCode(t, 0)
	if strings.Contains(r.stdout, "\x1b") || !strings.Contains(r.stdout, `\u001b[31m`) {
		t.Errorf("stdout = %q, want the escape written as text", r.stdout)
	}

	// The recipe name, the cache type names and the unknown-recipe list come
	// from the daemon too.
	const esc = "long\x1b[0m"
	answer := fitTestAnswer("demo-a", apitypes.FitLabelFits)
	tokens := int64(4096)
	answer.Verdict.LargestContext = []apitypes.FitContext{{KType: "q8\x1b[2J", VType: "q8", Tokens: &tokens}}
	f = &fakeFit{models: models, answers: []apitypes.FitAnswer{answer},
		settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{{Name: esc, Options: map[string]any{}}}}}
	r = runFitTest(t, fitTestDeps(t, f), "demo-a", "--recipe", esc, "--details")
	r.wantCode(t, 0)
	if strings.Contains(r.stdout, "\x1b") || !strings.Contains(r.stdout, `\u001b[0m`) || !strings.Contains(r.stdout, `\u001b[2J`) {
		t.Errorf("stdout = %q, want the recipe and the cache type written as text", r.stdout)
	}

	f = &fakeFit{models: models, answers: []apitypes.FitAnswer{answer},
		settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{{Name: esc, Options: map[string]any{}}}}}
	r = runFitTest(t, fitTestDeps(t, f), "demo-a", "--recipe", "short")
	r.wantCode(t, exitRefused)
	if strings.Contains(r.stderr, "\x1b") || !strings.Contains(r.stderr, `\u001b[0m`) {
		t.Errorf("stderr = %q, want the recipe list written as text", r.stderr)
	}
}

// TestFitDetailsPrintTheParts checks that --details prints the tight value
// of a limit and the parts of its sum with their sources.
func TestFitDetailsPrintTheParts(t *testing.T) {
	answer := fitTestAnswer("demo-a", apitypes.FitLabelFits)
	limit := &answer.Verdict.Limits[0]
	tight := int64(70_000_000_000)
	limit.TightAboveBytes = &tight
	weights := int64(4_100_000_000)
	limit.Terms = []apitypes.FitTerm{{Code: apitypes.FitTermCode("weights_gpu"), Bytes: &weights, Source: apitypes.FitSource("measured")}}
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{answer}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--details")
	r.wantCode(t, 0)
	for _, w := range []string{"Tight above 65.2 GB", "Weights on the GPU, measured: 3.8 GB"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
		}
	}
}

// TestFitCompletesModels checks that the completion offers the models of the
// library, without the drafts.
func TestFitCompletesModels(t *testing.T) {
	models := append(fitTestLibrary(), apitypes.Model{ID: "demo-d", Name: "Demo D", Kind: apitypes.ModelKindDraft})
	layout := config.Layout{Home: t.TempDir()}
	deps := &fitDeps{serve: &serveDeps{
		layout:       func() (config.Layout, error) { return layout, nil },
		api:          func(config.Layout) (fleetAPI, error) { return &fakeFleet{models: models}, nil },
		completeWait: time.Second,
	}}
	r := completeCmd(t, newFitCmd(deps), "fit", "")
	got := completedLines(r)
	for _, id := range []string{"demo-a", "demo-b", "demo-c"} {
		if !hasLineStarting(got, id) {
			t.Errorf("completion lacks %s: %v", id, got)
		}
	}
	if hasLineStarting(got, "demo-d") {
		t.Errorf("completion offers the draft: %v", got)
	}
}

// containsLine reports whether a line starts with the text.
func hasLineStarting(lines []string, text string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, text) {
			return true
		}
	}
	return false
}

// TestFitNotRunning checks that a command with no daemon ends with 3.
func TestFitNotRunning(t *testing.T) {
	layout := daemonHome(t)
	deps := defaultFitDeps()
	deps.serve.layout = func() (config.Layout, error) { return layout, nil }
	r := runFitTest(t, deps, "demo-a")
	r.wantCode(t, exitNotRunning)
	if !strings.Contains(r.stderr, "["+codeNotRunning+"]") {
		t.Errorf("stderr = %q, want the code %s", r.stderr, codeNotRunning)
	}
}

// fitRouteAnswers are the answers of the stub daemon in TestFitStartsAndStopsNothing.
var fitRouteAnswers = map[string]any{
	"GET /api/v1/models":                 apitypes.ModelsResponse{Models: fitTestLibrary()},
	"GET /api/v1/models/fit":             apitypes.FitListResponse{Models: []apitypes.FitListEntry{}},
	"GET /api/v1/models/demo-a/settings": apitypes.ModelSettingsResponse{Model: "demo-a", Engine: "basalt"},
	"POST /api/v1/models/demo-a/fit":     fitTestAnswer("demo-a", apitypes.FitLabelFits),
	"GET /api/v1/fleet":                  apitypes.FleetResponse{Instances: []apitypes.Instance{}},
	"GET /api/v1/fleet/policy":           apitypes.FleetPolicy{},
}

// TestFitStartsAndStopsNothing checks that the command sends only reads and
// the fit request: no request starts or stops an instance, and no other
// route is asked. The daemon is a stub over httptest, with the proof of the
// admin token, so that the real client talks to it.
func TestFitStartsAndStopsNothing(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.URL.Path == "/api/v1/ping" {
			key, err := proof.ServerKey(testToken)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			text, _ := key.Prove(r.URL.Query().Get(apitypes.PingChallengeParameter), r.Host)
			_ = json.NewEncoder(w).Encode(apitypes.Ping{App: apitypes.AppName, Proof: text})
			return
		}
		route := r.Method + " " + r.URL.Path
		mu.Lock()
		seen = append(seen, route)
		mu.Unlock()
		answer, ok := fitRouteAnswers[route]
		if !ok {
			http.Error(w, "route not stubbed", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(srv.Close)

	layout := daemonHome(t)
	writeStaleRun(t, layout, strings.TrimPrefix(srv.URL, "http://"))
	deps := defaultFitDeps()
	deps.serve.layout = func() (config.Layout, error) { return layout, nil }
	deps.sleep = func(context.Context, time.Duration) error { return nil }

	for _, args := range [][]string{{"demo-a"}, {"demo-a", "--recipe", "long"}, {"--all"}} {
		mu.Lock()
		seen = nil
		mu.Unlock()
		runFitTest(t, deps, args...)
		for _, route := range seen {
			if _, ok := fitRouteAnswers[route]; !ok {
				t.Errorf("%v asked %s", args, route)
			}
		}
		if len(seen) == 0 {
			t.Errorf("%v asked no route", args)
		}
	}
}

// TestFitAgainstDemoDaemon checks that the list of the demo daemon prints as
// JSON, and that the command leaves no instance behind.
func TestFitAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	deps := defaultFitDeps()
	deps.serve.layout = func() (config.Layout, error) { return d.layout, nil }
	deps.sleep = func(context.Context, time.Duration) error { return nil }
	r := runFitTest(t, deps, "--all", "--json")
	r.wantCode(t, 0)
	var doc fitListDoc
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	listed := make(map[string]bool, len(doc.Models))
	for _, m := range doc.Models {
		listed[m.Model] = true
	}
	for _, id := range []string{"demo-mirepoix-9b", "demo-brioche-27b", "demo-garnish-2b-vision"} {
		if !listed[id] {
			t.Errorf("--all --json lacks the demo model %s", id)
		}
	}
	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fleet, err := c.Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != 0 {
		t.Errorf("the command left %d instances", len(fleet))
	}
}

// TestFitPrintsTheGuideExample checks that the output of one model equals the
// example of docs/guide/cli.md. The numbers are the ones of that example, so
// a change of either one fails this test.
func TestFitPrintsTheGuideExample(t *testing.T) {
	answer := fitTestAnswer("sourdough-7b", apitypes.FitLabelFits)
	answer.Verdict.Limits = []apitypes.FitLimit{
		fitTestLimit("gpu_memory", "pass", 6_657_199_309, 85_899_345_920),
		fitTestLimit("windows_ram", "pass", 2_254_857_830, 19_756_849_562),
	}
	models := []apitypes.Model{{ID: "sourdough-7b", Name: "Sourdough 7B", Engine: "basalt", Kind: apitypes.ModelKindModel,
		SizeBytes: 4_402_341_478}}
	f := &fakeFit{models: models, answers: []apitypes.FitAnswer{answer},
		settings: apitypes.ModelSettingsResponse{Effective: []apitypes.EffectiveSetting{
			{Key: "max-context", Value: float64(32768), Source: "default_context"}}}}
	deps := fitTestDeps(t, f)
	deps.system = "windows"
	r := runFitTest(t, deps, "sourdough-7b")
	r.wantCode(t, 0)
	want := strings.Join([]string{
		"Sourdough 7B: Fits",
		"Fits this machine with these settings.",
		"Model size: 4.1 GB",
		"Context checked: 32,768 tokens",
		"Spork uses the lowest free memory of the last minute.",
		"",
		"LIMIT                STATUS  NEEDS   OF",
		"GPU memory           Passes  6.2 GB  80 GB",
		"Free RAM of Windows  Passes  2.1 GB  18.4 GB",
		"",
		"SETTING      VALUE  FROM",
		"max-context  32768  full context of the model",
		"",
	}, "\n")
	if r.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", r.stdout, want)
	}
}

// TestFitSameRecipeLoaded checks that a check with the recipe that is already
// loaded names the loaded model, and that the load would not unload it.
func TestFitSameRecipeLoaded(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(),
		fleet:    []apitypes.Instance{{ID: "i-1", Model: "demo-a", ModelName: "Demo A", Recipe: "long", State: apitypes.InstanceReady}},
		settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{{Name: "long", Options: map[string]any{"max-context": float64(16384)}}}},
		answers:  []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--recipe", "long")
	r.wantCode(t, 0)
	if !strings.Contains(r.stdout, "Demo A, recipe long: Fits") || !strings.Contains(r.stdout, "Demo A is loaded now.") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "unloads") {
		t.Errorf("stdout says a load unloads the model that is already loaded:\n%s", r.stdout)
	}
	j := runFitTest(t, fitTestDeps(t, f), "demo-a", "--recipe", "long", "--json")
	var doc map[string]any
	if err := json.Unmarshal([]byte(j.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	if doc["unloads"] != false {
		t.Errorf("unloads = %v, want false", doc["unloads"])
	}
}

// TestFitPolicyUnreadLeavesPinNull checks that a policy that cannot be read
// leaves the pin of the loaded model unknown: null in JSON, and no line about
// a pin in the words.
func TestFitPolicyUnreadLeavesPinNull(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(),
		fleet:     []apitypes.Instance{{ID: "i-1", Model: "demo-b", ModelName: "Demo B", State: apitypes.InstanceReady}},
		policyErr: errors.New("the policy is not there"),
		answers:   []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a")
	r.wantCode(t, 0)
	if strings.Contains(r.stdout, "pinned") {
		t.Errorf("stdout says something about a pin:\n%s", r.stdout)
	}
	j := runFitTest(t, fitTestDeps(t, f), "demo-a", "--json")
	var doc struct {
		Loaded map[string]any `json:"loaded"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	if v, ok := doc.Loaded["pinned"]; !ok || v != nil {
		t.Errorf("loaded.pinned = %v, want null", v)
	}
}

// TestFitWontFitJSONPrintsAndExitsEight checks that a model that will not fit
// prints its document with --json, and ends with 8 and nothing on stderr.
func TestFitWontFitJSONPrintsAndExitsEight(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelWillNotFit)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--json")
	r.wantCode(t, exitWontFit)
	if r.stderr != "" {
		t.Errorf("stderr = %q, want none", r.stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if doc["label"] != "will_not_fit" {
		t.Errorf("label = %v, want will_not_fit", doc["label"])
	}
}

// TestFitCtrlCWhileWaitingForAReading checks that a Ctrl+C during the wait for
// a memory reading ends the command with the code and the words of the other
// waits, and that the command asks no more.
func TestFitCtrlCWhileWaitingForAReading(t *testing.T) {
	f := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestSettling("demo-a")}}
	deps := fitTestDeps(t, f)
	ch := make(chan struct{})
	deps.serve.interrupts = func() (<-chan struct{}, func()) { return ch, func() {} }
	var once sync.Once
	deps.sleep = func(ctx context.Context, _ time.Duration) error {
		f.sleeps++
		once.Do(func() { close(ch) })
		<-ctx.Done()
		return ctx.Err()
	}
	r := runFitTest(t, deps, "demo-a")
	r.wantCode(t, exitInterrupted)
	if !strings.Contains(r.stderr, "Stopped waiting for a memory reading.") || !strings.Contains(r.stderr, "["+codeInterrupted+"]") {
		t.Errorf("stderr = %q, want the words of an interrupted wait", r.stderr)
	}
	if f.fitCalls != 1 {
		t.Errorf("asks = %d, want 1", f.fitCalls)
	}
}

// fitUnsupportedLibrary returns the test library with demo-a, a model that the
// engine copy cannot load.
func fitUnsupportedLibrary() []apitypes.Model {
	models := fitTestLibrary()
	models[0].Unsupported = &apitypes.ModelUnsupported{Code: apitypes.CodeModelNotSupported, Message: "Example message."}
	return models
}

// TestFitUnsupportedEndsWithSix checks that a model the engine does not support
// ends with 6 whatever its label says, and that its message goes to standard
// error (D1635).
func TestFitUnsupportedEndsWithSix(t *testing.T) {
	tests := []struct {
		name  string
		label apitypes.FitLabel
		head  string
	}{
		{"fits", apitypes.FitLabelFits, "Demo A: Fits"},
		{"will not fit", apitypes.FitLabelWillNotFit, "Demo A: Will not fit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFit{models: fitUnsupportedLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", tt.label)}}
			r := runFitTest(t, fitTestDeps(t, f), "demo-a")
			r.wantCode(t, exitRefused)
			if first := strings.SplitN(r.stdout, "\n", 2)[0]; first != tt.head {
				t.Errorf("first line = %q, want %q", first, tt.head)
			}
			if strings.Contains(r.stdout, "Example message.") {
				t.Errorf("stdout holds the message:\n%s", r.stdout)
			}
			if got := strings.TrimSpace(r.stderr); got != "spork: Example message. [model_not_supported]" {
				t.Errorf("stderr = %q, want the message and the code", got)
			}
		})
	}
}

// TestFitUnsupportedWithoutVerdict checks that a model the engine does not
// support ends with 6 when Spork has no verdict, and prints nothing on stdout.
func TestFitUnsupportedWithoutVerdict(t *testing.T) {
	f := &fakeFit{models: fitUnsupportedLibrary(), answers: []apitypes.FitAnswer{fitTestSettling("demo-a")}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a")
	r.wantCode(t, exitRefused)
	if r.stdout != "" {
		t.Errorf("stdout = %q, want none", r.stdout)
	}
	if !strings.Contains(r.stderr, "Example message. [model_not_supported]") {
		t.Errorf("stderr = %q, want the message and the code", r.stderr)
	}
}

// TestFitUnsupportedJSON checks that the JSON of one model holds the key
// unsupported, true for a model the engine does not support and false for
// one it does, and that the document is printed before the error.
func TestFitUnsupportedJSON(t *testing.T) {
	f := &fakeFit{models: fitUnsupportedLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a", "--json")
	r.wantCode(t, exitRefused)
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if doc["unsupported"] != true || doc["label"] != "fits" {
		t.Errorf("unsupported = %v, label = %v, want true and fits", doc["unsupported"], doc["label"])
	}

	ok := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	r = runFitTest(t, fitTestDeps(t, ok), "demo-a", "--json")
	r.wantCode(t, 0)
	doc = nil
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if v, present := doc["unsupported"]; !present || v != false {
		t.Errorf("unsupported = %v (present %v), want false", v, present)
	}
}

// TestFitAllNamesUnsupportedModels checks that --all still ends with 0, names
// each model the engine does not support below the table, and marks it in
// the JSON.
func TestFitAllNamesUnsupportedModels(t *testing.T) {
	fits := apitypes.FitLabelFits
	list := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		{Model: "demo-a", Label: &fits}, {Model: "demo-b", Label: &fits}, {Model: "demo-c", Label: &fits},
	}}
	f := &fakeFit{models: fitUnsupportedLibrary(), lists: []apitypes.FitListResponse{list}}
	r := runFitTest(t, fitTestDeps(t, f), "--all")
	r.wantCode(t, 0)
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if last := lines[len(lines)-1]; last != "Demo A: Example message. [model_not_supported]" {
		t.Errorf("last line = %q, want the line of the model\n%s", last, r.stdout)
	}

	j := &fakeFit{models: fitUnsupportedLibrary(), lists: []apitypes.FitListResponse{list}}
	jr := runFitTest(t, fitTestDeps(t, j), "--all", "--json")
	jr.wantCode(t, 0)
	var doc struct {
		Models []struct {
			Model       string `json:"model"`
			Unsupported bool   `json:"unsupported"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(jr.stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, jr.stdout)
	}
	want := map[string]bool{"demo-a": true, "demo-b": false, "demo-c": false}
	if len(doc.Models) != len(want) {
		t.Fatalf("models = %d rows, want %d", len(doc.Models), len(want))
	}
	for _, m := range doc.Models {
		if m.Unsupported != want[m.Model] {
			t.Errorf("%s: unsupported = %v, want %v", m.Model, m.Unsupported, want[m.Model])
		}
	}
}

// TestFitUnsupportedWontFitOmitsTheLoadSentence checks that a model the engine
// does not support, with the label "will not fit", does not say that it can be
// loaded, and that a supported model still says it.
func TestFitUnsupportedWontFitOmitsTheLoadSentence(t *testing.T) {
	const sentence = "You can still load it."
	f := &fakeFit{models: fitUnsupportedLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelWillNotFit)}}
	r := runFitTest(t, fitTestDeps(t, f), "demo-a")
	r.wantCode(t, exitRefused)
	if strings.Contains(r.stdout, sentence) {
		t.Errorf("stdout says the model can be loaded:\n%s", r.stdout)
	}

	ok := &fakeFit{models: fitTestLibrary(), answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelWillNotFit)}}
	r = runFitTest(t, fitTestDeps(t, ok), "demo-a")
	r.wantCode(t, exitWontFit)
	if !strings.Contains(r.stdout, sentence) {
		t.Errorf("a supported model lacks the sentence:\n%s", r.stdout)
	}
}

// TestFitTakesTheServedNameAndTheShortName: fit takes the served name and the
// short name of a model of the library, and the recipe after the colon.
func TestFitTakesTheServedNameAndTheShortName(t *testing.T) {
	library := fitTestLibrary()
	library[0].ServedName = "a-served"
	library[0].Alias = "coder"
	recipe := apitypes.LaunchRecipe{Name: "long", Options: map[string]any{"max-context": float64(16384)}}
	tests := []struct {
		name   string
		args   []string
		recipe bool
	}{
		{name: "the served name", args: []string{"a-served"}},
		{name: "the short name", args: []string{"coder"}},
		{name: "the served name with a recipe", args: []string{"a-served:long"}, recipe: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFit{models: library, settings: apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{recipe}},
				answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
			runFitTest(t, fitTestDeps(t, f), tt.args...).wantCode(t, ExitOK)
			if !slices.Contains(f.calls, "fit:demo-a") {
				t.Errorf("calls = %v, want a fit of demo-a", f.calls)
			}
			if tt.recipe && (len(f.fitOptions) != 1 || f.fitOptions[0]["max-context"] != float64(16384)) {
				t.Errorf("fit options = %v, want the recipe options", f.fitOptions)
			}
		})
	}
}

// TestFitSharedNameAsksForNoFit: a served name that two models share, with none
// loaded, is refused, and no fit is asked for.
func TestFitSharedNameAsksForNoFit(t *testing.T) {
	library := fitTestLibrary()
	library[0].ServedName = "shared"
	library[2].ServedName = "shared"
	f := &fakeFit{models: library, answers: []apitypes.FitAnswer{fitTestAnswer("demo-a", apitypes.FitLabelFits)}}
	got := runFitTest(t, fitTestDeps(t, f), "shared")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, codeModelAmbiguous) || !strings.Contains(got.stderr, "demo-a") ||
		!strings.Contains(got.stderr, "demo-c") {
		t.Errorf("stderr = %q, want model_ambiguous and both IDs", got.stderr)
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "fit:") {
			t.Errorf("calls = %v, want no fit", f.calls)
		}
	}
}
