package prep

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
)

func TestSpawnArgsStartsWithTheInterpreterFlags(t *testing.T) {
	dir := t.TempDir()
	python := filepath.Join(dir, "python")
	script := filepath.Join(dir, "convert.py")
	args := []string{"--gguf", filepath.Join(dir, "m.gguf"), "--out", filepath.Join(dir, "o.basalt"), "--name", "m"}
	got, err := spawnArgs(python, script, args)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append(interpreterFlags(), script), args...)
	if !slices.Equal(got, want) {
		t.Errorf("spawnArgs = %q, want %q", got, want)
	}
	if _, err := spawnArgs("python", script, args); err == nil {
		t.Errorf("a relative interpreter path was accepted")
	}
	if _, err := spawnArgs(python, "-c", args); err == nil {
		t.Errorf("a script that starts with a dash was accepted")
	}
	if _, err := spawnArgs(python, "convert.py", args); err == nil {
		t.Errorf("a relative script path was accepted")
	}
	if _, err := spawnArgs(python, script, []string{"--force"}); err == nil {
		t.Errorf("a refused argument was accepted")
	}
}

// TestConverterCommandIsCheckedBeforeStart: a converter that the copy gives with
// a script path that is not a plain absolute path starts nothing.
func TestConverterCommandIsCheckedBeforeStart(t *testing.T) {
	tests := []struct {
		name   string
		script string
	}{
		{"a flag as the script", "-c"},
		{"a relative script", "tools/convert/convert.py"},
		{"an empty script", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, okConverter, nil)
			h.convs.conv.Script = tt.script
			if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if end.State != apitypes.PrepJobFailed || end.Code != apitypes.PrepFailureInternal {
				t.Errorf("job ended with state %q code %q, want failed with internal_error", end.State, end.Code)
			}
			if n := len(h.procs.startedSpecs()); n != 0 {
				t.Errorf("a refused command started %d processes", n)
			}
		})
	}
}

// TestArgumentsReachTheConverter checks the whole argument list and the whole
// environment of the converter. The environment comes from hostileEnv.
func TestArgumentsReachTheConverter(t *testing.T) {
	h := newHarness(t, nil, nil)
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.waitEnd()
	specs := h.procs.startedSpecs()
	if len(specs) != 1 {
		t.Fatalf("started %d processes, want one", len(specs))
	}
	spec := specs[0]
	work := filepath.Join(h.models, workFolder, started.ID)
	out := filepath.Join(work, "out", "Example-7B-Q4_K_M.basalt")
	want := append(interpreterFlags(), h.convs.conv.Script, "--gguf", h.src.Path, "--out", out, "--name", "Example-7B-Q4_K_M")
	if !slices.Equal(spec.Args, want) {
		t.Errorf("Args = %q\nwant %q", spec.Args, want)
	}
	if spec.Program != h.engines.eng.Python {
		t.Errorf("Program = %q, want the Python of the copy", spec.Program)
	}
	if spec.Dir != work {
		t.Errorf("Dir = %q, want %q", spec.Dir, work)
	}
	if !slices.Contains(spec.Env, "TMP="+filepath.Join(work, "tmp")) {
		t.Errorf("the environment has no TMP of the work folder")
	}
	for _, kv := range spec.Env {
		name, _, _ := strings.Cut(kv, "=")
		for _, bad := range hostileNames {
			if strings.EqualFold(name, bad) {
				t.Errorf("the converter environment holds %s", bad)
			}
		}
	}
}

// TestJobFailsWhenTheStopIsNotConfirmed: a cancel whose stop fails, or whose
// process is still alive afterwards, or whose end does not arrive, keeps the folder.
// The job ends as failed with internal_error, and its entry waits for Recover. A
// later Recover, with the process able to stop, removes the folder.
func TestJobFailsWhenTheStopIsNotConfirmed(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *harness)
	}{
		{"stop fails", func(h *harness) { h.procs.stopErr = errors.New("invented stop failure") }},
		{"alive after the stop", func(h *harness) { h.procs.forceAlive = true }},
		{"the end does not arrive", func(h *harness) {
			h.procs.ignoreStop = true
			h.clock.expireWaits = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, hangConverter, func(_ *Options, h *harness) { tt.setup(h) })
			started, err := h.svc.Start(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			<-h.procs.started
			end, err := h.svc.Cancel(context.Background(), started.ID)
			if err != nil {
				t.Fatal(err)
			}
			if end.State != apitypes.PrepJobFailed || end.Code != apitypes.PrepFailureInternal {
				t.Errorf("job ended with state %q code %q, want failed with internal_error", end.State, end.Code)
			}
			if want := "The converter did not stop, and Spork loads no model while it runs. Restart Spork to stop it."; end.Message != want {
				t.Errorf("job message = %q, want %q", end.Message, want)
			}
			work := filepath.Join(h.models, workFolder, started.ID)
			if _, err := os.Stat(work); err != nil {
				t.Errorf("the work folder was removed while the stop was not confirmed: %v", err)
			}
			if st := stateOf(t, h); len(st.Pending) != 1 {
				t.Errorf("pending entries = %d, want the job kept", len(st.Pending))
			}

			h.procs.stopErr, h.procs.forceAlive, h.procs.ignoreStop = nil, false, false
			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(work); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Recover did not remove the folder: %v", err)
			}
		})
	}
}

