package prep

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
)

// stateOf reads the state file of the harness.
func stateOf(t *testing.T, h *harness) stateFile {
	t.Helper()
	st, err := loadState(filepath.Join(h.home, "state", "prep.json"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// packFiles returns the names of the .basalt files in the models folder.
func packFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".basalt") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestPlanListsEveryBlocker(t *testing.T) {
	tests := []struct {
		name string
		edit func(h *harness)
		code string
	}{
		{"no engine", func(h *harness) { h.engines.eng = Engine{} }, apitypes.CodePrepNoEngine},
		{"recipe not for source", func(h *harness) { h.sources.list[0].Architecture = "llama" }, apitypes.CodePrepRecipeNotForSource},
		{"converter missing", func(h *harness) { h.convs.state = apitypes.PrepConverterNotSupported }, apitypes.CodePrepConverterMissing},
		{"job running", func(h *harness) { h.svc.cur = &job{view: apitypes.PrepJob{ID: "p-running"}} }, apitypes.CodePrepJobRunning},
		{"no models folder", func(h *harness) { h.models = "" }, apitypes.CodePrepNoModelsFolder},
		{"output exists", func(h *harness) {
			writeFile(t, filepath.Join(h.models, "Example-7B-Q4_K_M.basalt"), "pack")
		}, apitypes.CodePrepOutputExists},
		{"model loaded", func(h *harness) { h.fleet.busy.Store(1) }, apitypes.CodePrepModelLoaded},
		{"ram low", func(h *harness) { h.mem.avail = 1 << 30 }, apitypes.CodePrepRAMLow},
		{"no space", func(h *harness) { h.space.free = 1 << 20 }, apitypes.CodePrepNoSpace},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			settleMissingState(t, h)
			tt.edit(h)
			plan, err := h.svc.Plan(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Blockers) != 1 || plan.Blockers[0].Code != tt.code {
				t.Fatalf("blockers = %+v, want exactly %s", plan.Blockers, tt.code)
			}
			if plan.Blockers[0].Detail == nil {
				t.Errorf("the blocker has no detail object")
			}
		})
	}
}

func TestPlanCleanHasNoBlockers(t *testing.T) {
	h := newHarness(t, nil, nil)
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("blockers = %+v, want none", plan.Blockers)
	}
	for _, want := range []string{apitypes.PrepNoticeNoDrafter, apitypes.PrepNoticeUnmeasuredRecipe} {
		if !slices.Contains(plan.Notices, want) {
			t.Errorf("notices %v do not hold %s", plan.Notices, want)
		}
	}
	if len(plan.Command) == 0 {
		t.Errorf("the plan has no command")
	}
	if plan.EstimateSeconds != nil {
		t.Errorf("EstimateSeconds = %d, want null without history", *plan.EstimateSeconds)
	}
}

func TestStartRefusesWithTheBlockerCode(t *testing.T) {
	tests := []struct {
		name string
		edit func(h *harness)
		code string
	}{
		{"no engine", func(h *harness) { h.engines.eng = Engine{} }, apitypes.CodePrepNoEngine},
		{"recipe not for source", func(h *harness) { h.sources.list[0].Architecture = "llama" }, apitypes.CodePrepRecipeNotForSource},
		{"converter missing", func(h *harness) { h.convs.state = apitypes.PrepConverterNotSupported }, apitypes.CodePrepConverterMissing},
		{"no models folder", func(h *harness) { h.models = "" }, apitypes.CodePrepNoModelsFolder},
		{"model loaded", func(h *harness) { h.fleet.busy.Store(2) }, apitypes.CodePrepModelLoaded},
		{"ram low", func(h *harness) { h.mem.avail = 1 << 30 }, apitypes.CodePrepRAMLow},
		{"no space", func(h *harness) { h.space.free = 1 << 20 }, apitypes.CodePrepNoSpace},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			tt.edit(h)
			_, err := h.svc.Start(context.Background(), h.request())
			if got := errorCode(err); got != tt.code {
				t.Fatalf("Start error code = %q (%v), want %q", got, err, tt.code)
			}
			if h.procs.startedSpecs() != nil {
				t.Errorf("a refused start ran a process")
			}
		})
	}
}

func TestStartRefusesUnknownRecipeAndModel(t *testing.T) {
	h := newHarness(t, nil, nil)
	ctx := context.Background()
	_, err := h.svc.Start(ctx, apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "no-such-recipe"})
	if got := errorCode(err); got != apitypes.CodePrepRecipeNotFound {
		t.Errorf("unknown recipe: code = %q, want %q", got, apitypes.CodePrepRecipeNotFound)
	}
	_, err = h.svc.Start(ctx, apitypes.PrepRequest{ModelID: "no-such-model", RecipeID: "gguf-deepseek41"})
	if got := errorCode(err); got != apitypes.CodePrepSourceNotFound {
		t.Errorf("unknown model: code = %q, want %q", got, apitypes.CodePrepSourceNotFound)
	}
}

