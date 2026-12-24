package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// The IDs of the saved runs of these tests.
const (
	benchIDA = "b-20261224-101500-0a1b2c3d"
	benchIDB = "b-20261224-093000-9f8e7d6c"
)

// fakeBench is a benchAPI that answers from fixed values and keeps what the
// command sent. Its fleet answers the instances before the first start, and
// the instances after it.
type fakeBench struct {
	*fakeFleet

	bmu        sync.Mutex
	looks      []apitypes.BenchListResponse
	listErrs   map[int]error
	listCalls  int
	starts     int
	startRun   apitypes.BenchRun
	benchErr   error
	saved      apitypes.BenchRun
	savedErr   error
	cancels    []string
	cancelRun  apitypes.BenchRun
	cancelErr  error
	hangCancel bool
	// before and after answer Fleet until the first start and after it.
	before, after []apitypes.Instance
	// switchAt, when set, makes Fleet answer after from that call on.
	switchAt   int
	fleetCalls int
	// honorCtx makes StartBench give up when its context ends.
	honorCtx bool
}

// Fleet answers the instances of the fake, before and after the first start.
func (f *fakeBench) Fleet(context.Context) ([]apitypes.Instance, error) {
	f.mu.Lock()
	started := len(f.started)
	f.fleetCalls++
	calls := f.fleetCalls
	f.mu.Unlock()
	if f.switchAt > 0 && calls >= f.switchAt {
		return f.after, nil
	}
	if started == 0 {
		return f.before, nil
	}
	return f.after, nil
}

// BenchList answers the looks in turn, and the last one again.
func (f *fakeBench) BenchList(context.Context) (apitypes.BenchListResponse, error) {
	f.bmu.Lock()
	defer f.bmu.Unlock()
	i := f.listCalls
	f.listCalls++
	if err := f.listErrs[i]; err != nil {
		return apitypes.BenchListResponse{}, err
	}
	if len(f.looks) == 0 {
		return apitypes.BenchListResponse{Results: []apitypes.BenchSummary{}}, nil
	}
	return f.looks[min(i, len(f.looks)-1)], nil
}