// TestRemovalFailureIsNotAnError: a job whose pack is published and whose folder
// cannot be removed (the files are in use) still ends as done. The entry waits for
// the next Recover.
func TestRemovalFailureIsNotAnError(t *testing.T) {
	h := newHarness(t, nil, func(o *Options, _ *harness) {
		o.RemoveAll = func(string) error { return errors.New("invented: file in use") }
	})
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobDone || end.Code != "" {
		t.Fatalf("job ended with state %q code %q, want done", end.State, end.Code)
	}
	if st := stateOf(t, h); len(st.Pending) != 1 {
		t.Fatalf("pending = %d, want the entry kept", len(st.Pending))
	}
	h.svc.opts.RemoveAll = os.RemoveAll
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Recover did not remove the folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.models, "Example-7B-Q4_K_M.basalt")); err != nil {
		t.Errorf("the published pack is gone: %v", err)
	}
}

// TestNoHardLinkRefusesStart: a models folder that refuses a hard link starts
// nothing, and leaves no check file behind.
func TestNoHardLinkRefusesStart(t *testing.T) {
	h := newHarness(t, nil, func(o *Options, _ *harness) {
		o.Link = func(string, string) error { return errors.New("invented: no hard links here") }
	})
	_, err := h.svc.Start(context.Background(), h.request())
	if got := errorCode(err); got != apitypes.CodePrepNoHardLink {
		t.Fatalf("Start error code = %q (%v), want %s", got, err, apitypes.CodePrepNoHardLink)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("a refused start ran %d processes", n)
	}
	entries, _ := os.ReadDir(filepath.Join(h.models, workFolder))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".linkcheck-") {
			t.Errorf("the link check left %s", e.Name())
		}
	}
}

// TestPublishNeverReplacesAPackAfterTheCheck: a file with the pack name appears
// after the check before the publish, so the link refuses. The file keeps its bytes.
func TestPublishNeverReplacesAPackAfterTheCheck(t *testing.T) {
	h := newHarness(t, nil, func(o *Options, _ *harness) {
		o.Link = func(oldname, newname string) error {
			if strings.HasSuffix(newname, ".basalt") {
				_ = os.WriteFile(newname, []byte("mine"), 0o600)
			}
			return os.Link(oldname, newname)
		}
	})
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

// TestPublishRollsBackASplitPack: a split pack whose second link fails removes the
// first link that this job made, and publishes nothing.
func TestPublishRollsBackASplitPack(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		code    string
		outcome string
	}{
		{"the link fails", errors.New("invented: disk full"), apitypes.PrepFailurePublish, "publish_failed"},
		{"a target appears", &os.LinkError{Op: "link", Err: fs.ErrExist}, apitypes.PrepFailureOutputExists, "output_exists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := func(_ context.Context, spec proc.Spec) int {
				base := strings.TrimSuffix(argValue(spec.Args, "--out"), ".basalt")
				_ = os.WriteFile(base+"-01.basalt", []byte("a"), 0o600)
				_ = os.WriteFile(base+"-02.basalt", []byte("b"), 0o600)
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
			h := newHarness(t, run, func(o *Options, _ *harness) {
				o.Verify = verify
				packLinks := 0
				o.Link = func(oldname, newname string) error {
					if !strings.HasSuffix(newname, ".basalt") {
						return os.Link(oldname, newname)
					}
					packLinks++
					if packLinks == 1 {
						return os.Link(oldname, newname)
					}
					return tt.err
				}
			})
			if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if end.Code != tt.code {
				t.Fatalf("job code = %q, want %q", end.Code, tt.code)
			}
			for _, name := range []string{"Example-7B-Q4_K_M-01.basalt", "Example-7B-Q4_K_M-02.basalt"} {
				if _, err := os.Stat(filepath.Join(h.models, name)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s was left in the models folder: %v", name, err)
				}
			}
		})
	}
}

