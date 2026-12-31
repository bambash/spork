package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/version"
)

// TestMain lets the test program stand in for the Spork program. The daemon
// of a test starts the engine with the hidden command of the fake engine, and
// that command runs in this program.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && (os.Args[1] == "fake-engine" || os.Args[1] == "proc-signal") {
		os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// testNow is the clock of the unit tests.
var testNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// modelNames are the demo models of the unit tests, by ID.
var modelNames = map[string]string{
	"demo-mirepoix-9b":       "Mirepoix 9B",
	"demo-brioche-27b":       "Brioche 27B",
	"demo-garnish-2b-vision": "Garnish 2B Vision",
	"demo-mirepoix-9b-q8":    "Mirepoix 9B Q8",
}

// demoModels is the list of models that the unit tests start with.
func demoModels() []apitypes.Model {
	return []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Engine: "basalt", Demo: true},
		{ID: "demo-brioche-27b", Name: "Brioche 27B", Engine: "basalt", Demo: true},
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", Engine: "basalt", Demo: true},
	}
}

// draftModel is a draft model of the library: an invented ID and name.
var draftModel = apitypes.Model{ID: "demo-heron-draft", Name: "Heron Draft", Engine: "basalt", Kind: apitypes.ModelKindDraft}

// draftRefusal is the refusal of the daemon for a start of draftModel.
func draftRefusal() *client.Error {
	return &client.Error{Status: http.StatusConflict, Code: apitypes.CodeModelIsDraft,
		Message: "This model is a draft model for speculative decoding. It runs only beside another model, so Spork does not load it alone.",
		Detail:  map[string]any{"model": draftModel.ID}}
}

// fleetInst is an instance of a demo model in a state.
func fleetInst(id, model string, state apitypes.InstanceState) apitypes.Instance {
	return apitypes.Instance{
		ID:         id,
		Engine:     "basalt",
		EngineName: "Basalt",
		Model:      model,
		ModelName:  modelNames[model],
		ServedName: strings.TrimPrefix(model, "demo-"),
		State:      state,
		Port:       7781,
		StartedAt:  testNow.Add(-time.Minute),
	}
}

// readyInst is a ready instance of a demo model.
func readyInst(id, model string) apitypes.Instance {
	in := fleetInst(id, model, apitypes.InstanceReady)
	ready := testNow.Add(-time.Minute)
	in.ReadyAt = &ready
	secs := 12.4
	in.LoadSeconds = &secs
	return in
}

// failedInst is an instance that failed, with its failure.
func failedInst(id, model string, failure *apitypes.InstanceFailure) apitypes.Instance {
	in := fleetInst(id, model, apitypes.InstanceFailed)
	in.Failure = failure
	return in
}

// progressOf returns a pointer to a progress value.
func progressOf(v float64) *float64 { return &v }

// fleetStep is one answer of the fleet: its instances, or an error.
type fleetStep struct {
	insts []apitypes.Instance
	err   error
}

// fakeFleet is a fleetAPI that answers from fixed values, and keeps what the
// command sent.
type fakeFleet struct {
	mu sync.Mutex

	models      []apitypes.Model
	modelsErr   error
	modelsCalls int

	// steps answer the calls of Fleet in turn. The last step repeats.
	steps      []fleetStep
	fleetCalls int

	startErr    error
	startAnswer apitypes.Instance
	started     []apitypes.StartInstanceRequest

	stopErrs map[string]error
	// stopAnswers, when set for an ID, is the answer of a stop of that ID.
	stopAnswers map[string]apitypes.Instance
	stopped     []string
	// canceled lists the IDs of the cancels of a load, in the order asked.
	canceled []string

	// hungFrom is the first call of Fleet that blocks until its context ends;
	// hung receives one value when such a call starts.
	hungFrom int
	hung     chan struct{}

	policy    apitypes.FleetPolicy
	policyErr error
	puts      []apitypes.FleetPolicy

	// logSteps answer the calls of InstanceLog in turn. The last step repeats.
	logSteps  [][]string
	logCalls  int
	logCounts []int
	logErr    error

	// settings answer ModelSettings; settingsErr replaces the answer.
	settings      apitypes.ModelSettingsResponse
	settingsErr   error
	settingsCalls int

	// events, when set, answers Events. Without it, Events waits for its context.
	events func(ctx context.Context, each func(client.Event)) error
}

// ModelSettings answers the settings that the fake holds.
func (f *fakeFleet) ModelSettings(context.Context, string) (apitypes.ModelSettingsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settingsCalls++
	return f.settings, f.settingsErr
}

func (f *fakeFleet) InstanceLog(_ context.Context, _ string, lines int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logCounts = append(f.logCounts, lines)
	if f.logErr != nil {
		return nil, f.logErr
	}
	if len(f.logSteps) == 0 {
		return []string{}, nil
	}
	i := min(f.logCalls, len(f.logSteps)-1)
	f.logCalls++
	return f.logSteps[i], nil
}

func (f *fakeFleet) Models(context.Context) ([]apitypes.Model, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modelsCalls++
	return f.models, f.modelsErr
}

func (f *fakeFleet) Fleet(ctx context.Context) ([]apitypes.Instance, error) {
	f.mu.Lock()
	i := f.fleetCalls
	f.fleetCalls++
	if f.hung != nil && i >= f.hungFrom {
		f.mu.Unlock()
		f.hung <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer f.mu.Unlock()
	if len(f.steps) == 0 {
		return nil, nil
	}
	if i >= len(f.steps) {
		i = len(f.steps) - 1
	}
	return f.steps[i].insts, f.steps[i].err
}

func (f *fakeFleet) StartInstance(_ context.Context, req apitypes.StartInstanceRequest) (apitypes.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, req)
	if f.startErr != nil {
		return apitypes.Instance{}, f.startErr
	}
	return f.startAnswer, nil
}

func (f *fakeFleet) StopInstance(_ context.Context, id string) (apitypes.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
	if err := f.stopErrs[id]; err != nil {
		return apitypes.Instance{}, err
	}
	if ans, ok := f.stopAnswers[id]; ok {
		return ans, nil
	}
	return apitypes.Instance{ID: id, State: apitypes.InstanceStopping}, nil
}

// CancelLoad records the cancel, and then answers as a stop of the same ID does.
func (f *fakeFleet) CancelLoad(ctx context.Context, id string) (apitypes.Instance, error) {
	f.mu.Lock()
	f.canceled = append(f.canceled, id)
	f.mu.Unlock()
	return f.StopInstance(ctx, id)
}

func (f *fakeFleet) FleetPolicy(context.Context) (apitypes.FleetPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy, f.policyErr
}

func (f *fakeFleet) SetFleetPolicy(_ context.Context, p apitypes.FleetPolicy) (apitypes.FleetPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, p)
	f.policy = p
	return p, nil
}

// Events answers the stream that the fake holds, or waits for the context.
func (f *fakeFleet) Events(ctx context.Context, _ []string, each func(client.Event)) error {
	if f.events != nil {
		return f.events(ctx, each)
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeFleet) Close() {}

// calls returns the starts, the stops, and the policy writes of the fake.
func (f *fakeFleet) calls() (started []apitypes.StartInstanceRequest, stopped []string, puts []apitypes.FleetPolicy) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apitypes.StartInstanceRequest(nil), f.started...),
		append([]string(nil), f.stopped...),
		append([]apitypes.FleetPolicy(nil), f.puts...)
}

// fakeServeDeps returns the dependencies of a command with the fake. The poll is
// one millisecond, and nothing waits on a real clock.
func fakeServeDeps(f *fakeFleet) *serveDeps {
	return &serveDeps{
		layout:     func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:        func(config.Layout) (fleetAPI, error) { return f, nil },
		now:        func() time.Time { return testNow },
		poll:       time.Millisecond,
		logEvery:   time.Millisecond,
		interrupts: func() (<-chan struct{}, func()) { return make(chan struct{}), func() {} },
		isTerminal: func(any) bool { return false },
	}
}

// result is what one run of a command printed and how it ended.
type result struct {
	code   int
	stdout string
	stderr string
}

// runCmd runs a command with the arguments and returns its result.
func runCmd(t *testing.T, cmd *cobra.Command, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return result{code: exitCodeOf(err, &errOut), stdout: out.String(), stderr: errOut.String()}
}

// wantCode checks the exit code of a run and shows its output on a failure.
func (r result) wantCode(t *testing.T, want int) {
	t.Helper()
	if r.code != want {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", r.code, want, r.stdout, r.stderr)
	}
}

func TestMatchModel(t *testing.T) {
	cands := []modelRef{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b"},
		{ID: "demo-brioche-27b", Name: "Brioche 27B"},
		{ID: "demo-brioche-27b-long", Name: "Brioche 27B Long"},
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision"},
		{ID: "demo-garnish-2b", Name: "Garnish 2B"},
	}
	tests := []struct {
		name     string
		arg      string
		wantID   string
		wantExit int
		wantCode string
	}{
		{name: "exact ID", arg: "demo-mirepoix-9b", wantID: "demo-mirepoix-9b"},
		{name: "served name", arg: "mirepoix-9b", wantID: "demo-mirepoix-9b"},
		{name: "name in another case", arg: "MIREPOIX 9B", wantID: "demo-mirepoix-9b"},
		{name: "unique prefix of the ID", arg: "demo-mirep", wantID: "demo-mirepoix-9b"},
		{name: "unique prefix of the name", arg: "mirep", wantID: "demo-mirepoix-9b"},
		{name: "ambiguous prefix", arg: "demo-garnish", wantExit: exitNotFound, wantCode: codeModelAmbiguous},
		{name: "exact ID that is also a prefix", arg: "demo-brioche-27b", wantID: "demo-brioche-27b"},
		{name: "unknown name", arg: "nothing", wantExit: exitNotFound, wantCode: apitypes.CodeModelNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := matchModel(cands, tt.arg)
			if tt.wantExit != 0 {
				var se serveError
				if !errors.As(err, &se) || se.ExitCode() != tt.wantExit || se.code != tt.wantCode {
					t.Fatalf("error = %v, want exit %d and code %s", err, tt.wantExit, tt.wantCode)
				}
				if tt.wantCode == codeModelAmbiguous && !strings.Contains(se.detail, "demo-garnish-2b") {
					t.Errorf("the ambiguous refusal lists %q, want the candidates", se.detail)
				}
				return
			}
			if err != nil || got.ID != tt.wantID {
				t.Fatalf("matchModel(%q) = %+v, %v; want %s", tt.arg, got, err, tt.wantID)
			}
		})
	}
}

func TestMatchModelListsAtMostTenCandidates(t *testing.T) {
	var cands []modelRef
	for i := range 12 {
		cands = append(cands, modelRef{ID: fmt.Sprintf("demo-model-%02d", i), Name: fmt.Sprintf("Model %02d", i)})
	}
	_, err := matchModel(cands, "nothing")
	var se serveError
	if !errors.As(err, &se) || se.exit != exitNotFound {
		t.Fatalf("error = %v, want exit 5", err)
	}
	if strings.Count(se.detail, "\n  demo-model-") != listLimit || !strings.Contains(se.detail, "and 2 more") {
		t.Errorf("detail = %q, want %d candidates and 'and 2 more'", se.detail, listLimit)
	}
}

// TestMatchModelSkipsDraftsByNameAndPrefix checks that a draft counts only by
// its exact ID. A draft never makes a name ambiguous, and a prefix never picks it.
func TestMatchModelSkipsDraftsByNameAndPrefix(t *testing.T) {
	cands := []modelRef{
		{ID: "demo-heron-9b", Name: "Heron 9B"},
		{ID: "demo-heron-9b-draft", Name: "Heron 9B Draft", ServedName: "heron-draft", Draft: true},
		{ID: "demo-tern-draft", Name: "Tern", Draft: true},
	}
	tests := []struct {
		name   string
		arg    string
		wantID string
	}{
		{name: "prefix of the name that a draft shares", arg: "heron", wantID: "demo-heron-9b"},
		{name: "prefix of the ID that a draft shares", arg: "demo-heron", wantID: "demo-heron-9b"},
		{name: "exact ID of a draft", arg: "demo-heron-9b-draft", wantID: "demo-heron-9b-draft"},
		{name: "name of a draft", arg: "tern"},
		{name: "served name of a draft", arg: "heron-draft"},
		{name: "prefix of a draft only", arg: "demo-tern"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := matchModel(cands, tt.arg)
			if tt.wantID != "" {
				if err != nil || got.ID != tt.wantID {
					t.Fatalf("matchModel(%q) = %+v, %v; want %s", tt.arg, got, err, tt.wantID)
				}
				return
			}
			var se serveError
			if !errors.As(err, &se) || se.exit != exitNotFound || se.code != apitypes.CodeModelNotFound {
				t.Fatalf("matchModel(%q) error = %v, want a not-found refusal", tt.arg, err)
			}
			if !strings.Contains(se.detail, "demo-heron-9b") || strings.Contains(se.detail, "draft") {
				t.Errorf("detail = %q, want the model and no draft", se.detail)
			}
		})
	}
}

