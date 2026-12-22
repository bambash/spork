package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/gguf"
	"github.com/bambash/spork/internal/prep"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/telemetry"
)

// prepLibrary returns the library of one folder, with invented models in it:
// a GGUF file of the architecture deepseek41, a checkpoint folder, and a file
// that is no model.
func prepLibrary(t *testing.T) (*modelLibrary, string) {
	t.Helper()
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "invented-model.gguf"), ggufModel("Invented model", "deepseek41", 4096)...)
	cp := filepath.Join(root, "invented-checkpoint")
	if err := os.Mkdir(cp, 0o700); err != nil {
		t.Fatal(err)
	}
	writeCheckpoint(t, cp, 4096)
	writeFile(t, filepath.Join(root, "invented-pack.basalt"), []byte("not a pack"))
	return newModelLibrary([]string{root}, testLogger(&syncBuffer{})), root
}

// TestPrepSourcesKeepGGUFAndCheckpoints: a conversion lists the GGUF models and
// the checkpoints with their architecture. A pack is left out.
func TestPrepSourcesKeepGGUFAndCheckpoints(t *testing.T) {
	lib, _ := prepLibrary(t)
	src := newPrepSources(lib)
	got, err := src.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	arch := map[prep.SourceKind]string{}
	for _, s := range got {
		arch[s.Kind] = s.Architecture
		if len(s.Files) == 0 || !filepath.IsAbs(s.Path) {
			t.Errorf("source %s has no absolute path: %+v", s.ModelID, s)
		}
	}
	if len(got) != 2 {
		t.Fatalf("List = %d sources, want the GGUF model and the checkpoint: %+v", len(got), got)
	}
	if arch[prep.SourceGGUF] != "deepseek41" {
		t.Errorf("GGUF architecture = %q, want deepseek41", arch[prep.SourceGGUF])
	}
	if arch[prep.SourceCheckpoint] != "tern" {
		t.Errorf("checkpoint architecture = %q, want tern", arch[prep.SourceCheckpoint])
	}

	one, err := src.Get(context.Background(), got[0].ModelID)
	if err != nil || one.ModelID != got[0].ModelID {
		t.Errorf("Get = %+v, %v; want the first source", one, err)
	}
	if _, err := src.Get(context.Background(), "no-such-model"); !errors.Is(err, prep.ErrSourceNotFound) {
		t.Errorf("Get of an unknown ID = %v, want ErrSourceNotFound", err)
	}
}

// TestPrepSourcesCacheByStamp: the architecture is read once for two lists of
// the same files.
func TestPrepSourcesCacheByStamp(t *testing.T) {
	lib, _ := prepLibrary(t)
	src := newPrepSources(lib)
	reads := 0
	src.readGGUF = func(ctx context.Context, path string) (*gguf.Info, error) {
		reads++
		return gguf.Read(ctx, path)
	}
	for range 2 {
		if _, err := src.List(context.Background()); err != nil {
			t.Fatalf("List: %v", err)
		}
	}
	if reads != 1 {
		t.Errorf("the GGUF reader ran %d times for two lists, want 1", reads)
	}
}

// TestPrepEnginesPythonPath: the Python of a Basalt copy is in its own
// environment, on each system.
func TestPrepEnginesPythonPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "basalt")
	cases := []struct {
		goos, want string
	}{
		{"windows", filepath.Join(root, ".venv", "Scripts", "python.exe")},
		{"linux", filepath.Join(root, ".venv", "bin", "python")},
		{"darwin", filepath.Join(root, ".venv", "bin", "python")},
	}
	for _, c := range cases {
		if got := pythonPath(root, c.goos); got != c.want {
			t.Errorf("pythonPath(%s) = %q, want %q", c.goos, got, c.want)
		}
	}

	adopted := fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: root, Health: engine.HealthOK}}
	got, err := prepEngines{installs: adopted}.Basalt(context.Background())
	if err != nil {
		t.Fatalf("Basalt: %v", err)
	}
	if got.Python != pythonPath(root, runtime.GOOS) || got.Version != "v0.10.0" || !got.Healthy || !got.Default {
		t.Errorf("Basalt = %+v, want the copy of this system", got)
	}
}

// fakeBasaltInstalls reports one copy of Basalt.
type fakeBasaltInstalls struct {
	in  engine.Installation
	err error
}