// TestSourceFilesAreNeverTouched compares the bytes and the modification time of
// every file of a checkpoint folder, which has a nested folder, after success,
// failure and cancel.
func TestSourceFilesAreNeverTouched(t *testing.T) {
	tests := []struct {
		name   string
		run    func(context.Context, proc.Spec) int
		cancel bool
	}{
		{"success", okConverter, false},
		{"failure", failConverter, false},
		{"cancel", hangConverter, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.run, nil)
			folder := checkpointFolder(t, h)
			before := walkSnapshot(t, folder)
			req := apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "checkpoint-deepseek41"}
			started, err := h.svc.Start(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if tt.cancel {
				<-h.procs.started
				if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
					t.Fatal(err)
				}
			}
			h.waitEnd()
			after := walkSnapshot(t, folder)
			if len(before) != len(after) {
				t.Fatalf("the source folder has %d entries, had %d", len(after), len(before))
			}
			for name, b := range before {
				a, ok := after[name]
				if !ok || !slices.Equal(a.data, b.data) || !a.mod.Equal(b.mod) {
					t.Errorf("the source entry %s changed", name)
				}
			}
		})
	}
}

// checkpointFolder makes a checkpoint folder with the files that the DeepSeek recipe
// needs at its root, and one more file in a nested folder. It puts the folder in the
// library of the harness as the source.
func checkpointFolder(t *testing.T, h *harness) string {
	t.Helper()
	folder := filepath.Join(filepath.Dir(h.src.Path), "Example-35B-A3B")
	files := []string{
		filepath.Join(folder, "config.json"),
		filepath.Join(folder, "model-00001.safetensors"),
		filepath.Join(folder, "model.safetensors.index.json"),
		filepath.Join(folder, "tokenizer.json"),
		filepath.Join(folder, "tokenizer_config.json"),
		filepath.Join(folder, "nested", "tokenizer.json"),
	}
	var total int64
	for i, f := range files {
		writeFile(t, f, strings.Repeat(string(rune('a'+i)), 100+i*10))
		st, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		total += st.Size()
	}
	h.sources.list[0] = Source{
		ModelID:      h.src.ModelID,
		Title:        "Example 35B",
		Kind:         SourceCheckpoint,
		Path:         folder,
		Files:        files,
		Bytes:        total,
		Architecture: "deepseek_v41",
	}
	return folder
}

// fileState is the content and the modification time of one entry.
type fileState struct {
	data []byte
	mod  time.Time
}

// walkSnapshot records the content and the modification time of every file under
// the folder, by path relative to it.
func walkSnapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = fileState{data: data, mod: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestDeviceNamesAreRefused: a model whose pack name is a Windows device name gets
// a blocker. A name that only starts like one does not.
func TestDeviceNamesAreRefused(t *testing.T) {
	bad := []string{"CON.gguf", "nul.gguf", "Aux.gguf", "COM1.gguf", "lpt9.gguf", "com1.x.gguf"}
	good := []string{"COM10.gguf", "CONSOLE.gguf"}
	for _, name := range append(append([]string(nil), bad...), good...) {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			h.sources.list[0].Path = filepath.Join(filepath.Dir(h.src.Path), name)
			plan, err := h.svc.Plan(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			got := false
			for _, b := range plan.Blockers {
				if b.Code == apitypes.CodePrepNameReserved {
					got = true
				}
			}
			if want := slices.Contains(bad, name); got != want {
				t.Errorf("name blocker = %v, want %v", got, want)
			}
		})
	}
}