func TestStartRefusesASecondJob(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	ctx := context.Background()
	first, err := h.svc.Start(ctx, h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	_, err = h.svc.Start(ctx, h.request())
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != apitypes.CodePrepJobRunning {
		t.Fatalf("second start error = %v, want %s", err, apitypes.CodePrepJobRunning)
	}
	if pe.Detail["job"] != first.ID {
		t.Errorf("detail job = %v, want %s", pe.Detail["job"], first.ID)
	}
	if _, err := h.svc.Cancel(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
}

func TestJobSucceeds(t *testing.T) {
	h := newHarness(t, nil, nil)
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if started.State != apitypes.PrepJobRunning || started.Phase != apitypes.PrepPhasePreflight {
		t.Errorf("start returned state %q phase %q", started.State, started.Phase)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobDone || end.Code != "" {
		t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
	}
	want := filepath.Join(h.models, "Example-7B-Q4_K_M.basalt")
	if end.OutputPath != want {
		t.Errorf("OutputPath = %q, want %q", end.OutputPath, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("the pack is not published: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the work folder is still there: %v", err)
	}
	st := stateOf(t, h)
	if st.Running != nil || len(st.History) != 1 {
		t.Fatalf("state = running %v, history %d; want none running and one record", st.Running, len(st.History))
	}
	rec := st.History[0]
	if rec.RecipeID != "gguf-deepseek41" || rec.EngineVersion != "0.10.0" || len(rec.SourceFiles) != 1 || rec.PackBytes == 0 || rec.State != apitypes.PrepJobDone {
		t.Errorf("record = %+v", rec)
	}
	if n := h.events.count(apitypes.TopicPrepJob); n < 1 {
		t.Errorf("prep.job events = %d, want at least one", n)
	}
	if n := h.events.count(apitypes.TopicPrepJobFinished); n != 1 {
		t.Errorf("prep.job.finished events = %d, want one", n)
	}
	if holds, releases := h.guard.counts(); holds != 1 || releases != 1 {
		t.Errorf("guard held %d and released %d times, want once each", holds, releases)
	}
	if len(h.ended) != 0 {
		t.Errorf("OnEnd was called more than once")
	}
}

func TestJobPublishesEveryPart(t *testing.T) {
	run := func(_ context.Context, spec proc.Spec) int {
		base := strings.TrimSuffix(argValue(spec.Args, "--out"), ".basalt")
		_ = os.WriteFile(base+"-01.basalt", []byte("a"), 0o600)
		_ = os.WriteFile(base+"-02.basalt", []byte("b"), 0o600)
		appendLine(spec.LogFile, "done: 2 sections, 0.001 GiB, 1.0 s -> "+base+"-01.basalt")
		return 0
	}
	verify := func(_ context.Context, path string, _ func(done, total int64)) (*basaltpack.Info, error) {
		second := filepath.Join(filepath.Dir(path), strings.Replace(filepath.Base(path), "-01", "-02", 1))
		return &basaltpack.Info{
			Parts: []basaltpack.Part{
				{Index: 0, Path: path, StatedBytes: 1, Present: true},
				{Index: 1, Path: second, StatedBytes: 1, Present: true},
			},
			StatedBytes: 2,
		}, nil
	}
	h := newHarness(t, run, func(o *Options, _ *harness) { o.Verify = verify })
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	if end := h.waitEnd(); end.State != apitypes.PrepJobDone {
		t.Fatalf("job ended with state %q code %q", end.State, end.Code)
	}
	for _, name := range []string{"Example-7B-Q4_K_M-01.basalt", "Example-7B-Q4_K_M-02.basalt"} {
		if _, err := os.Stat(filepath.Join(h.models, name)); err != nil {
			t.Errorf("part %s is not published: %v", name, err)
		}
	}
}

func TestJobFailsWhenTheConverterFails(t *testing.T) {
	h := newHarness(t, failConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobFailed || end.Code != apitypes.PrepFailureConverter {
		t.Fatalf("job ended with state %q code %q", end.State, end.Code)
	}
	if !strings.Contains(end.Message, "bad input") {
		t.Errorf("message %q does not hold the converter error", end.Message)
	}
	if !strings.Contains(end.Detail, "bad input") {
		t.Errorf("detail %q does not hold the converter tail", end.Detail)
	}
	if got := packFiles(t, h.models); len(got) != 0 {
		t.Errorf("a failed job left packs %v", got)
	}
}

func TestJobFailsVerification(t *testing.T) {
	verify := func(context.Context, string, func(done, total int64)) (*basaltpack.Info, error) {
		return nil, fmt.Errorf("%w: section %q", ErrHashMismatch, "layers/0")
	}
	h := newHarness(t, nil, func(o *Options, _ *harness) { o.Verify = verify })
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobFailed || end.Code != apitypes.PrepFailureVerify {
		t.Fatalf("job ended with state %q code %q", end.State, end.Code)
	}
	if !strings.Contains(end.Message, "layers/0") {
		t.Errorf("message %q does not name the section", end.Message)
	}
	if got := packFiles(t, h.models); len(got) != 0 {
		t.Errorf("a pack that failed verification was published: %v", got)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the work folder is still there: %v", err)
	}
}

func TestCancelEndsTheTreeAndRemovesThePartialPack(t *testing.T) {
	h := newHarness(t, hangConverter, nil)
	ctx := context.Background()
	started, err := h.svc.Start(ctx, h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	work := filepath.Join(h.models, workFolder, started.ID)
	if _, err := os.Stat(filepath.Join(work, "out")); err != nil {
		t.Fatalf("the converter did not reach its work folder: %v", err)
	}
	end, err := h.svc.Cancel(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if end.State != apitypes.PrepJobCancelled || end.Code != apitypes.PrepFailureCancelled {
		t.Errorf("cancelled job has state %q code %q", end.State, end.Code)
	}
	stops := h.procs.stopCalls()
	if len(stops) != 1 {
		t.Fatalf("Stop was called %d times, want once", len(stops))
	}
	if o := stops[0].opts; o.Grace != 0 || len(o.Helper) != 0 || o.FromStart {
		t.Errorf("Stop options = %+v, want no grace and no helper", o)
	}
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the work folder with the partial pack is still there: %v", err)
	}
}

func TestCancelRefusesAnEndedJob(t *testing.T) {
	h := newHarness(t, nil, nil)
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.waitEnd()
	if _, err := h.svc.Cancel(context.Background(), started.ID); errorCode(err) != apitypes.CodePrepJobEnded {
		t.Errorf("cancel of an ended job: code = %q, want %q", errorCode(err), apitypes.CodePrepJobEnded)
	}
}

func TestCancelRefusesAnUnknownJob(t *testing.T) {
	h := newHarness(t, nil, nil)
	if _, err := h.svc.Cancel(context.Background(), "p-000000000999"); errorCode(err) != apitypes.CodePrepJobNotFound {
		t.Errorf("cancel of an unknown job: code = %q, want %q", errorCode(err), apitypes.CodePrepJobNotFound)
	}
}

func TestPublishNeverReplacesAPack(t *testing.T) {
	var h *harness
	h = newHarness(t, func(ctx context.Context, spec proc.Spec) int {
		_ = os.WriteFile(filepath.Join(h.models, "Example-7B-Q4_K_M.basalt"), []byte("mine"), 0o600)
		return okConverter(ctx, spec)
	}, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.Code != apitypes.PrepFailureOutputExists {
		t.Fatalf("job code = %q, want %q", end.Code, apitypes.PrepFailureOutputExists)
	}
	data, err := os.ReadFile(filepath.Join(h.models, "Example-7B-Q4_K_M.basalt"))
	if err != nil || string(data) != "mine" {
		t.Errorf("the existing pack changed: %q, %v", data, err)
	}
}

func TestEstimateSecondsComesFromHistory(t *testing.T) {
	h := newHarness(t, nil, nil)
	settleMissingState(t, h)
	h.svc.st.History = []Record{
		{RecipeID: "gguf-deepseek41", State: apitypes.PrepJobDone, SourceBytes: 1000, Seconds: 10},
		{RecipeID: "gguf-deepseek41", State: apitypes.PrepJobDone, SourceBytes: 3000, Seconds: 30},
		{RecipeID: "gguf-deepseek41", State: apitypes.PrepJobFailed, SourceBytes: 9000, Seconds: 1},
	}
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	// 4096 bytes at 4000 bytes in 40 seconds is 40.96 seconds, rounded to 41.
	if plan.EstimateSeconds == nil || *plan.EstimateSeconds != 41 {
		t.Errorf("EstimateSeconds = %v, want 41", plan.EstimateSeconds)
	}
}

func TestOverviewListsRecipesAndSources(t *testing.T) {
	h := newHarness(t, nil, nil)
	ov, err := h.svc.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ov.Engine.Version != "0.10.0" || ov.Engine.Converter != apitypes.PrepConverterReady {
		t.Errorf("engine = %+v", ov.Engine)
	}
	if len(ov.Recipes) != len(Recipes()) {
		t.Errorf("recipes = %d, want %d", len(ov.Recipes), len(Recipes()))
	}
	if len(ov.Sources) != 1 || !slices.Equal(ov.Sources[0].Recipes, []string{"gguf-deepseek41"}) {
		t.Errorf("sources = %+v", ov.Sources)
	}
}

func TestCloseCancelsTheRunningJob(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if err := h.svc.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	list, err := h.svc.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].State != apitypes.PrepJobCancelled {
		t.Errorf("jobs after Close = %+v", list.Jobs)
	}
}

// TestACloseThenAStartSendsNoEndEvent: an orderly stop records the running job as
// cancelled, and a start after it settles nothing that sends an end event. The
// first service sends the event of the cancel itself, as it does for any job.
func TestACloseThenAStartSendsNoEndEvent(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if err := h.svc.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	o := h.opts
	o.Events = &fakeEvents{}
	again, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := o.Events.(*fakeEvents).count(apitypes.TopicPrepJobFinished); n != 0 {
		t.Errorf("a start after a stop sent %d finished events, want none", n)
	}
	list, err := again.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].State != apitypes.PrepJobCancelled {
		t.Errorf("jobs after the stop and a start = %+v, want one cancelled job", list.Jobs)
	}
}

// writeFile writes a small file, and makes its folder first. It fails the test when it
// cannot write.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestStartRefusesWhilePendingProcessRuns: an entry that waits for Recover blocks a
// start while its converter may still run. Plan says so too.
func TestStartRefusesWhilePendingProcessRuns(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	settleMissingState(t, h)
	id := unfinished(t, h)
	h.svc.st.Pending = []*running{{JobID: "p-0123456789ab", WorkDir: filepath.Join(h.models, workFolder, "p-0123456789ab"), Process: id}}
	_, err := h.svc.Start(context.Background(), h.request())
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != apitypes.CodePrepJobRunning || pe.Detail["job"] != "p-0123456789ab" {
		t.Fatalf("Start error = %v, want %s for the pending job", err, apitypes.CodePrepJobRunning)
	}
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != apitypes.CodePrepJobRunning {
		t.Errorf("plan blockers = %+v, want job_running", plan.Blockers)
	}
}

// TestStartIgnoresAPendingEntryThatIsGone: an entry whose process is gone, or that
// never had one, does not block a start.
func TestStartIgnoresAPendingEntryThatIsGone(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.svc.st.Pending = []*running{
		{JobID: "p-0123456789ab", WorkDir: filepath.Join(h.models, workFolder, "p-0123456789ab"), Process: proc.Identity{PID: 9, Created: 9}},
		{JobID: "p-0123456789ac", WorkDir: filepath.Join(h.models, workFolder, "p-0123456789ac")},
	}
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatalf("Start refused for a gone pending entry: %v", err)
	}
	if end := h.waitEnd(); end.State != apitypes.PrepJobDone {
		t.Errorf("job ended with state %q", end.State)
	}
}

// TestStartRefusesALinkedWorkArea: a .spork-prep folder that is a link refuses the start
// before any folder is made under it. The system may refuse to make the link.
func TestStartRefusesALinkedWorkArea(t *testing.T) {
	h := newHarness(t, nil, nil)
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(h.models, workFolder)); err != nil {
		t.Skipf("the system refuses to make a link, so the case is not run: %v", err)
	}
	_, err := h.svc.Start(context.Background(), h.request())
	if got := errorCode(err); got != apitypes.CodePrepNoHardLink {
		t.Fatalf("Start error code = %q (%v), want %s", got, err, apitypes.CodePrepNoHardLink)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("a refused start ran %d processes", n)
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Errorf("the folder the link points at got %d entries", len(entries))
	}
}

// TestEstimateSecondsClamps: a rate so small that the estimate does not fit an
// integer stops at half the largest int64.
func TestEstimateSecondsClamps(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.svc.st.History = []Record{{RecipeID: "gguf-deepseek41", State: apitypes.PrepJobDone, SourceBytes: 1, Seconds: 1e18}}
	got := estimateSeconds(h.svc.st.History, "gguf-deepseek41", math.MaxInt64)
	if got == nil || *got != math.MaxInt64/2 {
		t.Errorf("estimateSeconds = %v, want the clamp", got)
	}
}

// TestPlanCommandUsesTheInterpreterFlags: the command that a plan shows starts with
// the same flags that a run gets.
func TestPlanCommandUsesTheInterpreterFlags(t *testing.T) {
	h := newHarness(t, nil, nil)
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{h.engines.eng.Python}, interpreterFlags()...)
	if len(plan.Command) < len(want) || !slices.Equal(plan.Command[:len(want)], want) {
		t.Errorf("plan command = %q, want to start with %q", plan.Command, want)
	}
}

// familyHarness makes the model of the harness a checkpoint folder of the architecture. Its config.json
// holds the given text, and it has one invented shard and the two tokenizer files. It returns the request for the
// recipe.
func familyHarness(t *testing.T, h *harness, architecture, recipeID, config string) apitypes.PrepRequest {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "checkpoint")
	cfg := filepath.Join(dir, "config.json")
	shard := filepath.Join(dir, "model-00001-of-00001.safetensors")
	writeFile(t, cfg, config)
	writeFile(t, shard, "invented")
	writeFile(t, filepath.Join(dir, "tokenizer.json"), "invented")
	writeFile(t, filepath.Join(dir, "tokenizer_config.json"), "invented")
	src := Source{
		ModelID:      "invented-" + architecture,
		Title:        "Invented Qwen3.5",
		Kind:         SourceCheckpoint,
		Path:         dir,
		Files:        []string{cfg, shard},
		Bytes:        int64(len(config) + len("invented")),
		Architecture: architecture,
	}
	h.src = src
	h.sources.list = []Source{src}
	return apitypes.PrepRequest{ModelID: src.ModelID, RecipeID: recipeID}
}

// checkpointHarness makes the model of the harness a Qwen3.5 checkpoint folder, and
// returns the request for the Qwen3.5 recipe.
func checkpointHarness(t *testing.T, h *harness, config string) apitypes.PrepRequest {
	t.Helper()
	req := familyHarness(t, h, "qwen3_5", "checkpoint-qwen35", config)
	writeFile(t, filepath.Join(h.src.Path, "preprocessor_config.json"), goodPreprocessor)
	return req
}

// onlyBlocker fails the test unless the plan has exactly one blocker with the code, and
// returns its detail.
func onlyBlocker(t *testing.T, plan apitypes.PrepPlan, code string) map[string]any {
	t.Helper()
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != code {
		t.Fatalf("blockers = %+v, want exactly %s", plan.Blockers, code)
	}
	return plan.Blockers[0].Detail
}

func TestPlanRefusesABF16MuseGlimmerCheckpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := familyHarness(t, h, "muse_glimmer", "checkpoint-museglimmer", museConfig("muse_glimmer_text", "", ""))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceNotNVFP4)
	want := map[string]any{"need": apitypes.PrepNeedNVFP4ModelOptMixed, "found": apitypes.PrepFoundNone}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