func (f fakeBasaltInstalls) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	return f.in, engine.Capabilities{}, f.err
}

// fakeRepos reports the repository of the engine.
type fakeRepos struct{ repo apitypes.EngineRepository }

func (f fakeRepos) Repository(context.Context, string) (apitypes.EngineRepository, error) {
	return f.repo, nil
}

// TestPrepEnginesDefaultCopy: a copy that the daemon installed is the default
// only when it follows the default repository. An adopted copy is always the
// default.
func TestPrepEnginesDefaultCopy(t *testing.T) {
	const def = "https://example.invalid/basalt"
	cases := []struct {
		name    string
		managed bool
		repo    apitypes.EngineRepository
		want    bool
	}{
		{"adopted copy", false, apitypes.EngineRepository{}, true},
		{"managed copy of the default repository", true, apitypes.EngineRepository{Default: def, Effective: def}, true},
		{"managed copy of another repository", true, apitypes.EngineRepository{Default: def, Effective: "https://example.invalid/fork"}, false},
		{"managed copy with a problem", true, apitypes.EngineRepository{Default: def, Effective: def, Problem: "not a repository"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := engine.Installation{Version: "v0.10.0", Root: t.TempDir(), Managed: c.managed, Health: engine.HealthOK}
			got, err := prepEngines{installs: fakeBasaltInstalls{in: in}, repos: fakeRepos{repo: c.repo}}.Basalt(context.Background())
			if err != nil {
				t.Fatalf("Basalt: %v", err)
			}
			if got.Default != c.want {
				t.Errorf("Default = %t, want %t", got.Default, c.want)
			}
		})
	}
}

// TestPrepEnginesNoCopy: no copy of Basalt is an engine with no version.
func TestPrepEnginesNoCopy(t *testing.T) {
	got, err := prepEngines{installs: fakeBasaltInstalls{err: fleet.ErrNotInstalled}}.Basalt(context.Background())
	if err != nil || got.Version != "" {
		t.Errorf("Basalt = %+v, %v; want an engine with no version", got, err)
	}
}

// TestPrepEnginesVersionWithAV: a copy that reports v0.10.0 gives the real
// service a source with its recipe. The overview reports the version without v.
func TestPrepEnginesVersionWithAV(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(t.TempDir(), "invented.gguf")
	writeFile(t, file, []byte("x"))
	w := &wiring{layout: config.Layout{Home: home}, log: testLogger(&syncBuffer{}), clock: realClock{}, hub: events.NewHubWithClock(time.Now)}
	opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fakePrepFleet{}})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	opts.ModelsDir = func() string { return t.TempDir() }
	opts.Sources = oneSource{src: prep.Source{
		ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: file, Files: []string{file},
		Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
	}}
	opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: home, Health: engine.HealthOK}}}
	opts.Converters = readyConverter{script: filepath.Join(home, "convert.py")}
	opts.Fleet = idleFleet{}
	opts.Memory = idleMemory{}
	opts.System = idleSystem
	opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	svc, err := prep.New(opts)
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })

	ov, err := svc.Overview(context.Background())
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.Engine.Version != "0.10.0" {
		t.Errorf("engine version = %q, want 0.10.0", ov.Engine.Version)
	}
	if len(ov.Sources) != 1 || !slices.Contains(ov.Sources[0].Recipes, "gguf-deepseek41") {
		t.Errorf("sources = %+v, want the source with recipe gguf-deepseek41", ov.Sources)
	}
}

// fakePrepFleet is the fleet of the wiring tests. It reports the occupied
// count, and it keeps the check that prep gives it.
type fakePrepFleet struct {
	occupied int
	check    func() (busy bool, job string)
	// workDir is a folder that the test watches. gone says whether it was
	// missing when the check was given to the fleet.
	workDir string
	gone    bool
}

// Occupied returns the count of the fake.
func (f *fakePrepFleet) Occupied() int { return f.occupied }

// SetPrepCheck keeps the check, and notes whether workDir is missing now.
func (f *fakePrepFleet) SetPrepCheck(check func() (busy bool, job string)) {
	f.check = check
	if f.workDir != "" {
		_, err := os.Stat(f.workDir)
		f.gone = errors.Is(err, os.ErrNotExist)
	}
}