// StartBench records the start and answers the run that the test set.
// With honorCtx the start gives up when its context ends. It yields for a
// while first, so a context that an interrupt cancels in another goroutine has
// time to end.
func (f *fakeBench) StartBench(ctx context.Context) (apitypes.BenchRun, error) {
	if f.honorCtx {
		for i := 0; i < 1000 && ctx.Err() == nil; i++ {
			runtime.Gosched()
		}
		if err := ctx.Err(); err != nil {
			return apitypes.BenchRun{}, err
		}
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	f.starts++
	if f.benchErr != nil {
		return apitypes.BenchRun{}, f.benchErr
	}
	return f.startRun, nil
}

// BenchByID answers the saved run.
func (f *fakeBench) BenchByID(context.Context, string) (apitypes.BenchRun, error) {
	f.bmu.Lock()
	defer f.bmu.Unlock()
	return f.saved, f.savedErr
}

// CancelBench records the cancel. With hangCancel it waits until its context ends.
func (f *fakeBench) CancelBench(ctx context.Context, id string) (apitypes.BenchRun, error) {
	f.bmu.Lock()
	f.cancels = append(f.cancels, id)
	hang := f.hangCancel
	f.bmu.Unlock()
	if hang {
		<-ctx.Done()
		return apitypes.BenchRun{}, ctx.Err()
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	return f.cancelRun, f.cancelErr
}

// benchCalls returns the starts and the cancels that the fake got.
func (f *fakeBench) benchCalls() (int, []string) {
	f.bmu.Lock()
	defer f.bmu.Unlock()
	return f.starts, append([]string(nil), f.cancels...)
}

// benchDepsFor returns the dependencies of the bench commands with the fake.
// The look is one millisecond.
func benchDepsFor(f *fakeBench) *benchDeps {
	return &benchDeps{
		serveDeps: fakeServeDeps(f.fakeFleet),
		bench:     func(config.Layout) (benchAPI, error) { return f, nil },
		every:     time.Millisecond,
	}
}

// interruptsOf makes the interrupts of the command: a channel that holds n
// Ctrl+C presses.
func interruptsOf(deps *benchDeps, n int) {
	ch := make(chan struct{}, n)
	for range n {
		ch <- struct{}{}
	}
	deps.interrupts = func() (<-chan struct{}, func()) { return ch, func() {} }
}

// f64 returns a pointer to v.
func benchNum(v float64) *float64 { return &v }

// benchCaseOf returns a case with the medians of the given values, and three
// measured requests.
func benchCaseOf(id string, ttft, decode, prompt *float64) apitypes.BenchCaseResult {
	sample := apitypes.BenchSample{OutputTokens: 256, TTFTSeconds: 0.1}
	return apitypes.BenchCaseResult{
		ID: id, Kind: apitypes.BenchKindGeneration, MaxTokens: 256,
		Samples: []apitypes.BenchSample{sample, sample, sample},
		Median:  apitypes.BenchMedians{TTFTSeconds: ttft, DecodeTokensPerSecond: decode, PromptTokensPerSecond: prompt},
	}
}

// savedRunOf returns a run of the demo model in the state, with one case of
// the invented numbers.
func savedRunOf(id string, state apitypes.BenchState) apitypes.BenchRun {
	ended := testNow.Add(2 * time.Minute)
	run := apitypes.BenchRun{
		ID: id, State: state, StartedAt: testNow, EndedAt: &ended,
		Suite:    "v1",
		Settings: apitypes.BenchSettings{Temperature: 0, Runs: 3, WarmupRuns: 1},
		Target: apitypes.BenchTarget{
			InstanceID: "i-1", Model: "demo-mirepoix-9b", ModelName: "Mirepoix 9B", ServedName: "mirepoix-9b",
			Engine: "basalt", EngineName: "Basalt", EngineVersion: "0.11.0", ContextLength: 32768,
		},
		Cases: []apitypes.BenchCaseResult{benchCaseOf("conversation", benchNum(0.12), benchNum(41.3), benchNum(520.4))},
	}
	if state == apitypes.BenchFailed {
		run.Failure = &apitypes.BenchFailure{Code: apitypes.BenchFailureRequest, Message: "the engine said no"}
	}
	if state == apitypes.BenchCancelled {
		run.Failure = &apitypes.BenchFailure{Code: apitypes.BenchFailureCancelled, Message: "canceled"}
	}
	return run
}

// heldRunOf returns a run of the demo model that the daemon still holds.
func heldRunOf(id string, state apitypes.BenchState, step, run int, ca string) apitypes.BenchRun {
	r := savedRunOf(id, state)
	r.EndedAt = nil
	r.Failure = nil
	r.Progress = apitypes.BenchProgress{Step: step, Steps: 16, Case: ca, Run: run, Runs: 3}
	return r
}

// readyFleet is the fleet of one ready demo model.
func benchReadyFleet() []apitypes.Instance {
	return []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}
}

// newFakeBench returns a fake with the library of the demo models and the
// instances that the fleet answers.
func newFakeBench(before, after []apitypes.Instance) *fakeBench {
	return &fakeBench{
		fakeFleet: &fakeFleet{models: demoModels()},
		before:    before,
		after:     after,
		saved:     savedRunOf(benchIDA, apitypes.BenchDone),
		startRun:  heldRunOf(benchIDA, apitypes.BenchRunning, 1, 0, ""),
	}
}

// TestBenchPrintsTheSavedRecord: the table has the numbers of the saved run,
// not the numbers of the last look at the run that the daemon held.
func TestBenchPrintsTheSavedRecord(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	held := heldRunOf(benchIDA, apitypes.BenchRunning, 16, 3, "prose")
	held.Cases = []apitypes.BenchCaseResult{benchCaseOf("conversation", benchNum(9.9), benchNum(1.0), benchNum(1.0))}
	f.looks = []apitypes.BenchListResponse{{}, {Running: &held}, {}}

	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	want := "Mirepoix 9B with Basalt 0.11.0, context 32,768 tokens\n\n" +
		"CASE          FIRST TOKEN  DECODE SPEED  PROMPT SPEED\n" +
		"conversation  0.12 s       41.3 tok/s    520 tok/s\n\n" +
		"Each value is the median of 3 requests. The warm-up does not count.\n" +
		"Benchmark: " + benchIDA + "\n" +
		"Make a device report with it: spork report --run " + benchIDA + "\n"
	if got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
}

// TestBenchJSON: standard output is one document, a missing number is null,
// and standard error holds the human text.
func TestBenchJSON(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.saved.Cases = []apitypes.BenchCaseResult{benchCaseOf("conversation", benchNum(0.12), benchNum(41.3), nil)}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b", "--json")
	got.wantCode(t, ExitOK)

	var doc map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, got.stdout)
	}
	for _, key := range []string{"id", "state", "failure_code", "started_at", "ended_at", "model", "model_name",
		"engine", "engine_version", "context_length", "suite", "runs", "cases"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("the document has no key %q", key)
		}
	}
	if doc["failure_code"] != nil {
		t.Errorf("failure_code = %v, want null for a finished run", doc["failure_code"])
	}
	cases, _ := doc["cases"].([]any)
	if len(cases) != 1 {
		t.Fatalf("cases = %v, want one case", doc["cases"])
	}
	c := cases[0].(map[string]any)
	if c["prompt_tokens_per_second"] != nil {
		t.Errorf("prompt_tokens_per_second = %v, want null", c["prompt_tokens_per_second"])
	}
	if strings.Contains(got.stdout, "Measuring") {
		t.Errorf("stdout holds the human text: %q", got.stdout)
	}
	if !strings.Contains(got.stderr, "Measuring Mirepoix 9B") {
		t.Errorf("stderr lacks the progress line: %q", got.stderr)
	}
}