func TestPlanAcceptsAnNVFP4MuseGlimmerCheckpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := familyHarness(t, h, "muse_glimmer", "checkpoint-museglimmer", museConfig("muse_glimmer_text", quantModelOptMixed, ""))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("blockers = %+v, want none", plan.Blockers)
	}
	for _, flag := range []string{"--workers", "--drafter", "--head", "--force", "--stream-shards"} {
		if slices.Contains(plan.Command, flag) {
			t.Errorf("command %q passes %s", plan.Command, flag)
		}
	}
}

func TestStartRefusesAGGUFOfACheckpointFamily(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.sources.list[0].Architecture = "qwen35"
	_, err := h.svc.Start(context.Background(), apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "checkpoint-qwen35"})
	if got := errorCode(err); got != apitypes.CodePrepSourceNotNVFP4 {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceNotNVFP4, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the refusal")
	}
}

func TestOverviewOffersTheQwen35RecipeForTheFamily(t *testing.T) {
	ctx := context.Background()
	t.Run("a GGUF file of qwen35", func(t *testing.T) {
		h := newHarness(t, nil, nil)
		h.sources.list[0].Architecture = "qwen35"
		ov, err := h.svc.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ov.Sources) != 1 || !slices.Equal(ov.Sources[0].Recipes, []string{"checkpoint-qwen35"}) {
			t.Errorf("sources = %+v, want the Qwen3.5 recipe", ov.Sources)
		}
	})
	t.Run("a qwen3_5 checkpoint", func(t *testing.T) {
		h := newHarness(t, nil, nil)
		checkpointHarness(t, h, qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed))
		ov, err := h.svc.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ov.Sources) != 1 || !slices.Equal(ov.Sources[0].Recipes, []string{"checkpoint-qwen35"}) {
			t.Errorf("sources = %+v, want the Qwen3.5 recipe", ov.Sources)
		}
	})
}