// TestPrepFleetBusyCountsOccupied: prep counts what the fleet reports as
// occupied, which includes a start under way.
func TestPrepFleetBusyCountsOccupied(t *testing.T) {
	if got := (prepFleet{fleet: &fakePrepFleet{occupied: 2}}).Busy(); got != 2 {
		t.Errorf("Busy = %d, want 2", got)
	}
	if got := (prepFleet{fleet: &fakePrepFleet{}}).Busy(); got != 0 {
		t.Errorf("Busy with no instance = %d, want 0", got)
	}
}

// TestBuildPrepRecoversBeforeItOffersTheService: a job that an earlier run left
// is settled before the service is offered, and the fleet gets the check of
// the service after the recovery.
func TestBuildPrepRecoversBeforeItOffersTheService(t *testing.T) {
	const jobID = "p-0123456789ab"
	home := configtest.Home(t)
	layout := config.Layout{Home: home}
	if err := layout.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	models := t.TempDir()
	cfg := config.Default()
	cfg.Models.Dir = models
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	work := filepath.Join(models, ".spork-prep", jobID)
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, "left-over.part"), []byte("x"))
	// The state names the folder with the path of this system, as the service
	// writes it. Recover drops an entry whose folder has another path.
	state, err := json.Marshal(map[string]any{"running": map[string]any{
		"job_id": jobID, "work_dir": work, "record": map[string]any{"job_id": jobID, "state": "running"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(layout.StateDir(), "prep.json"), state)

	lib, _ := prepLibrary(t)
	w := &wiring{layout: layout, log: testLogger(&syncBuffer{}), clock: realClock{}, hub: events.NewHubWithClock(time.Now), procs: proc.New(nil)}
	w.library = lib
	f := &fakePrepFleet{workDir: work}
	if err := buildPrep(context.Background(), w, prepDeps{
		library: lib, installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: f,
	}); err != nil {
		t.Fatalf("buildPrep: %v", err)
	}
	if w.services.Prep == nil || len(w.stops) == 0 || w.stops[len(w.stops)-1].name != "prep" {
		t.Fatalf("the service is %v and the shutdowns are %+v; want the service and a shutdown named prep", w.services.Prep, w.stops)
	}
	if !f.gone {
		t.Error("the work folder of the earlier job was still there when the check was given to the fleet")
	}
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the work folder stat = %v, want it removed", err)
	}
	if f.check == nil {
		t.Fatal("the fleet got no prep check")
	}
	if busy, job := f.check(); busy || job != "" {
		t.Errorf("the check of an idle service = %v, %q; want no job", busy, job)
	}
	list, err := w.services.Prep.Jobs(context.Background())
	if err != nil || len(list.Jobs) != 1 || list.Jobs[0].State != apitypes.PrepJobInterrupted {
		t.Errorf("Jobs = %+v, %v; want the earlier job, interrupted", list, err)
	}
}

// TestManagedModelsDirReadsTheConfigFile: the models folder of the config file
// is used when it is absolute, cleaned. A relative folder or no file gives "".
func TestManagedModelsDirReadsTheConfigFile(t *testing.T) {
	models := t.TempDir()
	cases := []struct {
		name   string
		write  bool
		models string
		want   string
	}{
		{"absolute with a trailing separator", true, models + string(filepath.Separator), filepath.Clean(models)},
		{"relative folder", true, "models", ""},
		{"no config file", false, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			layout := config.Layout{Home: t.TempDir()}
			if c.write {
				cfg := config.Default()
				cfg.Models.Dir = c.models
				if err := config.Save(layout.ConfigFile(), cfg); err != nil {
					t.Fatalf("Save: %v", err)
				}
			}
			if got := managedModelsDir(layout); got != c.want {
				t.Errorf("managedModelsDir = %q, want %q", got, c.want)
			}
		})
	}
}

// startRecorder records the starts of the converter and refuses each one.
type startRecorder struct {
	mu    sync.Mutex
	specs []proc.Spec
}

// Start records the spec and refuses it, so the job ends at once.
func (r *startRecorder) Start(_ context.Context, spec proc.Spec) (proc.Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.specs = append(r.specs, spec)
	return proc.Identity{}, errors.New("the fake converter does not start")
}