// TestBenchShowsEachCase: without a terminal, each change of the progress is a
// line on standard error.
func TestBenchShowsEachCase(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.looks = []apitypes.BenchListResponse{
		{},
		{Running: ptrRun(heldRunOf(benchIDA, apitypes.BenchRunning, 1, 0, ""))},
		{Running: ptrRun(heldRunOf(benchIDA, apitypes.BenchRunning, 2, 1, "conversation"))},
		{Running: ptrRun(heldRunOf(benchIDA, apitypes.BenchDone, 16, 3, "prompt-2000"))},
		{},
	}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	for _, line := range []string{
		"Step 1 of 16: warm-up, not counted",
		"Step 2 of 16: conversation, run 1 of 3",
		"Saving the result",
	} {
		if !strings.Contains(got.stderr, line) {
			t.Errorf("stderr lacks %q:\n%s", line, got.stderr)
		}
		if strings.Contains(got.stdout, line) {
			t.Errorf("stdout holds the progress %q", line)
		}
	}
}

// ptrRun returns a pointer to a run.
func ptrRun(r apitypes.BenchRun) *apitypes.BenchRun { return &r }

// TestBenchTakesTheLoadedModel: with the model ready, no instance starts.
func TestBenchTakesTheLoadedModel(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 0 {
		t.Errorf("the command started %d instances, want none", len(started))
	}
	if starts, _ := f.benchCalls(); starts != 1 {
		t.Errorf("benchmark starts = %d, want 1", starts)
	}
}

// TestBenchLoadsTheModelFirst: with nothing loaded, the instance starts, then
// one benchmark. Standard output holds no text of the load.
func TestBenchLoadsTheModelFirst(t *testing.T) {
	f := newFakeBench(nil, benchReadyFleet())
	f.startAnswer = fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 {
		t.Fatalf("instance starts = %d, want 1", len(started))
	}
	if starts, _ := f.benchCalls(); starts != 1 {
		t.Errorf("benchmark starts = %d, want 1", starts)
	}
	if strings.Contains(got.stdout, "ready") || strings.Contains(got.stdout, "loaded") {
		t.Errorf("stdout holds text of the load: %q", got.stdout)
	}
}

// TestBenchFollowsTheRulesOfLoad: another model, another recipe, a pinned model,
// and a swap with --replace.
func TestBenchFollowsTheRulesOfLoad(t *testing.T) {
	other := []apitypes.Instance{readyInst("i-2", "demo-brioche-27b")}
	mirepoix := []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}
	tests := []struct {
		name     string
		before   []apitypes.Instance
		after    []apitypes.Instance
		args     []string
		startErr *client.Error
		wantExit int
		wantText []string
		check    func(t *testing.T, f *fakeBench)
	}{
		{
			name: "another model is loaded", before: other, args: []string{"demo-mirepoix-9b"},
			startErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBusy, Detail: map[string]any{"instance": "i-2"}},
			wantExit: exitRefused, wantText: []string{"[busy]", "or pass --replace"},
			check: func(t *testing.T, f *fakeBench) {
				if starts, _ := f.benchCalls(); starts != 0 {
					t.Errorf("benchmark starts = %d, want none", starts)
				}
			},
		},
		{
			name: "the same model is loaded with another recipe", before: mirepoix, args: []string{"demo-mirepoix-9b", "--recipe", "long"},
			startErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBusy, Detail: map[string]any{"instance": "i-1"}},
			wantExit: exitRefused, wantText: []string{"[busy]", "is loaded without a recipe"},
		},
		{
			name: "another pinned model is loaded", before: other, args: []string{"demo-mirepoix-9b", "--replace"},
			startErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeModelPinned, Detail: map[string]any{"instance": "i-2"}},
			wantExit: exitRefused, wantText: []string{"[model_pinned]", "--replace-pinned"},
		},
		{
			name: "a swap with --replace names the loaded instance", before: other,
			after: mirepoix, args: []string{"demo-mirepoix-9b", "--replace"},
			wantExit: ExitOK,
			check: func(t *testing.T, f *fakeBench) {
				started, _, _ := f.calls()
				if len(started) != 1 || started[0].Replace != "i-2" {
					t.Fatalf("starts = %+v, want one that replaces i-2", started)
				}
				if starts, _ := f.benchCalls(); starts != 1 {
					t.Errorf("benchmark starts = %d, want 1", starts)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeBench(tt.before, tt.after)
			if tt.after == nil {
				f.after = tt.before
			}
			if tt.startErr != nil {
				f.startErr = tt.startErr
			}
			f.startAnswer = fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)
			got := runCmd(t, newBenchCmd(benchDepsFor(f)), tt.args...)
			got.wantCode(t, tt.wantExit)
			for _, want := range tt.wantText {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
				}
			}
			if tt.check != nil {
				tt.check(t, f)
			}
		})
	}
}