// TestPlanLogsTheStepOfAnUnreadableConfig checks that the log names the failed step
// and the model ID, and never the folder. The answer keeps its file name only.
func TestPlanLogsTheStepOfAnUnreadableConfig(t *testing.T) {
	var logs bytes.Buffer
	h := newHarness(t, nil, func(o *Options, _ *harness) {
		o.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	dir := t.TempDir()
	shard := filepath.Join(dir, "model-00001-of-00001.safetensors")
	writeFile(t, shard, "invented")
	src := Source{ModelID: "qwen35-invented", Title: "Invented Qwen3.5", Kind: SourceCheckpoint, Path: dir,
		Files: []string{shard}, Bytes: 8, Architecture: "qwen3_5"}
	h.src = src
	h.sources.list = []Source{src}
	plan, err := h.svc.Plan(context.Background(), apitypes.PrepRequest{ModelID: src.ModelID, RecipeID: "checkpoint-qwen35"})
	if err != nil {
		t.Fatal(err)
	}
	onlyBlocker(t, plan, apitypes.CodePrepSourceUnreadable)
	out := logs.String()
	if !strings.Contains(out, "step=missing") || !strings.Contains(out, "model_id=qwen35-invented") {
		t.Errorf("log = %q, want the step and the model ID", out)
	}
	if strings.Contains(out, dir) {
		t.Errorf("log = %q holds the folder", out)
	}
}

func TestPlanRefusesABF16Checkpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, qwen35Config(48, "qwen3_5_text", "", ""))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceNotNVFP4)
	want := map[string]any{"need": apitypes.PrepNeedNVFP4, "found": apitypes.PrepFoundNone}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