// Wait reports no exit, and it is not called in the test.
func (r *startRecorder) Wait(context.Context, proc.Identity) (int, bool, error) {
	return 0, false, nil
}

// Stop does nothing: no process runs.
func (r *startRecorder) Stop(context.Context, proc.Identity, proc.StopOptions) error { return nil }

// Alive reports that no process runs.
func (r *startRecorder) Alive(proc.Identity) bool { return false }

// readyConverter reports a ready converter of any version, with no download.
type readyConverter struct{ script string }

func (c readyConverter) State(string, prep.Engine) string { return apitypes.PrepConverterReady }

func (c readyConverter) Ensure(context.Context, string, prep.Engine, func(done, total int64)) (prep.Converter, error) {
	return prep.Converter{Script: c.script, Version: "0.10.0", Commit: "0123456789abcdef0123456789abcdef01234567"}, nil
}

// TestPrepConverterEnvironmentHasNoSecrets: the converter gets its own folders
// and no token and no Python path from the environment of the daemon.
func TestPrepConverterEnvironmentHasNoSecrets(t *testing.T) {
	t.Setenv("HF_TOKEN", "invented-hf-value")
	t.Setenv("PYTHONPATH", "/invented/path")
	home := t.TempDir()
	models := t.TempDir()
	file := filepath.Join(t.TempDir(), "invented.gguf")
	writeFile(t, file, []byte("x"))
	w := &wiring{layout: config.Layout{Home: home}, log: testLogger(&syncBuffer{}), clock: realClock{}, hub: events.NewHubWithClock(time.Now)}
	opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fakePrepFleet{}})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	recorder := &startRecorder{}
	ended := make(chan apitypes.PrepJob, 1)
	opts.ModelsDir = func() string { return models }
	opts.Sources = oneSource{src: prep.Source{
		ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: file, Files: []string{file},
		Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
	}}
	opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: home, Health: engine.HealthOK}}}
	opts.Converters = readyConverter{script: filepath.Join(home, "convert.py")}
	opts.Procs = recorder
	opts.Fleet = idleFleet{}
	opts.Memory = idleMemory{}
	opts.System = idleSystem
	opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	opts.OnEnd = func(job apitypes.PrepJob) { ended <- job }
	svc, err := prep.New(opts)
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if _, err := svc.Start(context.Background(), apitypes.PrepRequest{ModelID: "gguf-invented", RecipeID: "gguf-deepseek41"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not end")
	}

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.specs) != 1 {
		t.Fatalf("%d converter starts, want 1", len(recorder.specs))
	}
	env := recorder.specs[0].Env
	var tmp string
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "HF_TOKEN="), strings.HasPrefix(kv, "PYTHONPATH="):
			t.Errorf("the converter environment has %q, want no such variable", strings.SplitN(kv, "=", 2)[0])
		case strings.HasPrefix(kv, "TMP="):
			tmp = strings.TrimPrefix(kv, "TMP=")
		}
	}
	if !slices.Contains(env, "NO_COLOR=1") {
		t.Errorf("the converter environment has no NO_COLOR=1")
	}
	if !strings.HasPrefix(tmp, filepath.Join(models, ".spork-prep")) || filepath.Base(tmp) != "tmp" {
		t.Errorf("TMP = %q, want a tmp folder under the work folders of the models folder", tmp)
	}
}

// TestPrepSourcesForgetARemovedModel: a model that the library no longer lists
// leaves the architecture cache, and the models that it still lists stay.
func TestPrepSourcesForgetARemovedModel(t *testing.T) {
	lib, _ := prepLibrary(t)
	src := newPrepSources(lib)
	if _, err := src.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	src.mu.Lock()
	src.archs["gguf-removed-invented"] = archRead{stamp: "1:1:0", arch: "deepseek41"}
	before := len(src.archs)
	src.mu.Unlock()

	if _, err := src.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if _, ok := src.archs["gguf-removed-invented"]; ok {
		t.Error("the architecture of a removed model stayed in the cache")
	}
	if len(src.archs) != before-1 || len(src.archs) == 0 {
		t.Errorf("the cache has %d entries, want the %d of the listed models", len(src.archs), before-1)
	}
}