// TestBenchRefusesWhileOneRuns: a held run in the first look refuses the
// command before any load, even with --replace and another model loaded.
func TestBenchRefusesWhileOneRuns(t *testing.T) {
	other := []apitypes.Instance{readyInst("i-2", "demo-brioche-27b")}
	f := newFakeBench(other, other)
	held := heldRunOf(benchIDB, apitypes.BenchRunning, 2, 1, "conversation")
	f.looks = []apitypes.BenchListResponse{{Running: &held}}

	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitRefused)
	if !strings.Contains(got.stderr, "["+apitypes.CodeBenchBusy+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	started, _, _ := f.calls()
	if len(started) != 0 {
		t.Errorf("the command started %d instances, want none", len(started))
	}
	if starts, _ := f.benchCalls(); starts != 0 {
		t.Errorf("benchmark starts = %d, want none", starts)
	}
}

// TestBenchStopsWhenAnotherModelIsMeasured: a run on another instance is
// canceled, and the command ends with 7.
func TestBenchStopsWhenAnotherModelIsMeasured(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.startRun.Target.InstanceID = "i-9"
	f.cancelRun = savedRunOf(benchIDA, apitypes.BenchCancelled)
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	if !strings.Contains(got.stderr, "["+apitypes.BenchFailureModelChanged+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	if _, cancels := f.benchCalls(); len(cancels) != 1 || cancels[0] != benchIDA {
		t.Errorf("cancels = %v, want the run %s", cancels, benchIDA)
	}
}

// TestBenchStopsWhenTheRunEndedBeforeTheCancel: a run that has ended already
// is the model change that the command reports, with 7 and the same code.
func TestBenchStopsWhenTheRunEndedBeforeTheCancel(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.startRun.Target.InstanceID = "i-9"
	f.cancelErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBenchNotRunning}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	if !strings.Contains(got.stderr, "["+apitypes.BenchFailureModelChanged+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
}

// TestBenchSwapsAPinnedModelWithBothFlags: --replace --replace-pinned sends both
// flags, and the replaced instance is named.
func TestBenchSwapsAPinnedModelWithBothFlags(t *testing.T) {
	other := []apitypes.Instance{readyInst("i-2", "demo-brioche-27b")}
	f := newFakeBench(other, benchReadyFleet())
	f.startAnswer = fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b", "--replace", "--replace-pinned")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 || !started[0].ReplacePinned || started[0].Replace != "i-2" {
		t.Errorf("start = %+v, want one that replaces i-2 with ReplacePinned", started)
	}
}

// TestBenchAttachesToALoadThatStarted: a model that is loading is waited for,
// then measured, and no second load is sent.
func TestBenchAttachesToALoadThatStarted(t *testing.T) {
	f := newFakeBench([]apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceLoading)}, benchReadyFleet())
	f.switchAt = 3
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 0 {
		t.Errorf("the command sent %d loads, want none to attach", len(started))
	}
	if starts, _ := f.benchCalls(); starts != 1 {
		t.Errorf("benchmark starts = %d, want 1", starts)
	}
	if !strings.Contains(got.stderr, "is ready") {
		t.Errorf("stderr lacks the wait for the load:\n%s", got.stderr)
	}
}

// TestBenchKeepsTheRunIDWhenCtrlCComesDuringTheStart: an interrupt during the
// start request does not cancel the request, so the command gets the ID and
// cancels that run.
func TestBenchKeepsTheRunIDWhenCtrlCComesDuringTheStart(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.honorCtx = true
	held := heldRunOf(benchIDA, apitypes.BenchRunning, 2, 1, "conversation")
	f.looks = []apitypes.BenchListResponse{{}, {Running: &held}}
	f.cancelRun = savedRunOf(benchIDA, apitypes.BenchCancelled)
	deps := benchDepsFor(f)
	deps.every = 1 << 62
	interruptsOf(deps, 1)
	got := runCmd(t, newBenchCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, exitInterrupted)
	if _, cancels := f.benchCalls(); len(cancels) != 1 || cancels[0] != benchIDA {
		t.Errorf("cancels = %v, want exactly %s", cancels, benchIDA)
	}
}