func TestStartRefusesABF16Checkpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, qwen35Config(48, "qwen3_5_text", "", ""))
	_, err := h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourceNotNVFP4 {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceNotNVFP4, err)
	}
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "NVFP4 checkpoint") {
		t.Errorf("the message = %q, want it to name an NVFP4 checkpoint", e.Message)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the refusal")
	}
}

func TestPlanRefusesAGGUFOfACheckpointFamily(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.sources.list[0].Architecture = "qwen35"
	plan, err := h.svc.Plan(context.Background(), apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "checkpoint-qwen35"})
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceNotNVFP4)
	if detail["found"] != apitypes.PrepFoundGGUF {
		t.Errorf("found = %v, want %s", detail["found"], apitypes.PrepFoundGGUF)
	}
	if len(plan.Command) != 0 {
		t.Errorf("command = %q, want none for a GGUF file", plan.Command)
	}
}

func TestPlanRefusesAnUnsupportedSize(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, qwen35Config(32, "qwen3_5_text", "", quantModelOptMixed))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceShapeUnsupported)
	if detail["key"] != "linear_num_value_heads" {
		t.Errorf("key = %v, want linear_num_value_heads", detail["key"])
	}
}

func TestPlanAcceptsAnNVFP4Qwen35Checkpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("blockers = %+v, want none", plan.Blockers)
	}
	if n := len(plan.Command); n < 2 || !slices.Equal(plan.Command[n-2:], []string{"--workers", "4"}) {
		t.Errorf("command = %q, want it to end in --workers 4", plan.Command)
	}
}