func TestLoadWaitsUntilReady(t *testing.T) {
	loading := fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	loading.Detail = "loading tensors"
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps: []fleetStep{
			{},
			{insts: []apitypes.Instance{loading}},
			{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "Loading Mirepoix 9B: 42% loading tensors\n") {
		t.Errorf("stderr = %q, want the progress line", got.stderr)
	}
	if want := "Mirepoix 9B is ready. Clients call it as mirepoix-9b. It loaded in 12.4 s.\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
	started, _, _ := f.calls()
	if len(started) != 1 || started[0].Model != "demo-mirepoix-9b" {
		t.Errorf("starts = %+v, want one start of the model", started)
	}
}

func TestLoadFailedPrintsTheAdvice(t *testing.T) {
	t.Run("with advice", func(t *testing.T) {
		failure := &apitypes.InstanceFailure{
			Code:    apitypes.FailureEngineExited,
			Message: "the engine ended",
			LogTail: []string{"secret log line"},
			Advice: &apitypes.FailureAdvice{
				Cause:    "The engine ran out of memory while it loaded the model.",
				NextStep: "Lower the context length in the launch settings, then load again.",
				Action:   apitypes.AdviceActionDoctor,
			},
		}
		f := &fakeFleet{models: demoModels(),
			startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
			steps:       []fleetStep{{}, {insts: []apitypes.Instance{failedInst("i-1", "demo-mirepoix-9b", failure)}}}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
		got.wantCode(t, exitFailed)
		for _, want := range []string{
			"spork: Mirepoix 9B did not load. [engine_exited]",
			"  Cause: The engine ran out of memory",
			"  Next step: Lower the context length",
			"  Run spork doctor.",
		} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
			}
		}
		if strings.Contains(got.stderr, "secret log line") || strings.Contains(got.stderr, "log_tail") {
			t.Errorf("stderr prints the log of the engine:\n%s", got.stderr)
		}
		if !strings.Contains(got.stderr, "  The engine log: spork logs demo-mirepoix-9b\n") {
			t.Errorf("stderr lacks the line that names spork logs:\n%s", got.stderr)
		}
	})
	t.Run("without advice", func(t *testing.T) {
		failure := &apitypes.InstanceFailure{Code: apitypes.FailureLoadFailed, Message: "the weights are short"}
		f := &fakeFleet{models: demoModels(),
			startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
			steps:       []fleetStep{{}, {insts: []apitypes.Instance{failedInst("i-1", "demo-mirepoix-9b", failure)}}}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
		got.wantCode(t, exitFailed)
		if !strings.Contains(got.stderr, "[load_failed]") || !strings.Contains(got.stderr, "  the weights are short") {
			t.Errorf("stderr = %q, want the failure message and its code", got.stderr)
		}
		if !strings.Contains(got.stderr, "  The engine log: spork logs demo-mirepoix-9b\n") {
			t.Errorf("stderr lacks the line that names spork logs:\n%s", got.stderr)
		}
	})
}

func TestLoadRefusedPrintsTheAdvice(t *testing.T) {
	f := &fakeFleet{models: demoModels(), startErr: &client.Error{
		Status:  http.StatusUnprocessableEntity,
		Code:    apitypes.CodeLaunchRefused,
		Message: "The engine cannot start with these launch settings.",
		Detail: map[string]any{"advice": map[string]any{
			"cause":     "The context length is too long for the memory.",
			"next_step": "Lower the context length.",
		}},
	}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitRefused)
	for _, want := range []string{"The engine cannot start", "Cause: The context length", "Next step: Lower the context length.", "[launch_refused]"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
}

// TestLoadUnsupportedPrintsTheSentence checks that a refusal for an engine copy
// that does not know the architecture prints its sentence and its code, and
// that the flag --ignore-unsupported sends the field.
func TestLoadUnsupportedPrintsTheSentence(t *testing.T) {
	const sentence = "Your copy of the engine cannot run this model. Update the engine, or choose another model."
	refusal := &client.Error{Status: http.StatusConflict, Code: apitypes.CodeModelNotSupported, Message: sentence,
		Detail: map[string]any{"model": "demo-mirepoix-9b"}}

	t.Run("refusal", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), startErr: refusal}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
		got.wantCode(t, exitRefused)
		for _, want := range []string{sentence, "[model_not_supported]"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
			}
		}
	})
	t.Run("flag sends the field", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), startErr: refusal}
		runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--ignore-unsupported")
		started, _, _ := f.calls()
		if len(started) != 1 || !started[0].IgnoreUnsupported {
			t.Errorf("starts = %+v, want one start that ignores the support check", started)
		}
	})
	t.Run("no flag leaves the check on", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), startErr: refusal}
		runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
		started, _, _ := f.calls()
		if len(started) != 1 || started[0].IgnoreUnsupported {
			t.Errorf("starts = %+v, want one start that keeps the support check", started)
		}
	})
}

func TestLoadBusyNamesTheLoadedModel(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBusy,
			Message: "Another instance runs.", Detail: map[string]any{"instance": "i-7"}},
		steps: []fleetStep{{}, {insts: []apitypes.Instance{readyInst("i-7", "demo-brioche-27b")}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitRefused)
	want := "Another model is loaded: Brioche 27B. Unload it first with spork unload demo-brioche-27b, or pass --replace. [busy]"
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadByDraftIDShowsTheRefusal checks that the exact ID of a draft reaches
// the daemon, and that its refusal ends the command with its code. A name of a
// draft starts nothing.
func TestLoadByDraftIDShowsTheRefusal(t *testing.T) {
	t.Run("exact ID", func(t *testing.T) {
		f := &fakeFleet{models: append(demoModels(), draftModel), startErr: draftRefusal()}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), draftModel.ID)
		got.wantCode(t, exitRefused)
		for _, want := range []string{"draft model for speculative decoding", "[model_is_draft]"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
			}
		}
		started, _, _ := f.calls()
		if len(started) != 1 || started[0].Model != draftModel.ID {
			t.Errorf("starts = %+v, want one start of the draft", started)
		}
	})
	t.Run("name", func(t *testing.T) {
		f := &fakeFleet{models: append(demoModels(), draftModel)}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "heron")
		got.wantCode(t, exitNotFound)
		if !strings.Contains(got.stderr, "[model_not_found]") {
			t.Errorf("stderr lacks the code:\n%s", got.stderr)
		}
		if started, _, _ := f.calls(); len(started) != 0 {
			t.Errorf("starts = %+v, want none", started)
		}
	})
}

func TestLoadDaemonGoneMidWait(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}, {err: fmt.Errorf("%w: test", client.ErrNotRunning)}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitNotRunning)
	if !strings.Contains(got.stderr, "Spork stopped while Mirepoix 9B was loading. [not_running]") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

func TestLoadToleratesABusyDaemon(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps: []fleetStep{
			{},
			{err: fmt.Errorf("%w: test", client.ErrNoAnswer)},
			{err: fmt.Errorf("%w: test", client.ErrNoAnswer)},
			{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
		}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
}

func TestLoadInstanceMissing(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	if !strings.Contains(got.stderr, "[load_missing]") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

func TestLoadInterruptLeavesTheLoad(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}, {insts: []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)}}}}
	deps := fakeServeDeps(f)
	interrupt := make(chan struct{}, 1)
	interrupt <- struct{}{}
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	deps.poll = time.Hour // the interrupt is the only event that can end the wait
	got := runCmd(t, newLoadCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, exitInterrupted)
	if _, stopped, _ := f.calls(); len(stopped) != 0 {
		t.Errorf("stops = %v, want none", stopped)
	}
	want := "Stopped waiting. Spork goes on loading Mirepoix 9B. Stop it with spork unload demo-mirepoix-9b."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

func TestLoadAlreadyReadyStartsNothing(t *testing.T) {
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{
		{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
	}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
	want := "Mirepoix 9B is already loaded.\nMirepoix 9B is ready. Clients call it as mirepoix-9b.\n"
	if got.stdout != want {
		t.Errorf("stdout = %q", got.stdout)
	}
}

func TestLoadAttachesToALoadingInstance(t *testing.T) {
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{
		{insts: []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)}},
		{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
	}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
	if got.stdout != "Mirepoix 9B is ready. Clients call it as mirepoix-9b.\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
}

func TestLoadPinAddsToThePolicy(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		policy:      apitypes.FleetPolicy{IdleUnloadMinutes: 5, Pinned: []string{"demo-brioche-27b"}},
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}, {insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--pin")
	got.wantCode(t, ExitOK)
	_, _, puts := f.calls()
	if len(puts) != 1 {
		t.Fatalf("policy writes = %d, want 1", len(puts))
	}
	want := apitypes.FleetPolicy{IdleUnloadMinutes: 5, Pinned: []string{"demo-brioche-27b", "demo-mirepoix-9b"}}
	if fmt.Sprint(puts[0]) != fmt.Sprint(want) {
		t.Errorf("policy = %+v, want %+v", puts[0], want)
	}
	if !strings.Contains(got.stdout, "Pinned: Spork does not unload it by itself.") {
		t.Errorf("stdout = %q, want the pin note", got.stdout)
	}

	// A second load of the pinned model sends no policy.
	f.steps = []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}
	runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--pin").wantCode(t, ExitOK)
	if _, _, puts := f.calls(); len(puts) != 1 {
		t.Errorf("policy writes = %d after a second load, want still 1", len(puts))
	}
}

func TestLoadNoWait(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--no-wait")
	got.wantCode(t, ExitOK)
	if want := "Spork is loading Mirepoix 9B. See it with spork ps.\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
	if f.fleetCalls != 1 {
		t.Errorf("fleet calls = %d, want 1: the command must not wait", f.fleetCalls)
	}
}

// psKeys are the keys of one instance in the JSON of the serve commands.
var psKeys = []string{"instance", "model", "model_name", "served_name", "engine", "state", "progress",
	"port", "started_at", "ready_at", "pinned", "in_flight", "failure", "recipe"}

// wantKeys checks that the object holds exactly the keys.
func wantKeys(t *testing.T, obj map[string]any, keys []string) {
	t.Helper()
	if len(obj) != len(keys) {
		t.Errorf("keys = %v, want %v", mapKeys(obj), keys)
	}
	for _, k := range keys {
		if _, ok := obj[k]; !ok {
			t.Errorf("the JSON lacks %q", k)
		}
	}
}

func mapKeys(m map[string]any) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestLoadJSON(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}, {insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--json")
	got.wantCode(t, ExitOK)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, got.stdout)
	}
	wantKeys(t, obj, psKeys)
	if obj["state"] != "ready" || obj["model"] != "demo-mirepoix-9b" {
		t.Errorf("entry = %v", obj)
	}
}

func TestUnload(t *testing.T) {
	ready := readyInst("i-1", "demo-mirepoix-9b")
	stopped := fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped)
	tests := []struct {
		name      string
		args      []string
		steps     []fleetStep
		stopErrs  map[string]error
		pinned    []string
		wantCode  int
		wantOut   string
		wantStops int
	}{
		{name: "one model", args: []string{"demo-mirepoix-9b"},
			steps:    []fleetStep{{insts: []apitypes.Instance{ready}}, {insts: []apitypes.Instance{stopped}}},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B.\n", wantStops: 1},
		{name: "all", args: []string{"--all"},
			steps:    []fleetStep{{insts: []apitypes.Instance{ready}}, {insts: []apitypes.Instance{stopped}}},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B.\n", wantStops: 1},
		{name: "all with nothing loaded", args: []string{"--all"},
			steps: []fleetStep{{}}, wantCode: ExitOK, wantOut: "No model is loaded.\n"},
		{name: "a model that is not loaded", args: []string{"demo-brioche-27b"},
			steps: []fleetStep{{}}, wantCode: ExitOK, wantOut: "Brioche 27B is not loaded.\n"},
		{name: "an unknown name", args: []string{"nothing"},
			steps: []fleetStep{{}}, wantCode: exitNotFound},
		{name: "all and a model", args: []string{"--all", "demo-mirepoix-9b"},
			steps: []fleetStep{{}}, wantCode: ExitUsage},
		{name: "neither all nor a model", args: []string{},
			steps: []fleetStep{{}}, wantCode: ExitUsage},
		{name: "an instance that is already gone counts as done", args: []string{"demo-mirepoix-9b"},
			steps:    []fleetStep{{insts: []apitypes.Instance{ready}}},
			stopErrs: map[string]error{"i-1": &client.Error{Status: http.StatusNotFound, Code: apitypes.CodeInstanceNotFound, Message: "gone"}},
			wantCode: ExitOK, wantStops: 1},
		{name: "a pinned model stays pinned", args: []string{"demo-mirepoix-9b"},
			steps:    []fleetStep{{insts: []apitypes.Instance{ready}}, {insts: []apitypes.Instance{stopped}}},
			pinned:   []string{"demo-mirepoix-9b"},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B.\nMirepoix 9B stays pinned for its next load.\n", wantStops: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), steps: tt.steps, stopErrs: tt.stopErrs,
				policy: apitypes.FleetPolicy{Pinned: tt.pinned}}
			got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), tt.args...)
			got.wantCode(t, tt.wantCode)
			if got.stdout != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.wantOut)
			}
			if _, stopped, _ := f.calls(); len(stopped) != tt.wantStops {
				t.Errorf("stops = %v, want %d", stopped, tt.wantStops)
			}
		})
	}
}