// TestBenchCtrlCCancelsTheRun: one Ctrl+C cancels the run once, and the
// command ends with 130.
func TestBenchCtrlCCancelsTheRun(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		f := newFakeBench(benchReadyFleet(), benchReadyFleet())
		held := heldRunOf(benchIDA, apitypes.BenchRunning, 2, 1, "conversation")
		f.looks = []apitypes.BenchListResponse{{}, {Running: &held}}
		f.cancelRun = savedRunOf(benchIDA, apitypes.BenchCancelled)
		deps := benchDepsFor(f)
		deps.every = 1 << 62 // Only the interrupt ends the wait.
		interruptsOf(deps, 1)

		args := []string{"demo-mirepoix-9b"}
		if asJSON {
			args = append(args, "--json")
		}
		got := runCmd(t, newBenchCmd(deps), args...)
		got.wantCode(t, exitInterrupted)
		if !strings.Contains(got.stderr, "Canceled the benchmark "+benchIDA) {
			t.Errorf("json=%v: stderr = %q, want the cancel", asJSON, got.stderr)
		}
		if _, cancels := f.benchCalls(); len(cancels) != 1 || cancels[0] != benchIDA {
			t.Errorf("json=%v: cancels = %v, want exactly %s", asJSON, cancels, benchIDA)
		}
		if asJSON && !strings.Contains(got.stdout, `"state": "cancelled"`) {
			t.Errorf("stdout = %q, want the state cancelled", got.stdout)
		}
	}
}

// TestBenchSecondCtrlCEndsTheWait: a second Ctrl+C ends the wait for a cancel
// that does not come.
func TestBenchSecondCtrlCEndsTheWait(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	held := heldRunOf(benchIDA, apitypes.BenchRunning, 2, 1, "conversation")
	f.looks = []apitypes.BenchListResponse{{}, {Running: &held}}
	f.hangCancel = true
	deps := benchDepsFor(f)
	deps.every = 1 << 62
	interruptsOf(deps, 2)

	got := runCmd(t, newBenchCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, exitInterrupted)
	if !strings.Contains(got.stderr, "Stopped waiting.") {
		t.Errorf("stderr = %q, want Stopped waiting.", got.stderr)
	}
}

// TestBenchCancelThatFails: each failure of the cancel has its exit code.
func TestBenchCancelThatFails(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantExit int
		wantText string
	}{
		{"Spork is stopped", client.ErrNotRunning, exitNotRunning, "Spork is not running"},
		{"Spork gives no answer", client.ErrNoAnswer, exitNoAnswer, "[no_answer]"},
		{"the run had ended", &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBenchNotRunning}, exitInterrupted, "had ended before the cancel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeBench(benchReadyFleet(), benchReadyFleet())
			held := heldRunOf(benchIDA, apitypes.BenchRunning, 2, 1, "conversation")
			f.looks = []apitypes.BenchListResponse{{}, {Running: &held}}
			f.cancelErr = tt.err
			deps := benchDepsFor(f)
			deps.every = 1 << 62
			interruptsOf(deps, 1)
			got := runCmd(t, newBenchCmd(deps), "demo-mirepoix-9b")
			got.wantCode(t, tt.wantExit)
			if !strings.Contains(got.stderr, tt.wantText) {
				t.Errorf("stderr = %q, want %q", got.stderr, tt.wantText)
			}
		})
	}
}

// TestBenchCtrlCDuringTheLoad: a Ctrl+C during the load ends the command, and no
// benchmark starts and no cancel is sent.
func TestBenchCtrlCDuringTheLoad(t *testing.T) {
	f := newFakeBench(nil, []apitypes.Instance{fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)})
	f.startAnswer = fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting)
	deps := benchDepsFor(f)
	interruptsOf(deps, 1)
	got := runCmd(t, newBenchCmd(deps), "demo-mirepoix-9b")
	got.wantCode(t, exitInterrupted)
	if starts, cancels := f.benchCalls(); starts != 0 || len(cancels) != 0 {
		t.Errorf("starts = %d, cancels = %v, want none", starts, cancels)
	}
}