func TestPlanReportsAnUnreadableConfig(t *testing.T) {
	h := newHarness(t, nil, nil)
	dir := t.TempDir()
	shard := filepath.Join(dir, "model-00001-of-00001.safetensors")
	writeFile(t, shard, "invented")
	src := Source{ModelID: "qwen35-invented", Title: "Invented Qwen3.5", Kind: SourceCheckpoint, Path: dir,
		Files: []string{shard}, Bytes: 8, Architecture: "qwen3_5"}
	h.src = src
	h.sources.list = []Source{src}
	plan, err := h.svc.Plan(context.Background(), apitypes.PrepRequest{ModelID: src.ModelID, RecipeID: "checkpoint-qwen35"})
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceUnreadable)
	if detail["file"] != "config.json" {
		t.Errorf("file = %v, want config.json", detail["file"])
	}
}

// TestPlanOnLinuxWarnsAboutLowRAM checks that the RAM floor is a notice on Linux and
// a blocker on Windows, and that the need of a conversion is not known on Linux.
func TestPlanOnLinuxWarnsAboutLowRAM(t *testing.T) {
	tests := []struct {
		name   string
		system apitypes.MemorySystem
		avail  int64
		code   string
		notice bool
		need   int64
	}{
		{"linux, low RAM", apitypes.MemorySystemLinux, 1 << 30, "", true, 0},
		{"linux, enough RAM", apitypes.MemorySystemLinux, 64 << 30, "", false, 0},
		{"windows, low RAM", "", 1 << 30, apitypes.CodePrepRAMLow, false, 8 << 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, func(_ *Options, h *harness) { h.system = tt.system })
			h.mem.avail = tt.avail
			plan, err := h.svc.Plan(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.code == "" && len(plan.Blockers) != 0:
				t.Fatalf("blockers = %+v, want none", plan.Blockers)
			case tt.code != "" && (len(plan.Blockers) != 1 || plan.Blockers[0].Code != tt.code):
				t.Fatalf("blockers = %+v, want exactly %s", plan.Blockers, tt.code)
			}
			if got := slices.Contains(plan.Notices, apitypes.PrepNoticeRAMFloorUnmeasured); got != tt.notice {
				t.Errorf("notices %v: the RAM floor notice = %v, want %v", plan.Notices, got, tt.notice)
			}
			if plan.NeedRAMBytes != tt.need {
				t.Errorf("NeedRAMBytes = %d, want %d", plan.NeedRAMBytes, tt.need)
			}
		})
	}
}