// TestIsDeviceName covers the rule on its own.
func TestIsDeviceName(t *testing.T) {
	for _, name := range []string{"CON", "prn", "Aux", "NUL", "nul.basalt", "COM1", "com9.x", "LPT1", "lpt5"} {
		if !isDeviceName(name) {
			t.Errorf("isDeviceName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"COM0", "COM10", "LPT", "CONSOLE", "console", "model-CON", "COM"} {
		if isDeviceName(name) {
			t.Errorf("isDeviceName(%q) = true, want false", name)
		}
	}
}

// TestAbbreviationRuleIsolated: the rule that refuses an abbreviation of a refused
// flag, on its own. The allow-list refuses every abbreviation as well, because no
// allowed flag is an abbreviation of a refused one. The rule stays as a second
// check: it is the one that names the refusal of an abbreviation.
func TestAbbreviationRuleIsolated(t *testing.T) {
	for _, tok := range []string{"--forc", "--force", "--stream", "--s", "--undo"} {
		if !isRefusedAbbreviation(tok) {
			t.Errorf("isRefusedAbbreviation(%q) = false, want true", tok)
		}
	}
	for _, tok := range []string{"--gguf", "--out", "--na", "-h", "--"} {
		if isRefusedAbbreviation(tok) {
			t.Errorf("isRefusedAbbreviation(%q) = true, want false", tok)
		}
	}
	if err := CheckArgs([]string{"--forc"}); err == nil || !strings.Contains(err.Error(), "abbreviation") && !strings.Contains(err.Error(), "refused") {
		t.Errorf("CheckArgs(--forc) = %v", err)
	}
}

// TestSizeArithmeticIsClamped: the estimate and the need never go negative and never
// overflow.
func TestSizeArithmeticIsClamped(t *testing.T) {
	if got := estimateBytes(math.MaxInt64, 1.0); got != math.MaxInt64/2 {
		t.Errorf("estimateBytes(max) = %d, want half the largest int64", got)
	}
	if got := estimateBytes(-5, 1.0); got != 0 {
		t.Errorf("estimateBytes(negative) = %d, want 0", got)
	}
	if got := estimateBytes(100, math.NaN()); got != 0 {
		t.Errorf("estimateBytes(NaN factor) = %d, want 0", got)
	}
	if got := needBytes(-5); got < spaceMargin {
		t.Errorf("needBytes(negative) = %d, want at least the margin", got)
	}
	if got := needBytes(math.MaxInt64); got != math.MaxInt64 {
		t.Errorf("needBytes(max) = %d, want the largest int64", got)
	}
	if got := needBytes(math.MaxInt64 / 2); got <= 0 {
		t.Errorf("needBytes(half) = %d, want a positive value", got)
	}
}

func TestUnreadableSourceBlocks(t *testing.T) {
	h := newHarness(t, nil, nil)
	if err := os.Remove(h.src.Path); err != nil {
		t.Fatal(err)
	}
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != apitypes.CodePrepSourceUnreadable {
		t.Fatalf("blockers = %+v, want one source_unreadable", plan.Blockers)
	}
	if plan.Blockers[0].Detail["file"] != filepath.Base(h.src.Path) {
		t.Errorf("detail file = %v, want the base name", plan.Blockers[0].Detail["file"])
	}
	if _, err := h.svc.Start(context.Background(), h.request()); errorCode(err) != apitypes.CodePrepSourceUnreadable {
		t.Errorf("Start error code = %q, want source_unreadable", errorCode(err))
	}
}

func TestRelativeModelsFolderIsRefused(t *testing.T) {
	h := newHarness(t, nil, func(_ *Options, h *harness) { h.models = "relative/models" })
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != apitypes.CodePrepNoModelsFolder {
		t.Errorf("blockers = %+v, want one no_models_folder", plan.Blockers)
	}
}

// TestDoneJobCarriesSlowerPack: every job that ends done carries the warning, as the
// plan says, whether or not the converter printed its own warning.
func TestDoneJobCarriesSlowerPack(t *testing.T) {
	h := newHarness(t, nil, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobDone {
		t.Fatalf("job ended with state %q", end.State)
	}
	if !slices.Contains(end.Warnings, apitypes.PrepWarningSlowerPack) {
		t.Errorf("warnings = %v, want %s", end.Warnings, apitypes.PrepWarningSlowerPack)
	}
	// After a restart the history holds the job. Jobs and Overview must agree.
	again, err := New(h.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	list, err := again.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ov, err := again.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, jobs := range map[string][]apitypes.PrepJob{"jobs": list.Jobs, "overview": ov.Jobs} {
		if len(jobs) == 0 || !slices.Contains(jobs[0].Warnings, apitypes.PrepWarningSlowerPack) {
			t.Errorf("after a restart, %s warnings = %v, want %s", name, jobs, apitypes.PrepWarningSlowerPack)
		}
	}
}

// TestJobRunsWithAStubbedFleetAndRAM is a guard that the fakes give a clean plan.
func TestPlanIsCleanForTheDefaultHarness(t *testing.T) {
	h := newHarness(t, nil, nil)
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("blockers = %+v", plan.Blockers)
	}
}

// TestWatchReadsTheLogOnATick drives the tick path of the job: the log line is written
// before the tick, and the job shows the section only after the tick reads the log.
func TestWatchReadsTheLogOnATick(t *testing.T) {
	// wrote is closed after the line is in the log. The fake process reports its
	// start before run writes, so the test waits for wrote before it sends the tick.
	wrote := make(chan struct{})
	run := func(ctx context.Context, spec proc.Spec) int {
		appendLine(spec.LogFile, converterSectionRow("layers/0", 0.001, 100))
		close(wrote)
		<-ctx.Done()
		return 1
	}
	h := newHarness(t, run, func(_ *Options, h *harness) {
		h.clock.tick = make(chan time.Time)
	})
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	select {
	case <-wrote:
	case <-time.After(10 * time.Second):
		t.Fatal("the converter did not write its log line")
	}
	h.clock.tick <- time.Now()
	deadline := time.Now().Add(10 * time.Second)
	for {
		list, err := h.svc.Jobs(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Jobs) > 0 && list.Jobs[0].Section == "layers/0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tick did not read the log")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
		t.Fatal(err)
	}
}

// TestJobEndsWhenAModelLoadsBeforeTheConverter: a model that loads after the start
// was accepted ends the job before the converter starts. The work folder goes, the
// history gets the record, and the source files stay.
func TestJobEndsWhenAModelLoadsBeforeTheConverter(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.convs.onEnsure = func() { h.fleet.busy.Store(1) }
	job, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobFailed || end.Code != apitypes.CodePrepModelLoaded || end.Message == "" {
		t.Fatalf("job ended as state %q code %q message %q", end.State, end.Code, end.Message)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("processes started = %d, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, job.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the work folder is still there: %v", err)
	}
	st := stateOf(t, h)
	if st.Running != nil || len(st.Pending) != 0 {
		t.Errorf("state running = %v, pending = %d; want none", st.Running != nil, len(st.Pending))
	}
	if len(st.History) != 1 || st.History[0].Code != apitypes.CodePrepModelLoaded {
		t.Errorf("history = %+v, want one record with %s", st.History, apitypes.CodePrepModelLoaded)
	}
	if holds, releases := h.guard.counts(); holds != 1 || releases != 1 {
		t.Errorf("guard holds = %d, releases = %d; want 1 and 1", holds, releases)
	}
	if busy, _ := h.svc.Running(); busy {
		t.Error("Running after the job ended")
	}
	if _, err := os.Stat(h.src.Path); err != nil {
		t.Errorf("the source file changed: %v", err)
	}
}

// TestRemoveWorkTriesUntilTheLimit: a removal that always fails is tried removeTries
// times, and the error comes back.
func TestRemoveWorkTriesUntilTheLimit(t *testing.T) {
	var calls int
	h := newHarness(t, nil, func(o *Options, _ *harness) {
		o.RemoveAll = func(string) error {
			calls++
			return errors.New("invented: file in use")
		}
	})
	const jobID = "p-0123456789ab"
	work := filepath.Join(h.models, workFolder, jobID)
	writeFile(t, filepath.Join(work, "out", "x.basalt"), "partial")
	if err := h.svc.removeWork(context.Background(), h.models, jobID, work); err == nil {
		t.Fatal("removeWork succeeded while every try fails")
	}
	if calls != removeTries {
		t.Errorf("RemoveAll calls = %d, want %d", calls, removeTries)
	}
}

// TestRemoveWorkWaitEndsWithTheContext: a cancelled context ends the wait between two
// tries, so only the first try runs.
func TestRemoveWorkWaitEndsWithTheContext(t *testing.T) {
	var calls int
	h := newHarness(t, nil, func(o *Options, h *harness) {
		o.RemoveAll = func(string) error {
			calls++
			return errors.New("invented: file in use")
		}
		h.clock.holdWaits = true
	})
	const jobID = "p-0123456789ab"
	work := filepath.Join(h.models, workFolder, jobID)
	writeFile(t, filepath.Join(work, "out", "x.basalt"), "partial")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.removeWork(ctx, h.models, jobID, work)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("removeWork error = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Errorf("RemoveAll calls = %d, want 1", calls)
	}
}