// TestBenchThatDoesNotFinish: a run that failed, was canceled by another client,
// or stopped prints its code, and no table.
func TestBenchThatDoesNotFinish(t *testing.T) {
	tests := []struct {
		name  string
		state apitypes.BenchState
		code  string
	}{
		{"request failed", apitypes.BenchFailed, apitypes.BenchFailureRequest},
		{"model changed", apitypes.BenchFailed, apitypes.BenchFailureModelChanged},
		{"cancelled by another client", apitypes.BenchCancelled, apitypes.BenchFailureCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeBench(benchReadyFleet(), benchReadyFleet())
			run := savedRunOf(benchIDA, tt.state)
			run.Failure.Code = tt.code
			f.saved = run
			got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
			got.wantCode(t, exitFailed)
			if !strings.Contains(got.stderr, "["+tt.code+"]") {
				t.Errorf("stderr lacks the code %s:\n%s", tt.code, got.stderr)
			}
			if got.stdout != "" {
				t.Errorf("stdout = %q, want none", got.stdout)
			}
		})
	}
}

// TestBenchGoesOnWhenSporkIsBusy: a daemon that does not answer in one look
// does not end the command.
func TestBenchGoesOnWhenSporkIsBusy(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.listErrs = map[int]error{1: client.ErrNoAnswer}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "Mirepoix 9B with Basalt") {
		t.Errorf("stdout = %q, want the result", got.stdout)
	}
}

// TestBenchWhenSporkStops: Spork stopped during the run ends the command with 3.
func TestBenchWhenSporkStops(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.listErrs = map[int]error{1: client.ErrNotRunning}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitNotRunning)
	if !strings.Contains(got.stderr, "Spork stopped during the benchmark") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

// TestBenchWithoutASavedResult: a run that ended with no saved record ends the
// command with 7.
func TestBenchWithoutASavedResult(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.savedErr = &client.Error{Status: http.StatusNotFound, Code: apitypes.CodeBenchNotFound}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitFailed)
	if !strings.Contains(got.stderr, "has no saved result") || !strings.Contains(got.stderr, "["+apitypes.CodeBenchNotFound+"]") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

// TestBenchPrintsNothingPrivate: a launch setting, the message of a failure and
// a log line never hold the value, for each form of the command.
func TestBenchPrintsNothingPrivate(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	secret := func(r apitypes.BenchRun) apitypes.BenchRun {
		r.Target.LaunchSettings = map[string]any{"api-note": sentinelValue}
		r.Target.ServedName = "served-" + sentinelValue
		r.Machine = apitypes.BenchMachine{Maker: sentinelValue, Product: sentinelValue,
			GPU: sentinelValue, DriverVersion: sentinelValue}
		if r.Failure != nil {
			r.Failure.Message = "the engine said " + sentinelValue
		}
		return r
	}
	for _, state := range []apitypes.BenchState{apitypes.BenchDone, apitypes.BenchFailed, apitypes.BenchCancelled} {
		for _, asJSON := range []bool{false, true} {
			f := newFakeBench(benchReadyFleet(), benchReadyFleet())
			f.saved = secret(savedRunOf(benchIDA, state))
			args := []string{"demo-mirepoix-9b"}
			if asJSON {
				args = append(args, "--json")
			}
			got := runCmd(t, newBenchCmd(benchDepsFor(f)), args...)
			if strings.Contains(got.stdout+got.stderr, sentinelValue) {
				t.Errorf("%s json=%v: output holds the value: %q %q", state, asJSON, got.stdout, got.stderr)
			}
		}
	}
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	listed := secret(savedRunOf(benchIDA, apitypes.BenchDone))
	held := secret(heldRunOf(benchIDB, apitypes.BenchRunning, 2, 1, "conversation"))
	f.looks = []apitypes.BenchListResponse{{
		Running: &held,
		Results: []apitypes.BenchSummary{{ID: benchIDA, State: apitypes.BenchDone, Target: listed.Target, Machine: listed.Machine}},
	}}
	for _, args := range [][]string{{"list"}, {"list", "--json"}} {
		got := runCmd(t, newBenchCmd(benchDepsFor(f)), args...)
		if strings.Contains(got.stdout+got.stderr, sentinelValue) {
			t.Errorf("%v: output holds the value", args)
		}
	}
	if strings.Contains(logs.String(), sentinelValue) {
		t.Errorf("a log line holds the value: %q", logs.String())
	}
}

// TestBenchOutputHoldsNoControlCharacter: a control character of a name is
// printed as an escape.
func TestBenchOutputHoldsNoControlCharacter(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.saved.Target.ModelName = "Mirepoix\x1b[31m 9B"
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if strings.Contains(got.stdout, "\x1b") {
		t.Errorf("stdout holds a raw escape character: %q", got.stdout)
	}
	if !strings.Contains(got.stdout, `\u001b`) {
		t.Errorf("stdout = %q, want the escape written as \\u001b", got.stdout)
	}
}