func TestUnloadJSON(t *testing.T) {
	ready := readyInst("i-1", "demo-mirepoix-9b")
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{
		{insts: []apitypes.Instance{ready}},
		{insts: []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped)}},
	}}
	got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "--all", "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Unloaded []map[string]any `json:"unloaded"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, got.stdout)
	}
	if len(obj.Unloaded) != 1 || obj.Unloaded[0]["state"] != "stopped" {
		t.Errorf("unloaded = %v", obj.Unloaded)
	}
	wantKeys(t, obj.Unloaded[0], append(append([]string(nil), psKeys...), "outcome"))

	empty := &fakeFleet{models: demoModels(), steps: []fleetStep{{}}}
	got = runCmd(t, newUnloadCmd(fakeServeDeps(empty)), "--all", "--json")
	got.wantCode(t, ExitOK)
	var none struct {
		Unloaded []map[string]any `json:"unloaded"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &none); err != nil || none.Unloaded == nil || len(none.Unloaded) != 0 {
		t.Errorf("stdout = %q, want an empty list: %v", got.stdout, err)
	}
}

// heldText is the reason that the daemon gives for an engine whose key file
// Spork cannot read.
const heldText = "Spork cannot read the key file of this engine, so it sends the engine no requests. The engine keeps running. Spork tries again every 2 seconds."

// heldInst is an instance that had loaded and waits for its key file: its
// state is starting and its progress is 100%, and its detail is the reason.
func heldInst(id, model string) apitypes.Instance {
	in := readyInst(id, model)
	in.State = apitypes.InstanceStarting
	in.Progress = progressOf(1)
	in.Detail = heldText
	return in
}

// psRow is a row of the table of spork ps, with the widths of the tests below.
const psRow = "%-18s%-13s%-8s%-10s%-4s%-8s%s\n"

// TestPsSaysWhyALoadedModelWaits: a model that had loaded and waits for its key
// file has a line with its reason, after the table. The detail of any other
// instance is not printed.
func TestPsSaysWhyALoadedModelWaits(t *testing.T) {
	heldHeader := fmt.Sprintf(psRow, "MODEL", "SERVED AS", "ENGINE", "STATE", "UP", "PINNED", "INSTANCE")
	heldLine := fmt.Sprintf(psRow, "demo-mirepoix-9b", "mirepoix-9b", "Basalt", "starting", "1m", "-", "i-1")
	left := leftInst("i-4", "demo-brioche-27b", "Spork left the process 4242 (python) running.")
	loading := fleetInst("i-2", "demo-garnish-2b", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	loading.Detail = "loading tensors"
	failed := failedInst("i-3", "demo-brioche-27b", &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited, Message: "the engine exited"})
	failed.Detail = "engine log line: example out of memory"
	escaped := heldInst("i-1", "demo-mirepoix-9b")
	escaped.Detail = heldText + " \x1b[2J"

	cases := []struct {
		name   string
		fleet  []apitypes.Instance
		args   []string
		want   string   // the whole standard output, when set
		absent []string // text that standard output must not hold
	}{
		{
			name:  "held",
			fleet: []apitypes.Instance{heldInst("i-1", "demo-mirepoix-9b")},
			want:  heldHeader + heldLine + "Mirepoix 9B: " + heldText + "\n",
		},
		{
			name:  "held beside a left process, the held line first",
			fleet: []apitypes.Instance{heldInst("i-1", "demo-mirepoix-9b"), left},
			want: heldHeader + heldLine + "Mirepoix 9B: " + heldText + "\n" +
				"Brioche 27B: Spork left the process 4242 (python) running.\n",
		},
		{
			name:  "an escape sequence in the reason",
			fleet: []apitypes.Instance{escaped},
			want:  heldHeader + heldLine + "Mirepoix 9B: " + heldText + ` \u001b[2J` + "\n",
		},
		{
			name:   "a normal load with a detail",
			fleet:  []apitypes.Instance{loading},
			absent: []string{"loading tensors", "Mirepoix", "Garnish 2B: "},
		},
		{
			name:   "a failed instance with a log line, under --all",
			fleet:  []apitypes.Instance{failed},
			args:   []string{"--all"},
			absent: []string{"out of memory", "engine log line"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: tc.fleet}}}
			deps := fakeServeDeps(f)
			deps.now = func() time.Time { return testNow }
			got := runCmd(t, newPsCmd(deps), tc.args...)
			got.wantCode(t, ExitOK)
			if tc.want != "" && got.stdout != tc.want {
				t.Errorf("stdout =\n%s\nwant\n%s", got.stdout, tc.want)
			}
			for _, text := range tc.absent {
				if strings.Contains(got.stdout, text) {
					t.Errorf("stdout = %q: holds %q", got.stdout, text)
				}
			}
		})
	}
}

// TestPsJSONSaysWhyALoadedModelWaits: the entry of a held model has the key
// detail. The entry of any other instance has no such key.
func TestPsJSONSaysWhyALoadedModelWaits(t *testing.T) {
	loading := fleetInst("i-2", "demo-garnish-2b", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	loading.Detail = "loading tensors"
	failed := failedInst("i-3", "demo-brioche-27b", &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited})
	failed.Detail = "engine log line: example out of memory"
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{
		heldInst("i-1", "demo-mirepoix-9b"), loading, failed}}}}
	deps := fakeServeDeps(f)
	deps.now = func() time.Time { return testNow }
	got := runCmd(t, newPsCmd(deps), "--all", "--json")
	got.wantCode(t, ExitOK)
	var out struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &out); err != nil || len(out.Instances) != 3 {
		t.Fatalf("stdout = %q, want three instances: %v", got.stdout, err)
	}
	for _, e := range out.Instances {
		detail, has := e["detail"]
		if e["instance"] == "i-1" {
			if !has || detail != heldText {
				t.Errorf("held entry detail = %v (present %v), want the reason", detail, has)
			}
			continue
		}
		if has {
			t.Errorf("entry %v has the key detail = %v, want none", e["instance"], detail)
		}
	}
}

// TestLoadOfAWaitingModelSaysWhy: a load that attaches to a held model ends at
// its time limit with the reason. The text of a model that still loads is not
// used for it.
func TestLoadOfAWaitingModelSaysWhy(t *testing.T) {
	held := heldInst("i-1", "demo-mirepoix-9b")
	held.ReadyTimeoutSeconds = 1
	clock := testNow
	newDeps := func(f *fakeFleet) *serveDeps {
		deps := fakeServeDeps(f)
		deps.now = func() time.Time {
			clock = clock.Add(time.Hour)
			return clock
		}
		return deps
	}

	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{held}}}}
	got := runCmd(t, newLoadCmd(newDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	wantEnd := "spork: The wait ended, and Mirepoix 9B is not ready yet. [load_timeout]\n  " + heldText +
		"\n  Check it with spork ps, or unload it with spork unload demo-mirepoix-9b.\n"
	if !strings.HasSuffix(got.stderr, wantEnd) {
		t.Errorf("stderr = %q, want it to end with %q", got.stderr, wantEnd)
	}
	if !strings.Contains(got.stderr, "Waiting for Mirepoix 9B: "+heldText+"\n") {
		t.Errorf("stderr = %q, want the line that waits for the model", got.stderr)
	}
	if strings.Contains(got.stderr, "did not finish loading") {
		t.Errorf("stderr = %q: the text of a model that still loads", got.stderr)
	}

	f = &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{held}}}}
	got = runCmd(t, newLoadCmd(newDeps(f)), "demo-mirepoix-9b", "--no-wait")
	got.wantCode(t, ExitOK)
	if want := "Mirepoix 9B is not ready yet. " + heldText + "\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
}

// TestLoadTimeoutOfAModelThatStillLoads: a model that is loading and runs out
// of time keeps the text of spork load.
func TestLoadTimeoutOfAModelThatStillLoads(t *testing.T) {
	loading := fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	loading.ReadyTimeoutSeconds = 1
	clock := testNow
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{loading}}}}
	deps := fakeServeDeps(f)
	deps.now = func() time.Time {
		clock = clock.Add(time.Hour)
		return clock
	}
	got := runCmd(t, newLoadCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	if want := "spork: Mirepoix 9B did not finish loading in time. See spork ps. [load_timeout]\n"; got.stderr != "Loading Mirepoix 9B: 42%\n"+want {
		t.Errorf("stderr = %q, want the text of a load that runs out of time: %q", got.stderr, want)
	}
}

func TestPsTable(t *testing.T) {
	now := testNow
	loading := fleetInst("i-load", "demo-garnish-2b-vision", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	ready := readyInst("i-ready", "demo-mirepoix-9b")
	early := now.Add(-(3*time.Hour + 5*time.Minute))
	ready.ReadyAt = &early
	failed := failedInst("i-failed", "demo-brioche-27b", &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited})
	f := &fakeFleet{
		models: demoModels(),
		policy: apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}},
		steps:  []fleetStep{{insts: []apitypes.Instance{loading, ready, failed}}},
	}
	deps := fakeServeDeps(f)
	deps.now = func() time.Time { return now }

	got := runCmd(t, newPsCmd(deps), "--all")
	got.wantCode(t, ExitOK)
	// The widths are the longest cell of each column, plus two spaces.
	const row = "%-24s%-19s%-8s%-24s%-7s%-8s%s\n"
	want := fmt.Sprintf(row, "MODEL", "SERVED AS", "ENGINE", "STATE", "UP", "PINNED", "INSTANCE") +
		fmt.Sprintf(row, "demo-garnish-2b-vision", "garnish-2b-vision", "Basalt", "loading 42%", "-", "-", "i-load") +
		fmt.Sprintf(row, "demo-mirepoix-9b", "mirepoix-9b", "Basalt", "ready", "3h05m", "yes", "i-ready") +
		fmt.Sprintf(row, "demo-brioche-27b", "brioche-27b", "Basalt", "failed (engine_exited)", "-", "-", "i-failed")
	if got.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", got.stdout, want)
	}

	f.steps = []fleetStep{{insts: []apitypes.Instance{loading, ready, failed}}}
	got = runCmd(t, newPsCmd(deps))
	if strings.Contains(got.stdout, "i-failed") {
		t.Errorf("default ps lists the ended instance:\n%s", got.stdout)
	}
}

// leftInst is a stopped instance whose engine process Spork left running.
func leftInst(id, model, message string) apitypes.Instance {
	in := fleetInst(id, model, apitypes.InstanceStopped)
	in.Failure = &apitypes.InstanceFailure{
		Class: "unknown", Code: apitypes.FailureLeftRunning, Message: message, LogTail: []string{},
	}
	return in
}

// TestPsNamesAProcessThatWasLeftRunning checks that spork ps names each process
// that Spork left running, after the table, and that --json does not change.
func TestPsNamesAProcessThatWasLeftRunning(t *testing.T) {
	const message = "Spork left the process 4242 (python) running, because it has no proof that this is the engine that it started. It can still hold GPU memory. If it is the engine, end it with this command: kill 4242"
	const second = "Spork left the process 4243 (python) running, because it has no proof that this is the engine that it started. It can still hold GPU memory. If it is the engine, end it with this command: kill 4243"
	ready := readyInst("i-ready", "demo-mirepoix-9b")
	left := leftInst("i-left", "demo-brioche-27b", message)
	other := leftInst("i-other", "demo-garnish-2b-vision", second)
	ended := fleetInst("i-ended", "demo-garnish-2b-vision", apitypes.InstanceStopped)
	ended.Failure = &apitypes.InstanceFailure{Class: "unknown", Code: apitypes.FailureEndedWhileAway, Message: "The engine ended.", LogTail: []string{}}

	cases := []struct {
		name  string
		insts []apitypes.Instance
		args  []string
		want  []string // what the output holds
		not   []string // what the output does not hold
	}{
		{name: "no loaded model", insts: []apitypes.Instance{left}, want: []string{"No model is loaded.", message + "\n"}},
		{name: "a loaded model, the line after the table", insts: []apitypes.Instance{ready, left}, want: []string{message + "\n"}},
		{name: "two left instances", insts: []apitypes.Instance{ready, left, other}, want: []string{message + "\n", second + "\n"}},
		{name: "--all shows the state", insts: []apitypes.Instance{left}, args: []string{"--all"}, want: []string{"stopped (left_running)", message + "\n"}},
		{name: "an ended instance prints no line", insts: []apitypes.Instance{ready, ended}, not: []string{"running"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: tc.insts}}}
			got := runCmd(t, newPsCmd(fakeServeDeps(f)), tc.args...)
			got.wantCode(t, ExitOK)
			for _, want := range tc.want {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("stdout = %q, want it to hold %q", got.stdout, want)
				}
			}
			for _, not := range tc.not {
				if strings.Contains(got.stdout, not) {
					t.Errorf("stdout = %q, want no %q", got.stdout, not)
				}
			}
		})
	}

	t.Run("--json has no line after the object", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{ready, left}}}}
		got := runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
		got.wantCode(t, ExitOK)
		var obj map[string]any
		if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
			t.Errorf("--json output is not one object: %v\n%s", err, got.stdout)
		}
	})

	t.Run("an escape sequence in the message stays out of the terminal", func(t *testing.T) {
		escaped := leftInst("i-esc", "demo-brioche-27b", "Spork left the process 4244 (py\x1b[31mthon) running, because it has no proof.")
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{escaped}}}}
		got := runCmd(t, newPsCmd(fakeServeDeps(f)))
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
	})
}

func TestPsEmpty(t *testing.T) {
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)))
	got.wantCode(t, ExitOK)
	if want := "No model is loaded. Load one with spork load MODEL.\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
	got = runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil || obj.Instances == nil || len(obj.Instances) != 0 {
		t.Errorf("stdout = %q, want an empty list: %v", got.stdout, err)
	}
}

func TestPsJSONKeys(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		policy: apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}},
		steps:  []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil || len(obj.Instances) != 1 {
		t.Fatalf("stdout = %q: %v", got.stdout, err)
	}
	wantKeys(t, obj.Instances[0], psKeys)
	if obj.Instances[0]["pinned"] != true {
		t.Errorf("pinned = %v, want true", obj.Instances[0]["pinned"])
	}
}

func TestPsPolicyFailureShowsUnknownPin(t *testing.T) {
	f := &fakeFleet{models: demoModels(), policyErr: errors.New("test"),
		steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)))
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "?") {
		t.Errorf("stdout = %q, want ? in the PINNED column", got.stdout)
	}
	got = runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
	if !strings.Contains(got.stdout, `"pinned": false`) {
		t.Errorf("stdout = %q, want pinned false", got.stdout)
	}
}

func TestServeCommandsNotRunning(t *testing.T) {
	configHome(t)
	want := "spork: Spork is not running. Start it with spork start, then run this command again. [not_running]\n"
	tests := []struct {
		name string
		cmd  func() *cobra.Command
		args []string
	}{
		{"load", func() *cobra.Command { return newLoadCmd(defaultServeDeps()) }, []string{"demo-mirepoix-9b"}},
		{"unload", func() *cobra.Command { return newUnloadCmd(defaultServeDeps()) }, []string{"demo-mirepoix-9b"}},
		{"ps", func() *cobra.Command { return newPsCmd(defaultServeDeps()) }, nil},
		{"logs", func() *cobra.Command { return newLogsCmd(defaultServeDeps()) }, []string{"demo-mirepoix-9b"}},
		{"run", func() *cobra.Command { return newRunCmd(defaultRunDeps()) }, []string{"demo-mirepoix-9b", "hello"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runCmd(t, tt.cmd(), tt.args...)
			got.wantCode(t, exitNotRunning)
			if got.stderr != want {
				t.Errorf("stderr = %q, want %q", got.stderr, want)
			}
		})
	}
}

// testDaemon is a demo daemon that runs in this test process.
type testDaemon struct {
	layout config.Layout
}

// freePort returns a TCP port that the system chose and that is free now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// startTestDaemon runs the demo daemon in a goroutine, with the fake engine,
// and waits until it answers. Its home is a temporary folder, and its engine
// port range holds one port that the system chose.
func startTestDaemon(t *testing.T) testDaemon {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("the fake engine runs on Windows and Linux only")
	}
	home := configHome(t)
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)

	cfg := config.Default()
	port := freePort(t)
	cfg.Engines.PortMin, cfg.Engines.PortMax = port, port
	zero := 0
	ready := make(chan client.RunInfo, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	opts := daemon.Options{
		Layout:      config.Layout{Home: home},
		Config:      cfg,
		Demo:        true,
		ControlPort: &zero,
		GatewayPort: &zero,
		Version:     version.Info{Version: "test"},
		Vitals:      &telemetry.Readers{},
		Machine:     func(context.Context) (apitypes.MachineProfile, error) { return apitypes.MachineProfile{}, nil },
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		StopEngines: true,
		Ready:       func(_ context.Context, info client.RunInfo) { ready <- info },
	}
	go func() { done <- daemon.Run(ctx, opts) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("the daemon ended with %v", err)
			}
		case <-time.After(processWait):
			t.Error("the daemon did not stop after the cancel")
		}
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the daemon ended before it was ready: %v", err)
	case <-time.After(processWait):
		t.Fatal("the daemon was not ready in time")
	}
	return testDaemon{layout: config.Layout{Home: home}}
}

// fastDeps are the real dependencies with a short poll, for a daemon test.
func fastDeps() *serveDeps {
	deps := defaultServeDeps()
	deps.poll = 10 * time.Millisecond
	return deps
}

// setModelOptions saves launch settings for a demo model, so that a test
// loads it fast or makes its load fail.
func setModelOptions(t *testing.T, d testDaemon, model string, options map[string]any) {
	t.Helper()
	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := apitypes.ModelSettingsRequest{Options: options}
	if err := c.Do(context.Background(), http.MethodPut, "/api/v1/models/"+model+"/settings", req, nil); err != nil {
		t.Fatalf("save the settings of %s: %v", model, err)
	}
}

// TestServeCommandsAgainstDemoDaemon runs the three commands against a demo
// daemon of this process.
func TestServeCommandsAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2})
	setModelOptions(t, d, "demo-brioche-27b", map[string]any{"load-time": 0.2})

	runPs := func(args ...string) result { return runCmd(t, newPsCmd(fastDeps()), args...) }
	runLoadCmd := func(args ...string) result { return runCmd(t, newLoadCmd(fastDeps()), args...) }
	runUnloadCmd := func(args ...string) result { return runCmd(t, newUnloadCmd(fastDeps()), args...) }

	runPs().wantCode(t, ExitOK)

	got := runLoadCmd("demo-mirepoix-9b", "--pin", "--json")
	got.wantCode(t, ExitOK)
	var entry map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &entry); err != nil {
		t.Fatalf("load --json: %v\n%s", err, got.stdout)
	}
	if entry["state"] != "ready" || entry["pinned"] != true {
		t.Errorf("load --json entry = %v, want ready and pinned", entry)
	}

	list := runPs("--json")
	list.wantCode(t, ExitOK)
	var obj struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(list.stdout), &obj); err != nil || len(obj.Instances) != 1 {
		t.Fatalf("ps --json = %q: %v", list.stdout, err)
	}

	busy := runLoadCmd("demo-brioche-27b")
	busy.wantCode(t, exitRefused)
	if !strings.Contains(busy.stderr, "unload demo-mirepoix-9b") || !strings.Contains(busy.stderr, "[busy]") {
		t.Errorf("busy refusal = %q", busy.stderr)
	}

	unloaded := runUnloadCmd("demo-mirepoix-9b")
	unloaded.wantCode(t, ExitOK)
	if !strings.Contains(unloaded.stdout, "Unloaded Mirepoix 9B.") {
		t.Errorf("unload stdout = %q", unloaded.stdout)
	}
	runPs().wantCode(t, ExitOK)

	setModelOptions(t, d, "demo-brioche-27b", map[string]any{"load-time": 0.2, "fail": "load"})
	failed := runLoadCmd("demo-brioche-27b")
	failed.wantCode(t, exitFailed)
	if !strings.Contains(failed.stderr, "Brioche 27B did not load.") {
		t.Errorf("failed load stderr = %q", failed.stderr)
	}
}

// assertNoEscape checks that a text holds no control character, apart from
// the line feed and the tab.
func assertNoEscape(t *testing.T, text string) {
	t.Helper()
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			t.Errorf("the output holds the control character %U:\n%q", r, text)
			return
		}
	}
}

// TestUnloadNamesOnlyTheNamedModel: a prefix of a loaded model must not stop
// it when the library holds the name exactly.
func TestUnloadNamesOnlyTheNamedModel(t *testing.T) {
	loaded := readyInst("i-q8", "demo-mirepoix-9b-q8")
	stopped := fleetInst("i-q8", "demo-mirepoix-9b-q8", apitypes.InstanceStopped)
	tests := []struct {
		name     string
		arg      string
		steps    []fleetStep
		wantCode int
		wantOut  string
		wantStop []string
	}{
		{name: "an exact library ID that is not loaded wins over a loaded prefix",
			arg: "demo-mirepoix-9b", steps: []fleetStep{{insts: []apitypes.Instance{loaded}}},
			wantCode: ExitOK, wantOut: "Mirepoix 9B is not loaded.\n"},
		{name: "a prefix that fits a library model and a loaded one is ambiguous",
			arg: "demo-mirepoix", steps: []fleetStep{{insts: []apitypes.Instance{loaded}}},
			wantCode: exitNotFound},
		{name: "the exact ID of the loaded model stops it",
			arg: "demo-mirepoix-9b-q8", steps: []fleetStep{{insts: []apitypes.Instance{loaded}}, {insts: []apitypes.Instance{stopped}}},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B Q8.\n", wantStop: []string{"i-q8"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), steps: tt.steps}
			got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), tt.arg)
			got.wantCode(t, tt.wantCode)
			if tt.wantOut != "" && got.stdout != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.wantOut)
			}
			if _, stopped, _ := f.calls(); len(stopped) != len(tt.wantStop) || (len(stopped) > 0 && fmt.Sprint(stopped) != fmt.Sprint(tt.wantStop)) {
				t.Errorf("stops = %v, want %v", stopped, tt.wantStop)
			}
		})
	}
}

// TestUnloadAllKeepsGoing: a stop that fails does not end the command, and
// the next target is still asked to stop.
func TestUnloadAllKeepsGoing(t *testing.T) {
	a := readyInst("i-1", "demo-mirepoix-9b")
	b := readyInst("i-2", "demo-brioche-27b")
	stoppedB := fleetInst("i-2", "demo-brioche-27b", apitypes.InstanceStopped)

	t.Run("a failed stop, then the next stop", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(),
			stopErrs: map[string]error{"i-1": errors.New("test: refused")},
			steps:    []fleetStep{{insts: []apitypes.Instance{a, b}}, {insts: []apitypes.Instance{stoppedB}}}}
		got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "--all")
		got.wantCode(t, exitFailed)
		if _, stopped, _ := f.calls(); fmt.Sprint(stopped) != "[i-1 i-2]" {
			t.Errorf("stops = %v, want both targets", stopped)
		}
		if !strings.Contains(got.stdout, "Unloaded Brioche 27B.") {
			t.Errorf("stdout = %q, want the second model unloaded", got.stdout)
		}
		if !strings.Contains(got.stderr, "Mirepoix 9B did not stop.") {
			t.Errorf("stderr = %q, want the failure of the first model", got.stderr)
		}
	})

	t.Run("json after a failed wait is valid", func(t *testing.T) {
		failed := failedInst("i-1", "demo-mirepoix-9b", &apitypes.InstanceFailure{
			Code: apitypes.FailureStopFailed, Message: "the engine did not end"})
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{a}}, {insts: []apitypes.Instance{failed}}}}
		got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "--all", "--json")
		got.wantCode(t, exitFailed)
		var obj struct {
			Unloaded []map[string]any `json:"unloaded"`
		}
		if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
			t.Fatalf("stdout is not one JSON document: %v\n%s", err, got.stdout)
		}
		if len(obj.Unloaded) != 1 || obj.Unloaded[0]["outcome"] != "failed" {
			t.Errorf("unloaded = %v, want one failed entry", obj.Unloaded)
		}
	})
}

// TestUnloadReportsRepliesInFlight: the line comes before the stop, and it
// names the count with the right form.
func TestUnloadReportsRepliesInFlight(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{2, "Mirepoix 9B has 2 replies in flight. They end now."},
		{1, "Mirepoix 9B has 1 reply in flight. It ends now."},
	}
	for _, tt := range tests {
		in := readyInst("i-1", "demo-mirepoix-9b")
		in.InFlight = tt.n
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{
			{insts: []apitypes.Instance{in}},
			{insts: []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped)}},
		}}
		got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
		got.wantCode(t, ExitOK)
		if !strings.Contains(got.stderr, tt.want+"\n") {
			t.Errorf("stderr = %q, want %q", got.stderr, tt.want)
		}
	}
}

// TestLoadInterruptCancelsAHangingPoll: a look that hangs ends at a Ctrl+C,
// with exit 130 and no stop.
func TestLoadInterruptCancelsAHangingPoll(t *testing.T) {
	intr := make(chan struct{}, 1)
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}},
		hungFrom:    1,
		hung:        make(chan struct{}, 1)}
	deps := fakeServeDeps(f)
	deps.interrupts = func() (<-chan struct{}, func()) { return intr, func() {} }
	// The read after the Ctrl+C hangs too, so it runs out of its short limit.
	deps.interruptRead = time.Millisecond
	done := make(chan result, 1)
	go func() { done <- runCmd(t, newLoadCmd(deps), "demo-mirepoix-9b") }()
	<-f.hung
	intr <- struct{}{}
	select {
	case got := <-done:
		got.wantCode(t, exitInterrupted)
		if want := "Stopped waiting. Spork did not say how far the load of Mirepoix 9B is. Check it with spork ps."; !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
		if _, stopped, _ := f.calls(); len(stopped) != 0 {
			t.Errorf("stops = %v, want none", stopped)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not end after the interrupt")
	}
}

// TestServeOutputDropsControlCharacters: a name or an advice text from the
// daemon, or from a model file, prints without its escape bytes.
func TestServeOutputDropsControlCharacters(t *testing.T) {
	esc := "\x1b[31m"
	models := append(demoModels(), apitypes.Model{ID: "demo-sourdough-7b", Name: "Sour" + esc + "dough 7B"})

	t.Run("candidate lists", func(t *testing.T) {
		f := &fakeFleet{models: models, steps: []fleetStep{{}}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "nothing")
		got.wantCode(t, exitNotFound)
		assertNoEscape(t, got.stderr)
		if !strings.Contains(got.stderr, `\u001b`) {
			t.Errorf("stderr = %q, want the escaped name", got.stderr)
		}
	})

	t.Run("a failure with advice", func(t *testing.T) {
		failure := &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited, Advice: &apitypes.FailureAdvice{
			Cause: "The engine" + esc + " ended.", NextStep: "Load again" + esc + "."}}
		in := failedInst("i-1", "demo-sourdough-7b", failure)
		in.ModelName = "Sour" + esc + "dough 7B"
		f := &fakeFleet{models: models,
			startAnswer: fleetInst("i-1", "demo-sourdough-7b", apitypes.InstanceStarting),
			steps:       []fleetStep{{}, {insts: []apitypes.Instance{in}}}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-sourdough-7b")
		got.wantCode(t, exitFailed)
		assertNoEscape(t, got.stderr)
	})

	t.Run("the ps table", func(t *testing.T) {
		in := readyInst("i-1", "demo-sourdough-7b")
		in.ModelName = "Sour" + esc + "dough 7B"
		f := &fakeFleet{models: models, steps: []fleetStep{{insts: []apitypes.Instance{in}}}}
		got := runCmd(t, newPsCmd(fakeServeDeps(f)))
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
	})
}

// TestLoadPinFailureSaysTheLoadGoesOn: a failed pin ends with exit 1, names
// that the load goes on, and with --json prints the entry first.
func TestLoadPinFailureSaysTheLoadGoesOn(t *testing.T) {
	f := &fakeFleet{models: demoModels(), policyErr: errors.New("test: policy"),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--pin", "--json")
	got.wantCode(t, ExitError)
	if !strings.Contains(got.stderr, "Spork goes on loading it. See spork ps.") {
		t.Errorf("stderr = %q, want the note that the load goes on", got.stderr)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &entry); err != nil || entry["state"] != "starting" {
		t.Errorf("stdout = %q, want the entry of the load: %v", got.stdout, err)
	}
}

// TestLoadWithoutAReadyLimitWaitsForTheEnd: a daemon that reports no ready
// timeout does not end the wait because the progress text stopped changing.
func TestLoadWithoutAReadyLimitWaitsForTheEnd(t *testing.T) {
	clock := testNow
	loading := fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps: []fleetStep{{}, {insts: []apitypes.Instance{loading}}, {insts: []apitypes.Instance{loading}},
			{insts: []apitypes.Instance{loading}}, {insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	deps := fakeServeDeps(f)
	deps.now = func() time.Time {
		clock = clock.Add(time.Hour)
		return clock
	}
	got := runCmd(t, newLoadCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
}

// TestProgressWriterPadsByRunes: a line with non-ASCII letters leaves no stray
// characters when a shorter line replaces it.
func TestProgressWriterPadsByRunes(t *testing.T) {
	var buf bytes.Buffer
	p := &progressWriter{w: &buf, terminal: true}
	long := "Loading Müller 7B: 42% loading tensors"
	short := "Loading Müller 7B"
	p.show(long)
	p.show(short)
	want := "\r" + long + "\r" + short + strings.Repeat(" ", utf8.RuneCountInString(long)-utf8.RuneCountInString(short))
	if buf.String() != want {
		t.Errorf("output = %q, want %q", buf.String(), want)
	}
}

// logsFleet is the fleet of a logs test: the instance i-1 of Mirepoix 9B in
// the state.
func logsFleet(state apitypes.InstanceState) []apitypes.Instance {
	return []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", state)}
}

// TestLogsPrintsTheTail: the command prints the last lines that the daemon
// sends, and asks for the count.
func TestLogsPrintsTheTail(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}},
		logSteps: [][]string{{"one", "two", "three"}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "-n", "2")
	got.wantCode(t, ExitOK)
	if got.stdout != "two\nthree\n" {
		t.Errorf("stdout = %q, want the last two lines", got.stdout)
	}
	if len(f.logCounts) != 1 || f.logCounts[0] != 2 {
		t.Errorf("log counts = %v, want [2]", f.logCounts)
	}
}

// TestLogsLinesRange: the count must be from 1 to 2000, or the command is used
// wrongly.
func TestLogsLinesRange(t *testing.T) {
	for _, n := range []string{"0", "2001", "-3"} {
		t.Run(n, func(t *testing.T) {
			f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}}}
			got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--lines="+n)
			got.wantCode(t, ExitUsage)
			if f.fleetCalls != 0 {
				t.Errorf("the command called the daemon %d times for a wrong count", f.fleetCalls)
			}
		})
	}
}

// TestLogsJSON: one JSON document with the instance, the model, and the lines.
func TestLogsJSON(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}},
		logSteps: [][]string{{"alpha", "beta"}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--json")
	got.wantCode(t, ExitOK)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("logs --json: %v\n%s", err, got.stdout)
	}
	wantKeys(t, obj, []string{"instance", "model", "lines"})
	if obj["instance"] != "i-1" || obj["model"] != "demo-mirepoix-9b" {
		t.Errorf("logs --json = %v", obj)
	}
	lines, _ := obj["lines"].([]any)
	if len(lines) != 2 || lines[0] != "alpha" || lines[1] != "beta" {
		t.Errorf("lines = %v, want alpha and beta", obj["lines"])
	}
}

// TestLogsJSONKeepsTheEscapesOfTheEncoder: the JSON holds the lines as
// encoding/json writes them, so an escape byte is a \u001b in the text.
func TestLogsJSONKeepsTheEscapesOfTheEncoder(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}},
		logSteps: [][]string{{"\x1b[31mred"}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--json")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, `"\u001b[31mred"`) {
		t.Errorf("stdout = %q, want the escape as encoding/json writes it", got.stdout)
	}
}

// TestLogsPicksTheNewestInstance: the fleet lists the newest instance first.
// A failed load after a stopped one shows the log of the failed load.
func TestLogsPicksTheNewestInstance(t *testing.T) {
	failure := &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited, LogTail: []string{"failed line"}}
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{
		failedInst("i-2", "demo-mirepoix-9b", failure),
		fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped),
	}}}, logSteps: [][]string{{"old line"}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if got.stdout != "failed line\n" {
		t.Errorf("stdout = %q, want the failed instance's line", got.stdout)
	}
	if len(f.logCounts) != 0 {
		t.Errorf("the command read the log file of a failed instance: %v", f.logCounts)
	}
}

// TestLogsFailedPrintsKeptLines: a failed load prints the kept lines of its
// failure, the last ones of them when -n is smaller.
func TestLogsFailedPrintsKeptLines(t *testing.T) {
	failure := &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited,
		LogTail: []string{"a", "b", "c"}}
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{failedInst("i-1", "demo-mirepoix-9b", failure)}}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "-n", "2")
	got.wantCode(t, ExitOK)
	if got.stdout != "b\nc\n" {
		t.Errorf("stdout = %q, want the last two kept lines", got.stdout)
	}
}

// TestLogsUnknownName: a name that matches no model, loaded or not, keeps the
// unknown-model text with its candidates.
func TestLogsUnknownName(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{fleetInst("i-1", "demo-brioche-27b", apitypes.InstanceReady)}}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "nope")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, `Spork knows no model "nope". [model_not_found]`) {
		t.Errorf("stderr = %q", got.stderr)
	}
	if len(f.logCounts) != 0 {
		t.Errorf("the command read a log for an unknown name")
	}
}

// TestLogsLibraryModelWithoutInstance: a model that Spork knows but that has no
// instance prints its own line, with exit 5, and reads no log. With --json,
// standard output stays empty.
func TestLogsLibraryModelWithoutInstance(t *testing.T) {
	for _, args := range [][]string{{"demo-mirepoix-9b"}, {"demo-mirepoix-9b", "--json"}} {
		f := &fakeFleet{models: demoModels(),
			steps: []fleetStep{{insts: []apitypes.Instance{fleetInst("i-1", "demo-brioche-27b", apitypes.InstanceReady)}}}}
		got := runCmd(t, newLogsCmd(fakeServeDeps(f)), args...)
		got.wantCode(t, exitNotFound)
		want := "Mirepoix 9B has no engine log: it has not been loaded since Spork started. " +
			"Load it with spork load demo-mirepoix-9b. [no_instance]\n"
		if got.stderr != "spork: "+want {
			t.Errorf("stderr = %q, want %q", got.stderr, "spork: "+want)
		}
		if got.stdout != "" {
			t.Errorf("stdout = %q, want nothing", got.stdout)
		}
		if len(f.logCounts) != 0 {
			t.Errorf("the command read a log for a model with no instance")
		}
	}
}

// TestLogsExactLibraryIDWinsOverALoadedPrefix: the name is an exact library ID,
// and a loaded model has that ID as its prefix. The library model wins, as in
// unload, so the log of the loaded model is not read.
func TestLogsExactLibraryIDWinsOverALoadedPrefix(t *testing.T) {
	models := append(demoModels(), apitypes.Model{ID: "demo-brioche-27b-long", Name: "Brioche 27B Long", Engine: "basalt", Demo: true})
	f := &fakeFleet{models: models,
		steps: []fleetStep{{insts: []apitypes.Instance{fleetInst("i-1", "demo-brioche-27b-long", apitypes.InstanceReady)}}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-brioche-27b")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, "Brioche 27B has no engine log") || !strings.Contains(got.stderr, "[no_instance]") {
		t.Errorf("stderr = %q, want the library model's line", got.stderr)
	}
	if len(f.logCounts) != 0 {
		t.Errorf("the command read the log of the prefixed model")
	}
}

// TestLogsEscapesControlCharacters: no escape byte reaches the output.
func TestLogsEscapesControlCharacters(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}},
		logSteps: [][]string{{"\x1b[31mred\x1b[0m", "bell\x07"}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if got.stdout != `\u001b[31mred\u001b[0m`+"\n"+`bell\u0007`+"\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
	assertNoEscape(t, got.stdout)
}

// TestLogsFollowWithJSONIsUsage: follow prints text, so it takes no --json.
func TestLogsFollowWithJSONIsUsage(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "-f", "--json")
	got.wantCode(t, ExitUsage)
	if f.fleetCalls != 0 {
		t.Errorf("the command called the daemon %d times for a wrong use", f.fleetCalls)
	}
}

// TestLogsFollowPrintsOnlyNewLines: each read after the first prints the lines
// that the previous read did not hold. The last read finds the instance ended,
// so the follow ends with 0.
func TestLogsFollowPrintsOnlyNewLines(t *testing.T) {
	tests := []struct {
		name     string
		reads    [][]string
		wantOut  string
		wantErr  string
		wantSkip bool
	}{
		{name: "growth", reads: [][]string{{"a", "b"}, {"a", "b", "c"}}, wantOut: "a\nb\nc\n"},
		{name: "no growth", reads: [][]string{{"a", "b"}, {"a", "b"}}, wantOut: "a\nb\n"},
		{name: "a repeated line", reads: [][]string{{"a", "a"}, {"a", "a", "a"}}, wantOut: "a\na\na\n"},
		{name: "the window moved past the last line", reads: [][]string{{"a", "b"}, {"c", "d"}},
			wantOut: "a\nb\nc\nd\n", wantSkip: true},
		{name: "one read of an ended instance", reads: [][]string{{"a"}}, wantOut: "a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The first look is the lookup of the command. Then one look for
			// each read, and the last look finds the instance stopped.
			steps := make([]fleetStep, len(tt.reads)+1)
			for i := range steps {
				steps[i] = fleetStep{insts: logsFleet(apitypes.InstanceReady)}
			}
			steps[len(steps)-1] = fleetStep{insts: logsFleet(apitypes.InstanceStopped)}
			f := &fakeFleet{steps: steps, logSteps: tt.reads}
			got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "-f")
			got.wantCode(t, ExitOK)
			if got.stdout != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.wantOut)
			}
			if !strings.Contains(got.stderr, "The instance ended: stopped.") {
				t.Errorf("stderr = %q, want the end of the instance", got.stderr)
			}
			if skipped := strings.Contains(got.stderr, "... lines skipped ..."); skipped != tt.wantSkip {
				t.Errorf("skipped note = %v, want %v\nstderr: %s", skipped, tt.wantSkip, got.stderr)
			}
		})
	}
}

// TestNewLogLines: the overlap of two reads.
func TestNewLogLines(t *testing.T) {
	tests := []struct {
		name        string
		prev, next  []string
		wantFresh   []string
		wantSkipped bool
	}{
		{"nothing printed yet", nil, []string{"a", "b"}, []string{"a", "b"}, false},
		{"growth", []string{"a", "b"}, []string{"a", "b", "c"}, []string{"c"}, false},
		{"no growth", []string{"a", "b"}, []string{"a", "b"}, []string{}, false},
		{"a repeated line", []string{"a", "a"}, []string{"a", "a", "a"}, []string{"a"}, false},
		{"the longest overlap wins", []string{"a", "b", "a"}, []string{"a", "b", "a", "b"}, []string{"b"}, false},
		{"the window shrank", []string{"a", "b", "c"}, []string{"b", "c"}, []string{}, false},
		{"no overlap", []string{"a", "b"}, []string{"c", "d"}, []string{"c", "d"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fresh, skipped := newLogLines(tt.prev, tt.next)
			if skipped != tt.wantSkipped || strings.Join(fresh, "|") != strings.Join(tt.wantFresh, "|") {
				t.Errorf("newLogLines = %q, %v; want %q, %v", fresh, skipped, tt.wantFresh, tt.wantSkipped)
			}
		})
	}
}

// TestLogsFollowEndsAtOnceForAFailedInstance: a failed instance has nothing more
// to say, so follow prints its kept lines and ends with 0.
func TestLogsFollowEndsAtOnceForAFailedInstance(t *testing.T) {
	failure := &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited, LogTail: []string{"x", "y"}}
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{failedInst("i-1", "demo-mirepoix-9b", failure)}}}}
	got := runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "-f")
	got.wantCode(t, ExitOK)
	if got.stdout != "x\ny\n" || !strings.Contains(got.stderr, "The instance ended: failed.") {
		t.Errorf("stdout = %q, stderr = %q", got.stdout, got.stderr)
	}
}

// TestLogsFollowInterruptWhileACallHangs: a Ctrl+C ends follow at once, even
// while a call to the daemon has not answered, with exit 130.
func TestLogsFollowInterruptWhileACallHangs(t *testing.T) {
	intr := make(chan struct{}, 1)
	f := &fakeFleet{steps: []fleetStep{{insts: logsFleet(apitypes.InstanceReady)}},
		logSteps: [][]string{{"a"}},
		hungFrom: 2,
		hung:     make(chan struct{}, 1)}
	deps := fakeServeDeps(f)
	deps.interrupts = func() (<-chan struct{}, func()) { return intr, func() {} }
	done := make(chan result, 1)
	go func() { done <- runCmd(t, newLogsCmd(deps), "demo-mirepoix-9b", "-f") }()
	<-f.hung
	intr <- struct{}{}
	select {
	case got := <-done:
		got.wantCode(t, exitInterrupted)
		if got.stdout != "a\n" || !strings.Contains(got.stderr, "Stopped following the log of Mirepoix 9B.") {
			t.Errorf("stdout = %q, stderr = %q", got.stdout, got.stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("follow did not end after the interrupt")
	}
}

// TestLogsAgainstDemoDaemon runs the command against a demo daemon of this
// process: the engine log of a loaded model, and of a model whose load failed.
func TestLogsAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2})
	setModelOptions(t, d, "demo-brioche-27b", map[string]any{"load-time": 0.2, "fail": "load"})

	got := runCmd(t, newLoadCmd(fastDeps()), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)

	logs := runCmd(t, newLogsCmd(fastDeps()), "demo-mirepoix-9b", "--json")
	logs.wantCode(t, ExitOK)
	var obj map[string]any
	if err := json.Unmarshal([]byte(logs.stdout), &obj); err != nil {
		t.Fatalf("logs --json: %v\n%s", err, logs.stdout)
	}
	if obj["model"] != "demo-mirepoix-9b" || obj["instance"] == "" {
		t.Errorf("logs --json = %v", obj)
	}
	assertNoEscape(t, logs.stdout)

	runCmd(t, newUnloadCmd(fastDeps()), "demo-mirepoix-9b").wantCode(t, ExitOK)
	failed := runCmd(t, newLoadCmd(fastDeps()), "demo-brioche-27b")
	failed.wantCode(t, exitFailed)
	runCmd(t, newLogsCmd(fastDeps()), "demo-brioche-27b").wantCode(t, ExitOK)
}

// TestAFileOfAnUnknownTypeFitsNoCommand checks that load does not start a
// file of an unknown type by its exact ID, and that unload does not count it
// when a prefix matches it and a loaded model.
func TestAFileOfAnUnknownTypeFitsNoCommand(t *testing.T) {
	tern := apitypes.Model{ID: "gguf-tern-9b-0a1b2c3d", Name: "Tern 9B", Engine: "basalt", Kind: apitypes.ModelKindModel}
	file := apitypes.Model{ID: "gguf-tern-stats-9e8d7c6b", Name: "tern-stats.gguf", Kind: apitypes.ModelKindOther}

	t.Run("load by its exact ID", func(t *testing.T) {
		f := &fakeFleet{models: []apitypes.Model{tern, file}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), file.ID)
		got.wantCode(t, exitNotFound)
		if len(f.started) != 0 {
			t.Errorf("load started %d instances, want none", len(f.started))
		}
	})
	t.Run("unload by a prefix that the file shares", func(t *testing.T) {
		ready := readyInst("i-1", tern.ID)
		stopped := fleetInst("i-1", tern.ID, apitypes.InstanceStopped)
		f := &fakeFleet{models: []apitypes.Model{tern, file}, steps: []fleetStep{
			{insts: []apitypes.Instance{ready}}, {insts: []apitypes.Instance{stopped}},
		}}
		got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "gguf-tern")
		got.wantCode(t, ExitOK)
		if len(f.stopped) != 1 || f.stopped[0] != "i-1" {
			t.Errorf("stopped = %q, want the loaded model i-1", f.stopped)
		}
	})
}

// unconfirmedText is the message of the daemon for an unload that Spork cannot
// confirm. It names no process, so the test needs no process table.
const unconfirmedText = "Spork could not confirm that the engine has ended: the pretend stop failed. " +
	"No process that Spork recorded for it runs now. Unload the model again."

// unconfirmedInst is an instance that ended, and whose end Spork cannot
// confirm. A failed instance keeps its own failure. retrying says whether a try
// runs now.
func unconfirmedInst(id, model string, state apitypes.InstanceState, retrying bool) apitypes.Instance {
	in := fleetInst(id, model, state)
	if state == apitypes.InstanceFailed {
		in.Failure = &apitypes.InstanceFailure{Class: "unknown", Code: apitypes.FailureLoadFailed,
			Message: "The engine reported that the load failed.", LogTail: []string{}}
	}
	in.StopUnconfirmed = &apitypes.InstanceStopUnconfirmed{Retrying: retrying, Message: unconfirmedText}
	return in
}

// TestLoadBusyNamesAnUnconfirmedUnload: a refused load whose earlier unload is
// not confirmed names that unload. It does not say that another model is
// loaded, and it offers no --replace.
func TestLoadBusyNamesAnUnconfirmedUnload(t *testing.T) {
	refused := func(detail map[string]any) *client.Error {
		return &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBusy,
			Message: "Spork could not confirm that the engine of an earlier model has ended.", Detail: detail}
	}
	stuck := unconfirmedInst("i-7", "demo-brioche-27b", apitypes.InstanceStopped, false)
	tests := []struct {
		name  string
		err   *client.Error
		steps []fleetStep
		want  string
	}{
		{name: "the named instance is stuck",
			err:   refused(map[string]any{"instance": "i-7", "reason": apitypes.BusyReasonStopUnconfirmed}),
			steps: []fleetStep{{}, {insts: []apitypes.Instance{stuck}}},
			want:  "Spork could not confirm that Brioche 27B was unloaded, so it loads no model. Try the unload again with spork unload demo-brioche-27b. [busy]"},
		{name: "the named instance is not readable",
			err:   refused(map[string]any{"reason": apitypes.BusyReasonStopUnconfirmed}),
			steps: []fleetStep{{}},
			want:  "Spork could not confirm that a model was unloaded, so it loads no model. Try the unload again with spork unload --all. [busy]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), startErr: tt.err, steps: tt.steps}
			got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
			got.wantCode(t, exitRefused)
			if !strings.Contains(got.stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tt.want)
			}
			for _, not := range []string{"Another model is loaded", "--replace"} {
				if strings.Contains(got.stderr, not) {
					t.Errorf("stderr = %q, want no %q", got.stderr, not)
				}
			}
		})
	}
}

// TestUnloadTriesAnUnconfirmedUnloadAgain: spork unload names an instance whose
// end is not confirmed, and tries the unload again. A try that works ends the
// command as done. A try that fails again ends it as a failure with the message
// of the daemon.
func TestUnloadTriesAnUnconfirmedUnloadAgain(t *testing.T) {
	const model = "demo-mirepoix-9b"
	clean := func(state apitypes.InstanceState) apitypes.Instance {
		if state == apitypes.InstanceFailed {
			return failedInst("i-1", model, &apitypes.InstanceFailure{Class: "unknown", Code: apitypes.FailureLoadFailed,
				Message: "The engine reported that the load failed.", LogTail: []string{}})
		}
		return fleetInst("i-1", model, state)
	}
	tests := []struct {
		name     string
		args     []string
		state    apitypes.InstanceState
		steps    []fleetStep
		wantCode int
		wantOut  string
		wantErr  []string
	}{
		{name: "by name, stopped, the try works", args: []string{model}, state: apitypes.InstanceStopped,
			steps: []fleetStep{
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)}},
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, true)}},
				{insts: []apitypes.Instance{clean(apitypes.InstanceStopped)}},
			},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B.\n"},
		{name: "all, failed, the try works", args: []string{"--all"}, state: apitypes.InstanceFailed,
			steps: []fleetStep{
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceFailed, false)}},
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceFailed, true)}},
				{insts: []apitypes.Instance{clean(apitypes.InstanceFailed)}},
			},
			wantCode: ExitOK, wantOut: "Unloaded Mirepoix 9B.\n"},
		{name: "by name, stopped, the try fails again", args: []string{model}, state: apitypes.InstanceStopped,
			steps: []fleetStep{
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)}},
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, true)}},
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)}},
			},
			wantCode: exitFailed, wantErr: []string{"Spork could not confirm that Mirepoix 9B unloaded.", unconfirmedText, "[stop_failed]"}},
		{name: "all, failed, the try fails again", args: []string{"--all"}, state: apitypes.InstanceFailed,
			steps: []fleetStep{
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceFailed, false)}},
				{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceFailed, false)}},
			},
			wantCode: exitFailed, wantErr: []string{"Spork could not confirm that Mirepoix 9B unloaded.", "[stop_failed]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(), steps: tt.steps}
			got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), tt.args...)
			got.wantCode(t, tt.wantCode)
			if got.stdout != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.wantOut)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr = %q, want %q", got.stderr, want)
				}
			}
			if _, stopped, _ := f.calls(); len(stopped) != 1 {
				t.Errorf("stops = %v, want one try", stopped)
			}
		})
	}
}

// TestUnloadDoesNotReportAnUnconfirmedUnloadAsDone: an unload that ends as
// stopped with the field of an unconfirmed stop is not an unload. It prints no
// "Unloaded".
func TestUnloadDoesNotReportAnUnconfirmedUnloadAsDone(t *testing.T) {
	const model = "demo-mirepoix-9b"
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{
		{insts: []apitypes.Instance{readyInst("i-1", model)}},
		{insts: []apitypes.Instance{unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)}},
	}}
	got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), model)
	got.wantCode(t, exitFailed)
	if strings.Contains(got.stdout, "Unloaded") {
		t.Errorf("stdout = %q, want no Unloaded", got.stdout)
	}
	if !strings.Contains(got.stderr, "Spork could not confirm that Mirepoix 9B unloaded.") {
		t.Errorf("stderr = %q, want the unconfirmed unload", got.stderr)
	}
}

// TestPsListsAnUnconfirmedUnload: spork ps lists an instance whose unload is not
// confirmed without --all, with its state and its message. A cleanly stopped
// instance stays hidden.
func TestPsListsAnUnconfirmedUnload(t *testing.T) {
	const model = "demo-mirepoix-9b"
	stuck := unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)
	clean := fleetInst("i-2", "demo-brioche-27b", apitypes.InstanceStopped)

	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{stuck, clean}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)))
	got.wantCode(t, ExitOK)
	for _, want := range []string{"stopped (unload not confirmed)", "Mirepoix 9B: " + unconfirmedText + "\n"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	}
	if strings.Contains(got.stdout, "i-2") {
		t.Errorf("stdout = %q, want the clean stopped instance hidden", got.stdout)
	}

	f = &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{stuck, clean}}}}
	got = runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, got.stdout)
	}
	if len(obj.Instances) != 1 || obj.Instances[0]["instance"] != "i-1" {
		t.Fatalf("instances = %v, want only i-1", obj.Instances)
	}
	field, ok := obj.Instances[0]["stop_unconfirmed"].(map[string]any)
	if !ok || field["retrying"] != false || field["message"] != unconfirmedText {
		t.Errorf("stop_unconfirmed = %v, want the message with retrying false", obj.Instances[0]["stop_unconfirmed"])
	}
}

// TestPsNamesTheFailureOfAnUnconfirmedUnload: the state of a failed load whose
// unload is not confirmed holds the code of the failure and the note.
func TestPsNamesTheFailureOfAnUnconfirmedUnload(t *testing.T) {
	const model = "demo-mirepoix-9b"
	stopped := unconfirmedInst("i-1", model, apitypes.InstanceStopped, false)
	stopped.Failure = &apitypes.InstanceFailure{Code: apitypes.FailureStopFailed}
	bare := unconfirmedInst("i-1", model, apitypes.InstanceFailed, false)
	bare.Failure = nil
	tests := []struct {
		name string
		in   apitypes.Instance
		want string
	}{
		{"a failed load", unconfirmedInst("i-1", model, apitypes.InstanceFailed, false), "failed (load_failed, unload not confirmed)"},
		{"a failed load whose unload runs again", unconfirmedInst("i-1", model, apitypes.InstanceFailed, true), "failed (load_failed, unload runs again)"},
		{"a stopped model", stopped, "stopped (unload not confirmed)"},
		{"a failed load without a failure", bare, "failed (unload not confirmed)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stateText(tt.in); got != tt.want {
				t.Errorf("stateText = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUnloadCompletesAnUnconfirmedUnload: the completion of spork unload offers
// the model of an instance whose unload is not confirmed, and of no instance
// that ended cleanly.
func TestUnloadCompletesAnUnconfirmedUnload(t *testing.T) {
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{
		unconfirmedInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped, false),
		fleetInst("i-2", "demo-brioche-27b", apitypes.InstanceStopped),
		readyInst("i-3", "demo-garnish-2b-vision"),
	}}}}
	refs, err := unloadRefs()(t.Context(), f)
	if err != nil {
		t.Fatalf("unloadRefs: %v", err)
	}
	var ids []string
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	if want := []string{"demo-mirepoix-9b", "demo-garnish-2b-vision"}; !slices.Equal(ids, want) {
		t.Errorf("completions = %v, want %v", ids, want)
	}
}

// TestPsShowsAnEngineThatFailedInARequest: a ready instance whose engine failed
// inside a request names whether the engine runs. Without a fault it stays
// ready.
func TestPsShowsAnEngineThatFailedInARequest(t *testing.T) {
	const model = "demo-mirepoix-9b"
	withPhase := func(phase apitypes.EngineFaultPhase) apitypes.Instance {
		in := readyInst("i-1", model)
		in.EngineFault = &apitypes.InstanceEngineFault{Phase: phase, Count: 1, LastAt: testNow}
		return in
	}
	tests := []struct {
		name string
		in   apitypes.Instance
		want string
	}{
		{"the engine stopped", withPhase(apitypes.EngineFaultStopped), "ready (engine stopped)"},
		{"the engine starts again", withPhase(apitypes.EngineFaultStarting), "ready (engine starts again)"},
		{"the engine serves again", withPhase(apitypes.EngineFaultServing), "ready"},
		{"no fault", readyInst("i-1", model), "ready"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stateText(tt.in); got != tt.want {
				t.Errorf("stateText = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestMatchModelByName checks the names of a model: the served name and the
// short name, and how a shared name is decided (D1698).
func TestMatchModelByName(t *testing.T) {
	mirepoix := modelRef{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b", Alias: "coder"}
	brioche := modelRef{ID: "demo-brioche-27b", Name: "Brioche 27B", ServedName: "brioche-27b"}
	tests := []struct {
		name     string
		cands    []modelRef
		arg      string
		wantID   string
		wantCode string
	}{
		{name: "a short name", cands: []modelRef{mirepoix, brioche}, arg: "coder", wantID: "demo-mirepoix-9b"},
		{name: "an ID that is the served name of another model",
			cands: []modelRef{
				{ID: "demo-brioche-27b", Name: "Brioche 27B", ServedName: "demo-mirepoix-9b"},
				{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b"},
			},
			arg: "demo-mirepoix-9b", wantID: "demo-mirepoix-9b"},
		{name: "a served name of two models, none loaded",
			cands: []modelRef{
				{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b"},
				{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b"},
			},
			arg: "garnish-2b", wantCode: codeModelAmbiguous},
		{name: "a served name of two models, one loaded",
			cands: []modelRef{
				{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b"},
				{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b", Loaded: true},
			},
			arg: "garnish-2b", wantID: "demo-garnish-2b"},
		{name: "a served name of two models, both loaded",
			cands: []modelRef{
				{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b", Loaded: true},
				{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b", Loaded: true},
			},
			arg: "garnish-2b", wantCode: codeModelAmbiguous},
		{name: "a served name of a loaded model that is the short name of another",
			cands: []modelRef{
				{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b", Loaded: true},
				{ID: "demo-brioche-27b", Name: "Brioche 27B", ServedName: "brioche-27b", Alias: "mirepoix-9b"},
			},
			arg: "mirepoix-9b", wantCode: codeModelAmbiguous},
		{name: "a served name that is the display name of another model",
			cands: []modelRef{
				{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b"},
				{ID: "demo-other", Name: "mirepoix-9b"},
			},
			arg: "mirepoix-9b", wantID: "demo-mirepoix-9b"},
		{name: "a served name in another case", cands: []modelRef{mirepoix, brioche},
			arg: "MIREPOIX-9B", wantCode: apitypes.CodeModelNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := matchModel(tt.cands, tt.arg)
			if tt.wantCode != "" {
				var se serveError
				if !errors.As(err, &se) || se.exit != exitNotFound || se.code != tt.wantCode {
					t.Fatalf("matchModel(%q) error = %v, want code %s and exit 5", tt.arg, err, tt.wantCode)
				}
				if tt.wantCode == codeModelAmbiguous {
					for _, c := range tt.cands {
						if !strings.Contains(se.detail, c.ID) {
							t.Errorf("detail = %q, want the ID %s", se.detail, c.ID)
						}
					}
				}
				return
			}
			if err != nil || got.ID != tt.wantID {
				t.Fatalf("matchModel(%q) = %+v, %v; want %s", tt.arg, got, err, tt.wantID)
			}
		})
	}
}

// TestModelRefs checks which models a command can name, and which of them are
// loaded. A file of an unknown kind is left out, and an ended instance counts
// for nothing.
func TestModelRefs(t *testing.T) {
	models := []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b", Alias: "coder"},
		{ID: "demo-heron-draft", Name: "Heron Draft", Kind: apitypes.ModelKindDraft},
		{ID: "demo-brioche-27b", Name: "Brioche 27B"},
		{ID: "demo-old-file", Name: "Old File", Kind: apitypes.ModelKindOther},
	}
	fleet := []apitypes.Instance{
		readyInst("i-1", "demo-mirepoix-9b"),
		readyInst("i-2", "demo-heron-draft"),
		fleetInst("i-3", "demo-brioche-27b", apitypes.InstanceStopped),
		readyInst("i-4", "demo-garnish-2b-vision"),
	}
	byID := map[string]modelRef{}
	for _, r := range modelRefs(models, fleet) {
		byID[r.ID] = r
	}
	if _, ok := byID["demo-old-file"]; ok {
		t.Errorf("the file of an unknown kind is listed")
	}
	if r := byID["demo-brioche-27b"]; r.Loaded {
		t.Errorf("a model with an ended instance is loaded: %+v", r)
	}
	if r := byID["demo-mirepoix-9b"]; !r.Loaded || r.ServedName != "mirepoix-9b" || r.Alias != "coder" {
		t.Errorf("loaded model = %+v, want loaded with its served name and alias", r)
	}
	if r := byID["demo-heron-draft"]; !r.Loaded || r.Draft {
		t.Errorf("a draft with an instance = %+v, want loaded and not a draft", r)
	}
	if r := byID["demo-garnish-2b-vision"]; !r.Loaded || r.Name != "Garnish 2B Vision" || r.ServedName != "garnish-2b-vision" {
		t.Errorf("an instance without a library model = %+v, want it added", r)
	}
}

// TestLoadTakesTheNamesOfAModel: load takes the served name and the short name
// of a model that is not loaded, and starts the model by its ID.
func TestLoadTakesTheNamesOfAModel(t *testing.T) {
	for _, name := range []string{"mirepoix-9b", "coder"} {
		t.Run(name, func(t *testing.T) {
			models := []apitypes.Model{
				{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Engine: "basalt", Demo: true, ServedName: "mirepoix-9b", Alias: "coder"},
			}
			f := &fakeFleet{models: models,
				startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
				steps:       []fleetStep{{}, {insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
			got := runCmd(t, newLoadCmd(fakeServeDeps(f)), name)
			got.wantCode(t, ExitOK)
			started, _, _ := f.calls()
			if len(started) != 1 || started[0].Model != "demo-mirepoix-9b" {
				t.Errorf("starts = %+v, want one start with the ID", started)
			}
		})
	}
}

// TestLoadOfASharedNameLoadsNothing: a served name that two models share, with
// none loaded, refuses, lists both IDs, and starts nothing.
func TestLoadOfASharedNameLoadsNothing(t *testing.T) {
	models := []apitypes.Model{
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b"},
		{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b"},
	}
	f := &fakeFleet{models: models, steps: []fleetStep{{}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "garnish-2b")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, "model_ambiguous") || !strings.Contains(got.stderr, "demo-garnish-2b-vision") ||
		!strings.Contains(got.stderr, "  demo-garnish-2b  ") {
		t.Errorf("stderr = %q, want the code and both IDs", got.stderr)
	}
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
}

// TestUnloadOfASharedNameStopsTheLoadedModel: one model with a shared served name
// is loaded, so the name means that model and unload stops it. This is the
// behaviour that unload has today.
func TestUnloadOfASharedNameStopsTheLoadedModel(t *testing.T) {
	models := []apitypes.Model{
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b"},
		{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b"},
	}
	ready := readyInst("i-1", "demo-garnish-2b-vision")
	ready.ServedName = "garnish-2b"
	stopped := fleetInst("i-1", "demo-garnish-2b-vision", apitypes.InstanceStopped)
	f := &fakeFleet{models: models, steps: []fleetStep{
		{insts: []apitypes.Instance{ready}}, {insts: []apitypes.Instance{stopped}},
	}}
	got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "garnish-2b")
	got.wantCode(t, ExitOK)
	if _, stopped, _ := f.calls(); len(stopped) != 1 || stopped[0] != "i-1" {
		t.Errorf("stops = %v, want [i-1]", stopped)
	}
}

// TestLogsTakesTheNamesOfAModel: logs takes the served name and the short name of
// a model whose instance has ended.
func TestLogsTakesTheNamesOfAModel(t *testing.T) {
	for _, name := range []string{"mirepoix-9b", "coder"} {
		t.Run(name, func(t *testing.T) {
			models := []apitypes.Model{
				{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b", Alias: "coder"},
			}
			f := &fakeFleet{models: models,
				steps:    []fleetStep{{insts: logsFleet(apitypes.InstanceStopped)}},
				logSteps: [][]string{{"one"}}}
			got := runCmd(t, newLogsCmd(fakeServeDeps(f)), name)
			got.wantCode(t, ExitOK)
			if got.stdout != "one\n" {
				t.Errorf("stdout = %q, want the log line", got.stdout)
			}
		})
	}
}

// TestModelHelpNamesEveryName: the long help of each command that takes a MODEL
// names the names that the command takes.
func TestModelHelpNamesEveryName(t *testing.T) {
	deps := fakeServeDeps(&fakeFleet{})
	cmds := map[string]*cobra.Command{
		"load":   newLoadCmd(deps),
		"unload": newUnloadCmd(deps),
		"logs":   newLogsCmd(deps),
		"run":    newRunCmd(&runDeps{serveDeps: deps}),
		"fit":    newFitCmd(&fitDeps{serve: deps}),

		"recipes list": newRecipesListCmd(&recipesDeps{serveDeps: deps}),
		"recipes show": newRecipesShowCmd(&recipesDeps{serveDeps: deps}),
		"recipes set":  newRecipesSetCmd(&recipesDeps{serveDeps: deps}),
		"recipes rm":   newRecipesRmCmd(&recipesDeps{serveDeps: deps}),
	}
	for name, cmd := range cmds {
		if !strings.Contains(cmd.Long, modelArgHelp) {
			t.Errorf("%s: the long help does not hold modelArgHelp:\n%s", name, cmd.Long)
		}
	}
}

// TestMatchLibraryReadsTheInstancesOnlyAfterARefusal: the instances are read
// once, and only when the library alone does not decide.
func TestMatchLibraryReadsTheInstancesOnlyAfterARefusal(t *testing.T) {
	models := []apitypes.Model{{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B"}}
	loaded := []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}
	loaded[0].ServedName = "mirepoix-9b"
	match := func(cands []modelRef) error {
		_, err := matchModel(cands, "mirepoix-9b")
		return err
	}
	tests := []struct {
		name      string
		readErr   error
		fleet     []apitypes.Instance
		wantErr   bool
		wantReads int
	}{
		{name: "a loaded model owns the name", fleet: loaded, wantReads: 1},
		{name: "the instances cannot be read", readErr: errors.New("no answer"), wantReads: 1, wantErr: true},
		{name: "no instance is listed", wantReads: 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			read := func(context.Context) ([]apitypes.Instance, error) {
				reads++
				return tt.fleet, tt.readErr
			}
			err := matchLibrary(context.Background(), models, read, match)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, want an error: %v", err, tt.wantErr)
			}
			if reads != tt.wantReads {
				t.Errorf("reads = %d, want %d", reads, tt.wantReads)
			}
		})
	}
}

// TestMatchLibraryMakesNoCallWhenTheLibraryMatches: a name that the library
// decides on its own reads no instance.
func TestMatchLibraryMakesNoCallWhenTheLibraryMatches(t *testing.T) {
	models := []apitypes.Model{{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b"}}
	reads := 0
	read := func(context.Context) ([]apitypes.Instance, error) {
		reads++
		return nil, nil
	}
	err := matchLibrary(context.Background(), models, read, func(cands []modelRef) error {
		_, err := matchModel(cands, "mirepoix-9b")
		return err
	})
	if err != nil || reads != 0 {
		t.Errorf("error = %v, reads = %d; want no error and no read", err, reads)
	}
}

// recipesOf returns the saved recipes of a demo model, for a settings answer.
func recipesOf(names ...string) []apitypes.LaunchRecipe {
	var out []apitypes.LaunchRecipe
	for _, n := range names {
		out = append(out, apitypes.LaunchRecipe{Name: n, Options: map[string]any{"max-context": 32768}})
	}
	return out
}

// TestLoadSendsTheRecipe checks that each form of a recipe name starts the
// model with that recipe, and no other option.
func TestLoadSendsTheRecipe(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"flag", []string{"demo-mirepoix-9b", "--recipe", "long"}},
		{"colon", []string{"demo-mirepoix-9b:long"}},
		{"display name and colon", []string{"Mirepoix 9B:long"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels(),
				startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)}
			args := append(append([]string(nil), tt.args...), "--no-wait")
			got := runCmd(t, newLoadCmd(fakeServeDeps(f)), args...)
			got.wantCode(t, ExitOK)
			started, _, _ := f.calls()
			if len(started) != 1 {
				t.Fatalf("starts = %+v, want one", started)
			}
			if s := started[0]; s.Model != "demo-mirepoix-9b" || s.Recipe != "long" || s.Replace != "" || len(s.Options) != 0 {
				t.Errorf("start = %+v, want the model with the recipe and no options", s)
			}
			if !strings.Contains(got.stdout, `Spork is loading Mirepoix 9B with the recipe "long". See it with spork ps.`) {
				t.Errorf("stdout = %q", got.stdout)
			}
		})
	}
}

// TestLoadWithoutARecipeSendsNone checks that a load with no recipe sends no
// recipe, and keeps its text.
func TestLoadWithoutARecipeSendsNone(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--no-wait")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 || started[0].Recipe != "" {
		t.Errorf("starts = %+v, want one start with no recipe", started)
	}
	if got.stdout != "Spork is loading Mirepoix 9B. See it with spork ps.\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
}

// TestLoadRecipeNamedTwice checks that a recipe named in two places, or an
// empty name, is a wrong use that starts nothing.
func TestLoadRecipeNamedTwice(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"flag and colon", []string{"demo-mirepoix-9b:long", "--recipe", "long"}, "name the recipe once"},
		{"the same name twice", []string{"demo-mirepoix-9b:long", "--recipe", "long", "--no-wait"}, "name the recipe once"},
		{"empty flag", []string{"demo-mirepoix-9b", "--recipe", ""}, "--recipe needs a name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels()}
			got := runCmd(t, newLoadCmd(fakeServeDeps(f)), tt.args...)
			got.wantCode(t, ExitUsage)
			if !strings.Contains(got.stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tt.want)
			}
			if started, _, _ := f.calls(); len(started) != 0 {
				t.Errorf("starts = %+v, want none", started)
			}
		})
	}
}

// TestLoadUnknownRecipe checks that a recipe the model does not have ends the
// command with its code, lists the saved recipes, and stops nothing.
func TestLoadUnknownRecipe(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startErr: &client.Error{Status: http.StatusNotFound, Code: apitypes.CodeRecipeNotFound,
			Message: "The model has no such recipe."},
		steps:    []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}},
		settings: apitypes.ModelSettingsResponse{Recipes: recipesOf("long", "short")}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "nope", "--replace")
	got.wantCode(t, exitRefused)
	for _, want := range []string{`Mirepoix 9B has no recipe "nope".`, "Saved recipes:", "  long", "  short", "[recipe_not_found]"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
	}
	if _, stopped, _ := f.calls(); len(stopped) != 0 {
		t.Errorf("stops = %v, want none", stopped)
	}
}

// TestLoadUnknownRecipeWithoutSettings checks that when the settings cannot be
// read, the refusal of the daemon stays.
func TestLoadUnknownRecipeWithoutSettings(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startErr: &client.Error{Status: http.StatusNotFound, Code: apitypes.CodeRecipeNotFound,
			Message: "The model has no such recipe."},
		settingsErr: errors.New("no answer")}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "nope")
	got.wantCode(t, exitRefused)
	if !strings.Contains(got.stderr, "The model has no such recipe.") || !strings.Contains(got.stderr, "[recipe_not_found]") {
		t.Errorf("stderr = %q, want the refusal of the daemon", got.stderr)
	}
	if strings.Contains(got.stderr, "Saved recipes") {
		t.Errorf("stderr = %q, want no list of recipes", got.stderr)
	}
}

// TestLoadRecipeOfALoadedModel checks that a model loaded without the recipe is
// not taken for it: a start is sent, and the daemon's busy answer gives the new
// text. The command does not say that the model is already loaded.
func TestLoadRecipeOfALoadedModel(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBusy,
			Message: "Another instance runs.", Detail: map[string]any{"instance": "i-1"}},
		steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "long")
	got.wantCode(t, exitRefused)
	want := "Mirepoix 9B is loaded without a recipe. Unload it first with spork unload demo-mirepoix-9b, or pass --replace. [busy]"
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
	if strings.Contains(got.stdout+got.stderr, "already loaded") {
		t.Errorf("output says the model is already loaded: stdout %q, stderr %q", got.stdout, got.stderr)
	}
	if started, _, _ := f.calls(); len(started) != 1 || started[0].Recipe != "long" {
		t.Errorf("starts = %+v, want one start with the recipe", started)
	}
}

// TestLoadRecipeReplacesTheSameModel checks that --replace replaces the
// instance of the same model when the recipe differs.
func TestLoadRecipeReplacesTheSameModel(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-2", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "long", "--replace", "--no-wait")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 || started[0].Replace != "i-1" || started[0].Recipe != "long" {
		t.Errorf("starts = %+v, want one replacing i-1 with the recipe", started)
	}
}

// TestLoadRecipeAttachesToTheQueuedSwap checks that a load with the recipe
// attaches to the queued swap to it, while the model is still loaded without
// it. No second start is sent.
func TestLoadRecipeAttachesToTheQueuedSwap(t *testing.T) {
	queued := fleetInst("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued)
	queued.Recipe = "long"
	f := &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b"), queued}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "long", "--no-wait")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
}

// TestLoadSameRecipeIsLoaded checks that a model that is ready with the recipe
// starts nothing.
func TestLoadSameRecipeIsLoaded(t *testing.T) {
	ready := readyInst("i-1", "demo-mirepoix-9b")
	ready.Recipe = "long"
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{ready}}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--recipe", "long")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
	if !strings.Contains(got.stdout, `Mirepoix 9B is ready with the recipe "long". Clients call it as mirepoix-9b.`) {
		t.Errorf("stdout = %q", got.stdout)
	}
}

// TestPsShowsTheRecipe checks that the RECIPE column shows when a listed model
// has a recipe, and that a row without one shows a dash.
func TestPsShowsTheRecipe(t *testing.T) {
	withRecipe := readyInst("i-1", "demo-mirepoix-9b")
	withRecipe.Recipe = "long"
	f := &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{withRecipe, readyInst("i-2", "demo-brioche-27b")}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)))
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSpace(got.stdout), "\n")
	if len(lines) != 3 {
		t.Fatalf("stdout = %q, want a header and two rows", got.stdout)
	}
	if h := strings.Fields(lines[0]); len(h) < 3 || h[1] != "SERVED" || h[3] != "RECIPE" {
		t.Errorf("header = %q, want SERVED AS then RECIPE", lines[0])
	}
	if row := strings.Fields(lines[1]); len(row) < 4 || row[2] != "long" {
		t.Errorf("row = %q, want the recipe long", lines[1])
	}
	if row := strings.Fields(lines[2]); len(row) < 4 || row[2] != "-" {
		t.Errorf("row = %q, want a dash for the recipe", lines[2])
	}
}

// TestPsHasNoRecipeColumnWithoutARecipe checks that the column is left out
// when no listed model has a recipe.
func TestPsHasNoRecipeColumnWithoutARecipe(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)))
	got.wantCode(t, ExitOK)
	if strings.Contains(got.stdout, "RECIPE") {
		t.Errorf("stdout = %q, want no RECIPE column", got.stdout)
	}
}

// TestPsJSONRecipe checks that --json holds the recipe as its own key, which is
// null for a load without one.
func TestPsJSONRecipe(t *testing.T) {
	withRecipe := readyInst("i-1", "demo-mirepoix-9b")
	withRecipe.Recipe = "long"
	f := &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{withRecipe, readyInst("i-2", "demo-brioche-27b")}}}}
	got := runCmd(t, newPsCmd(fakeServeDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Instances []map[string]any `json:"instances"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil || len(obj.Instances) != 2 {
		t.Fatalf("stdout = %q, err %v", got.stdout, err)
	}
	if v := obj.Instances[0]["recipe"]; v != "long" {
		t.Errorf("recipe = %v, want long", v)
	}
	v, ok := obj.Instances[1]["recipe"]
	if !ok || v != nil {
		t.Errorf("recipe = %v (present %v), want null", v, ok)
	}
}

// TestLoadRecipeAgainstDemoDaemon runs the recipe path against a demo daemon:
// the recipe is saved, a load with it starts, an unknown recipe with --replace
// stops nothing, and a chat with the recipe is answered.
func TestLoadRecipeAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.1})
	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := apitypes.RecipeRequest{Options: map[string]any{"load-time": 0.1}}
	if err := c.Do(context.Background(), http.MethodPut, "/api/v1/models/demo-mirepoix-9b/recipes/long", req, nil); err != nil {
		t.Fatalf("save the recipe: %v", err)
	}

	got := runCmd(t, newLoadCmd(fastDeps()), "demo-mirepoix-9b", "--recipe", "long")
	got.wantCode(t, ExitOK)
	ps := runCmd(t, newPsCmd(fastDeps()), "--json")
	ps.wantCode(t, ExitOK)
	var obj struct {
		Instances []struct {
			Instance string  `json:"instance"`
			State    string  `json:"state"`
			Recipe   *string `json:"recipe"`
		} `json:"instances"`
	}
	if err := json.Unmarshal([]byte(ps.stdout), &obj); err != nil || len(obj.Instances) != 1 {
		t.Fatalf("ps --json = %q, err %v", ps.stdout, err)
	}
	first := obj.Instances[0]
	if first.Recipe == nil || *first.Recipe != "long" || first.State != "ready" {
		t.Fatalf("instance = %+v, want ready with the recipe long", first)
	}

	bad := runCmd(t, newLoadCmd(fastDeps()), "demo-mirepoix-9b", "--recipe", "nope", "--replace")
	bad.wantCode(t, exitRefused)
	if !strings.Contains(bad.stderr, "[recipe_not_found]") {
		t.Errorf("stderr = %q, want recipe_not_found", bad.stderr)
	}
	ps = runCmd(t, newPsCmd(fastDeps()), "--json")
	ps.wantCode(t, ExitOK)
	if err := json.Unmarshal([]byte(ps.stdout), &obj); err != nil || len(obj.Instances) != 1 ||
		obj.Instances[0].Instance != first.Instance || obj.Instances[0].State != "ready" {
		t.Errorf("after the refusal, ps --json = %q, want the same ready instance", ps.stdout)
	}

	rd := defaultRunDeps()
	rd.serveDeps = fastDeps()
	chat := runWithInput(t, newRunCmd(rd), strings.NewReader(""), "demo-mirepoix-9b:long", "hello")
	chat.wantCode(t, ExitOK)
}