// TestStartOnLinuxWithLowRAMIsNotRefused checks that a start on Linux runs with the
// RAM floor below the reading, because the floor only gives a notice there.
func TestStartOnLinuxWithLowRAMIsNotRefused(t *testing.T) {
	release := make(chan struct{})
	h := newHarness(t, releasedConverter(0, release), func(_ *Options, h *harness) {
		h.system = apitypes.MemorySystemLinux
		h.mem.avail = 1 << 30
	})
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatalf("Start on Linux with low RAM: %v", err)
	}
	<-h.procs.started
	close(release)
	<-h.ended
}

func TestAFailedJobKeepsItsReason(t *testing.T) {
	h := newHarness(t, failConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	h.waitEnd()
	list, err := h.svc.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].Message != "bad input" {
		t.Fatalf("the job list holds %+v, want the message %q", list.Jobs, "bad input")
	}
	st := stateOf(t, h)
	if len(st.History) != 1 {
		t.Fatalf("the state holds %d records, want 1", len(st.History))
	}
	if got := jobFromRecord(st.History[0]).Message; got != "bad input" {
		t.Errorf("the saved record gives the message %q, want %q", got, "bad input")
	}
}

func TestAFailureNamesNoFolder(t *testing.T) {
	for _, doubled := range []bool{false, true} {
		name := "native"
		if doubled {
			name = "doubled backslashes"
		}
		t.Run(name, func(t *testing.T) {
			var h *harness
			h = newHarness(t, func(_ context.Context, spec proc.Spec) int {
				path := filepath.Join(filepath.Dir(h.src.Path), "x.safetensors")
				line := "convert: " + path + ": too short"
				if doubled {
					line = "convert: '" + strings.ReplaceAll(path, `\`, `\\`) + "': too short"
				}
				appendLine(spec.LogFile, line)
				return 1
			}, nil)
			root := filepath.Dir(filepath.Dir(h.src.Path))
			if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if !strings.Contains(end.Message, "x.safetensors") {
				t.Errorf("message %q does not name the file", end.Message)
			}
			doubledRoot := strings.ReplaceAll(root, `\`, `\\`)
			for field, text := range map[string]string{
				"message":  end.Message,
				"detail":   end.Detail,
				"log_tail": strings.Join(end.LogTail, "\n"),
			} {
				if strings.Contains(text, root) || strings.Contains(text, doubledRoot) {
					t.Errorf("%s %q holds a folder of the harness", field, text)
				}
			}
			entries, err := os.ReadDir(h.svc.logsDir)
			if err != nil || len(entries) == 0 {
				t.Fatalf("the log folder has no log: %v", err)
			}
			logged, err := os.ReadFile(filepath.Join(h.svc.logsDir, entries[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(logged), root) && !strings.Contains(string(logged), doubledRoot) {
				t.Errorf("the log %q does not keep the line as it is", logged)
			}
		})
	}
}

func TestAnUnsafeReasonIsDropped(t *testing.T) {
	h := newHarness(t, func(_ context.Context, spec proc.Spec) int {
		appendLine(spec.LogFile, "convert: /invented/other/file is bad")
		return 1
	}, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	want := "The converter stopped with exit code 1. The newest log in the folder logs/prep of Spork has its output."
	if end.Message != want {
		t.Errorf("message = %q, want %q", end.Message, want)
	}
	if strings.Contains(end.Detail, "/invented/") || strings.Contains(strings.Join(end.LogTail, "\n"), "/invented/") {
		t.Errorf("the tail holds the path: detail %q, log tail %q", end.Detail, end.LogTail)
	}
}

func TestAnOldRecordHasNoReason(t *testing.T) {
	var st stateFile
	old := []byte(`{"history":[{"job_id":"p-000000000001","state":"failed","code":"converter_failed"}]}`)
	if err := decodeState(&st)(old); err != nil {
		t.Fatalf("a record of an earlier version does not load: %v", err)
	}
	if len(st.History) != 1 || jobFromRecord(st.History[0]).Message != "" {
		t.Fatalf("the old record gives %+v, want no message", st.History)
	}
	current := []byte(`{"history":[{"job_id":"p-000000000002","state":"failed","code":"converter_failed","message":"bad input"}]}`)
	if err := decodeState(&st)(current); err != nil {
		t.Fatal(err)
	}
	if got := jobFromRecord(st.History[0]).Message; got != "bad input" {
		t.Errorf("the record gives the message %q, want %q", got, "bad input")
	}
}

func TestAJobNamesNoWorkOrConverterFolder(t *testing.T) {
	tests := []struct {
		name   string
		folder func(h *harness, spec proc.Spec) string
	}{
		{"the work folder", func(_ *harness, spec proc.Spec) string { return spec.Dir }},
		{"the converter folder", func(h *harness, _ proc.Spec) string { return filepath.Dir(h.convs.conv.Script) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var h *harness
			h = newHarness(t, func(_ context.Context, spec proc.Spec) int {
				appendLine(spec.LogFile, "convert: "+filepath.Join(tt.folder(h, spec), "x.json")+": bad")
				return 1
			}, nil)
			if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if end.Message != "x.json: bad" {
				t.Errorf("message = %q, want %q", end.Message, "x.json: bad")
			}
		})
	}
}

// withVisionMember returns the config with a vision_config object of visionMembers, and the
// member of the text replaces the member of the same name.
func withVisionMember(cfg, member string) string {
	return strings.TrimSuffix(cfg, "}") + `,"vision_config":{` + visionMembers + `,` + member + `}}`
}

// TestPlanRefusesATextOnlyCheckpoint checks that a checkpoint whose config has no vision part
// has one blocker: the converter always builds the vision part, so a text-only checkpoint
// never converts.
func TestPlanRefusesATextOnlyCheckpoint(t *testing.T) {
	plain := qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)
	tests := []struct {
		name   string
		config string
	}{
		{name: "no vision_config", config: plain},
		{name: "a null vision_config", config: strings.TrimSuffix(plain, "}") + `,"vision_config":null}`},
		{name: "a string vision_config", config: strings.TrimSuffix(plain, "}") + `,"vision_config":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := checkpointHarness(t, h, tt.config)
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			onlyBlocker(t, plan, apitypes.CodePrepSourceVisionMissing)
		})
	}
}

// TestStartRefusesATextOnlyCheckpoint checks that the refusal stops the start before any
// converter process runs.
func TestStartRefusesATextOnlyCheckpoint(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed))
	_, err := h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourceVisionMissing {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceVisionMissing, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the refusal")
	}
}