// TestBenchList: the running benchmark is first, the header is exact, and a
// missing speed is a dash.
func TestBenchList(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	held := heldRunOf(benchIDB, apitypes.BenchRunning, 2, 1, "conversation")
	done := savedRunOf(benchIDA, apitypes.BenchDone)
	failed := savedRunOf(benchIDA, apitypes.BenchFailed)
	f.looks = []apitypes.BenchListResponse{{Running: &held, Results: []apitypes.BenchSummary{
		{ID: benchIDA, State: apitypes.BenchDone, StartedAt: testNow, Target: done.Target, DecodeTokensPerSecond: benchNum(41.3)},
		{ID: "b-20261224-080000-aaaaaaaa", State: apitypes.BenchFailed, StartedAt: testNow, Target: failed.Target},
	}}}
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "list")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %d, want a header and three rows:\n%s", len(lines), got.stdout)
	}
	if !strings.HasPrefix(lines[0], "ID") || !strings.HasSuffix(lines[0], "DECODE SPEED") {
		t.Errorf("header = %q", lines[0])
	}
	started := strings.Fields(testNow.Local().Format(time.DateTime))
	wantRow := func(id, state, speed string) []string {
		return append(append([]string{id}, started...), "Mirepoix 9B", "Basalt 0.11.0", state, speed)
	}
	want := [][]string{
		wantRow(benchIDB, "running", "-"),
		wantRow(benchIDA, "done", "41.3 tok/s"),
		wantRow("b-20261224-080000-aaaaaaaa", "failed", "-"),
	}
	for i, w := range want {
		got := strings.Fields(lines[i+1])
		if strings.Join(got, " ") != strings.Join(w, " ") {
			t.Errorf("row %d = %v, want %v", i, got, w)
		}
	}
}

// TestBenchListEmpty: an empty list prints the plain line, and the JSON holds
// an empty array.
func TestBenchListEmpty(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	got := runCmd(t, newBenchCmd(benchDepsFor(f)), "list")
	got.wantCode(t, ExitOK)
	if got.stdout != "No benchmark is saved. Run one with spork bench MODEL.\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
	js := runCmd(t, newBenchCmd(benchDepsFor(f)), "list", "--json")
	js.wantCode(t, ExitOK)
	var doc struct {
		Benchmarks []any `json:"benchmarks"`
	}
	if err := json.Unmarshal([]byte(js.stdout), &doc); err != nil || doc.Benchmarks == nil || len(doc.Benchmarks) != 0 {
		t.Errorf("JSON = %q, want an empty benchmarks array", js.stdout)
	}
}

// TestBenchUsage: a wrong number of arguments, an empty recipe, and a pinned
// flag alone are wrong uses. They make no call.
func TestBenchUsage(t *testing.T) {
	tests := [][]string{
		{},
		{"demo-mirepoix-9b", "demo-brioche-27b"},
		{"demo-mirepoix-9b", "--recipe", ""},
		{"demo-mirepoix-9b", "--replace-pinned"},
		{"list", "extra"},
	}
	for _, args := range tests {
		f := newFakeBench(benchReadyFleet(), benchReadyFleet())
		got := runCmd(t, newBenchCmd(benchDepsFor(f)), args...)
		got.wantCode(t, ExitUsage)
		if f.modelsCalls != 0 {
			t.Errorf("%v: the command asked the daemon", args)
		}
	}
}

// TestBenchNotRunning: both commands end with 3 when Spork is stopped.
func TestBenchNotRunning(t *testing.T) {
	for _, args := range [][]string{{"demo-mirepoix-9b"}, {"list"}} {
		f := newFakeBench(benchReadyFleet(), benchReadyFleet())
		f.modelsErr = client.ErrNotRunning
		f.listErrs = map[int]error{0: client.ErrNotRunning}
		got := runCmd(t, newBenchCmd(benchDepsFor(f)), args...)
		got.wantCode(t, exitNotRunning)
		if !strings.Contains(got.stderr, "["+codeNotRunning+"]") {
			t.Errorf("%v: stderr lacks [not_running]:\n%s", args, got.stderr)
		}
	}
}