// TestPrepSourcesCacheDropsTheOldestEntry: at the bound, a new model removes the
// entry that was written first, and the other entries stay.
func TestPrepSourcesCacheDropsTheOldestEntry(t *testing.T) {
	lib, _ := prepLibrary(t)
	src := newPrepSources(lib)
	src.mu.Lock()
	for i := range maxArchReads {
		src.archs[fmt.Sprintf("gguf-invented-%d", i)] = archRead{stamp: "1:1:0", arch: "deepseek41", order: uint64(i + 1)}
	}
	src.next = maxArchReads
	src.mu.Unlock()

	entries, err := src.lib.List(context.Background())
	if err != nil || len(entries) == 0 {
		t.Fatalf("library List = %d entries, %v", len(entries), err)
	}
	libID := entries[0].Ref.ID
	if _, err := src.Get(context.Background(), libID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.archs) != maxArchReads {
		t.Errorf("the cache has %d entries, want %d", len(src.archs), maxArchReads)
	}
	if _, ok := src.archs["gguf-invented-0"]; ok {
		t.Error("the oldest entry stayed in the cache at the bound")
	}
	if _, ok := src.archs["gguf-invented-1"]; !ok {
		t.Error("an entry that was not the oldest left the cache")
	}
	if _, ok := src.archs[libID]; !ok {
		t.Error("the new model is not in the cache")
	}
}

// TestPrepSourcesCacheKeepsEntriesBelowTheBound: below the bound, no entry leaves.
func TestPrepSourcesCacheKeepsEntriesBelowTheBound(t *testing.T) {
	lib, _ := prepLibrary(t)
	src := newPrepSources(lib)
	src.mu.Lock()
	for i := range maxArchReads - 1 {
		src.archs[fmt.Sprintf("gguf-invented-%d", i)] = archRead{stamp: "1:1:0", arch: "deepseek41", order: uint64(i + 1)}
	}
	src.next = maxArchReads - 1
	src.mu.Unlock()

	entries, err := src.lib.List(context.Background())
	if err != nil || len(entries) == 0 {
		t.Fatalf("library List = %d entries, %v", len(entries), err)
	}
	if _, err := src.Get(context.Background(), entries[0].Ref.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.archs) != maxArchReads {
		t.Errorf("the cache has %d entries, want %d", len(src.archs), maxArchReads)
	}
	if _, ok := src.archs["gguf-invented-0"]; !ok {
		t.Error("an entry left the cache below the bound")
	}
}

// TestDemoDaemonHasNoPrep: demo mode builds no conversion service, even when
// the dependencies are there.
func TestDemoDaemonHasNoPrep(t *testing.T) {
	lib, _ := prepLibrary(t)
	w := &wiring{demo: true, layout: config.Layout{Home: t.TempDir()}, log: testLogger(&syncBuffer{}), clock: realClock{}}
	w.library = lib
	if err := buildPrep(context.Background(), w, prepDeps{
		library: lib, installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fleet.Manager{},
	}); err != nil {
		t.Fatalf("buildPrep: %v", err)
	}
	if w.services.Prep != nil || len(w.stops) != 0 {
		t.Errorf("demo daemon has a prep service %v and %d shutdowns; want none", w.services.Prep, len(w.stops))
	}
}

// blockingConverters reports a ready converter and blocks its download until
// the job ends, so a job runs while the daemon stops.
type blockingConverters struct{ entered chan struct{} }

func (b blockingConverters) State(string, prep.Engine) string { return apitypes.PrepConverterReady }

func (b blockingConverters) Ensure(ctx context.Context, _ string, _ prep.Engine, _ func(done, total int64)) (prep.Converter, error) {
	close(b.entered)
	<-ctx.Done()
	return prep.Converter{}, ctx.Err()
}

// oneSource is the library of a test: one GGUF model, whose file is empty and
// never converted.
type oneSource struct{ src prep.Source }

func (o oneSource) List(context.Context) ([]prep.Source, error) { return []prep.Source{o.src}, nil }

func (o oneSource) Get(_ context.Context, id string) (prep.Source, error) {
	if id != o.src.ModelID {
		return prep.Source{}, prep.ErrSourceNotFound
	}
	return o.src, nil
}

// idleFleet reports no instance and idleMemory reports no RAM figure.
type idleFleet struct{}

func (idleFleet) Busy() int { return 0 }