// TestPlanRefusesAVisionFaultWithItsKey checks that each member of vision_config that the
// converter does not take is refused by Plan with its key, and by Start before a process runs.
func TestPlanRefusesAVisionFaultWithItsKey(t *testing.T) {
	faults := []struct {
		name, member, key string
	}{
		{name: "another model_type", member: `"model_type":"qwen2_vl"`, key: "model_type"},
		{name: "deepstack layers", member: `"deepstack_visual_indexes":[8]`, key: "deepstack_visual_indexes"},
		{name: "a depth of null", member: `"depth":null`, key: "depth"},
		{name: "a gelu activation", member: `"hidden_act":"gelu"`, key: "hidden_act"},
		{name: "a temporal patch of 3", member: `"temporal_patch_size":3`, key: "temporal_patch_size"},
	}
	for _, tt := range faults {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := checkpointHarness(t, h, withVisionMember(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed), tt.member))
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			detail := onlyBlocker(t, plan, apitypes.CodePrepSourceVisionUnsupported)
			if want := map[string]any{"key": tt.key}; !reflect.DeepEqual(detail, want) {
				t.Errorf("detail = %v, want %v", detail, want)
			}
			_, err = h.svc.Start(context.Background(), req)
			if got := errorCode(err); got != apitypes.CodePrepSourceVisionUnsupported {
				t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceVisionUnsupported, err)
			}
			if n := len(h.procs.startedSpecs()); n != 0 {
				t.Errorf("%d converter processes started, want none", n)
			}
		})
	}
}

// TestStartRefusesAPreprocessorWithoutImageMean checks that a preprocessor file without
// image_mean is refused by Plan and by Start, and that Start runs no converter process.
func TestStartRefusesAPreprocessorWithoutImageMean(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := checkpointHarness(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)))
	writeFile(t, filepath.Join(h.src.Path, "preprocessor_config.json"), `{"image_std":[0.5,0.5,0.5]}`)
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourcePreprocessorInvalid)
	if want := map[string]any{"file": "preprocessor_config.json", "key": "image_mean"}; !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
	_, err = h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourcePreprocessorInvalid {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourcePreprocessorInvalid, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the refusal")
	}
}

func TestACheckpointJobNamesNoFolder(t *testing.T) {
	var h *harness
	h = newHarness(t, func(_ context.Context, spec proc.Spec) int {
		line := "convert: " + filepath.Join(h.src.Path, "tensors", "model-1-of-2.safetensors") + ": too short"
		appendLine(spec.LogFile, line)
		return 1
	}, nil)
	req := checkpointHarness(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)))
	if _, err := h.svc.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	want := "tensors/model-1-of-2.safetensors: too short"
	if end.Message != want {
		t.Errorf("message = %q, want %q", end.Message, want)
	}
	for field, text := range map[string]string{
		"message":  end.Message,
		"detail":   end.Detail,
		"log_tail": strings.Join(end.LogTail, "\n"),
	} {
		if strings.Contains(text, h.src.Path) {
			t.Errorf("%s %q holds the checkpoint folder", field, text)
		}
	}
}