// TestBenchCompletion: the command offers the subcommand and the models, the
// recipes after --recipe, and nothing after list.
func TestBenchCompletion(t *testing.T) {
	f := newFakeBench(benchReadyFleet(), benchReadyFleet())
	f.settings = apitypes.ModelSettingsResponse{Recipes: []apitypes.LaunchRecipe{{Name: "long"}}}
	deps := benchDepsFor(f)

	first := completedLines(completeCmd(t, newBenchCmd(deps), "bench", ""))
	if !containsLine(first, "list") || !containsLine(first, "demo-mirepoix-9b") {
		t.Errorf("bench completions = %v, want list and the models", first)
	}
	recipes := completedLines(completeCmd(t, newBenchCmd(deps), "bench", "demo-mirepoix-9b", "--recipe", ""))
	if !containsLine(recipes, "long") {
		t.Errorf("recipe completions = %v, want long", recipes)
	}
	after := completedLines(completeCmd(t, newBenchCmd(deps), "bench", "list", ""))
	if len(after) != 0 {
		t.Errorf("list completions = %v, want none", after)
	}
}

// containsLine reports whether one of the lines starts with the word.
func containsLine(lines []string, word string) bool {
	for _, line := range lines {
		if strings.Split(line, "\t")[0] == word {
			return true
		}
	}
	return false
}

// TestHelpListsTheBenchCommands: the root help lists bench, and bench help lists list.
func TestHelpListsTheBenchCommands(t *testing.T) {
	root := runCmd(t, NewRoot(io.Discard, io.Discard), "--help")
	if !strings.Contains(root.stdout, "\n  bench ") {
		t.Errorf("root help lacks bench:\n%s", root.stdout)
	}
	sub := runCmd(t, NewRoot(io.Discard, io.Discard), "bench", "--help")
	if !strings.Contains(sub.stdout, "\n  list ") {
		t.Errorf("bench help lacks list:\n%s", sub.stdout)
	}
}

// TestBenchAgainstDemoDaemon runs the command against a demo daemon of this
// process, with the fake engine. The numbers that the command prints are those
// of the saved record. A Ctrl+C cancels the second run.
func TestBenchAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2, "speed": 10000.0})
	realDeps := func() *benchDeps {
		deps := defaultBenchDeps()
		deps.serveDeps = fastDeps()
		deps.layout = func() (config.Layout, error) { return d.layout, nil }
		deps.every = 10 * time.Millisecond
		return deps
	}

	got := runCmd(t, newBenchCmd(realDeps()), "demo-mirepoix-9b", "--json")
	got.wantCode(t, ExitOK)
	for _, word := range []string{"lighthouse keeper", "The bakery opens"} {
		if strings.Contains(got.stdout+got.stderr, word) {
			t.Errorf("output holds a word of a prompt: %q", word)
		}
	}
	var printed benchDoc
	if err := json.Unmarshal([]byte(got.stdout), &printed); err != nil {
		t.Fatalf("stdout is not the document: %v\n%s", err, got.stdout)
	}
	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	saved, err := c.BenchByID(context.Background(), printed.ID)
	if err != nil {
		t.Fatalf("read the saved run: %v", err)
	}
	wantDoc, _ := json.Marshal(benchDocOf(saved))
	gotDoc, _ := json.Marshal(printed)
	if string(wantDoc) != string(gotDoc) {
		t.Errorf("printed document = %s, want the saved record %s", gotDoc, wantDoc)
	}

	list := runCmd(t, newBenchCmd(realDeps()), "list")
	list.wantCode(t, ExitOK)
	if !strings.Contains(list.stdout, printed.ID) || !strings.Contains(list.stdout, "done") {
		t.Errorf("list lacks the run %s as done:\n%s", printed.ID, list.stdout)
	}

	// The second run is canceled by one Ctrl+C, once the first step has begun.
	unloadDeps := fastDeps()
	unloadDeps.layout = func() (config.Layout, error) { return d.layout, nil }
	unload := runCmd(t, newUnloadCmd(unloadDeps), "demo-mirepoix-9b")
	unload.wantCode(t, ExitOK)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2, "speed": 1.0})
	deps := realDeps()
	ch := make(chan struct{}, 1)
	deps.interrupts = func() (<-chan struct{}, func()) { return ch, func() {} }
	var out, errOut syncBuffer
	go func() {
		deadline := time.Now().Add(time.Minute)
		for !strings.Contains(errOut.String(), "Step 1 of") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		ch <- struct{}{}
	}()
	cmd := newBenchCmd(deps)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"demo-mirepoix-9b"})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err = cmd.ExecuteContext(context.Background())
	if code := exitCodeOf(err, &errOut); code != exitInterrupted {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, exitInterrupted, errOut.String())
	}
	list = runCmd(t, newBenchCmd(realDeps()), "list")
	if !strings.Contains(list.stdout, "cancelled") {
		t.Errorf("list does not show the cancelled run:\n%s", list.stdout)
	}
}