type idleMemory struct{}

func (idleMemory) AvailableRAM() (int64, bool) { return 0, false }

// idleSystem names no system, as a daemon with no sample does.
func idleSystem() apitypes.MemorySystem { return "" }

// TestPrepStopDoesNotHangOnAJob: the daemon stops within its wait while a
// conversion runs. The job is cancelled and its end is saved.
func TestPrepStopDoesNotHangOnAJob(t *testing.T) {
	home := t.TempDir()
	models := t.TempDir()
	file := filepath.Join(t.TempDir(), "invented.gguf")
	writeFile(t, file, []byte("x"))
	w := &wiring{layout: config.Layout{Home: home}, log: testLogger(&syncBuffer{}), clock: realClock{}, hub: events.NewHubWithClock(time.Now)}
	opts, err := prepOptions(w, prepDeps{library: nil, installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{})})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	entered := make(chan struct{})
	opts.ModelsDir = func() string { return models }
	opts.Sources = oneSource{src: prep.Source{
		ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: file, Files: []string{file},
		Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
	}}
	opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: home, Health: engine.HealthOK}}}
	opts.Converters = blockingConverters{entered: entered}
	opts.Fleet = idleFleet{}
	opts.Memory = idleMemory{}
	opts.System = idleSystem
	opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	svc, err := prep.New(opts)
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	if _, err := svc.Start(context.Background(), apitypes.PrepRequest{ModelID: "gguf-invented", RecipeID: "gguf-deepseek41"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the job never reached the converter")
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := svc.Close(stopCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	jobs, err := svc.Jobs(context.Background())
	if err != nil || len(jobs.Jobs) != 1 || jobs.Jobs[0].State != apitypes.PrepJobCancelled {
		t.Errorf("Jobs = %+v, %v; want the one job, cancelled", jobs, err)
	}
}

// TestPrepSourcesLeaveOutAnUnknownType: a file of an unknown type is no
// conversion source, so its ID is not found.
func TestPrepSourcesLeaveOutAnUnknownType(t *testing.T) {
	lib, root := prepLibrary(t)
	other := filepath.Join(root, "invented-stats.gguf")
	writeGGUF(t, other, ggufOther("seasoning")...)
	all, err := lib.ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, e := range all {
		if e.Ref.Path == other {
			id = e.Ref.ID
		}
	}
	if id == "" {
		t.Fatal("the library holds no file of the unknown type")
	}
	src := newPrepSources(lib)
	got, err := src.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, s := range got {
		if s.ModelID == id {
			t.Errorf("List holds the file of the unknown type: %+v", s)
		}
	}
	if _, err := src.Get(context.Background(), id); !errors.Is(err, prep.ErrSourceNotFound) {
		t.Errorf("Get of the file = %v, want ErrSourceNotFound", err)
	}
}

// TestMemorySystemOf checks that the prep service learns the system of the memory from
// the newest sample, and that no sample names no system.
func TestMemorySystemOf(t *testing.T) {
	linux := telemetry.Sample{Memory: telemetry.Memory{System: apitypes.MemorySystemLinux}}
	windows := telemetry.Sample{}
	tests := []struct {
		name   string
		sample telemetry.Sample
		ok     bool
		want   apitypes.MemorySystem
	}{
		{"no sample", linux, false, ""},
		{"linux sample", linux, true, apitypes.MemorySystemLinux},
		{"windows sample", windows, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := memorySystemOf(tt.sample, tt.ok); got != tt.want {
				t.Errorf("memorySystemOf = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestPrepOptionsWireTheSystemOfTheSampler: the prep service learns the system of the
// memory from the sampler. Without this line a Linux daemon would block a start on RAM.
func TestPrepOptionsWireTheSystemOfTheSampler(t *testing.T) {
	home := t.TempDir()
	w := &wiring{layout: config.Layout{Home: home}, log: testLogger(&syncBuffer{}), clock: realClock{}, hub: events.NewHubWithClock(time.Now)}
	sampler := telemetry.New(telemetry.Options{})
	opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fakePrepFleet{}, sampler: sampler})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	if opts.System == nil {
		t.Fatal("prepOptions leaves out the system of the memory")
	}
	if got := opts.System(); got != "" {
		t.Errorf("System before any sample = %q, want empty", got)
	}
}
