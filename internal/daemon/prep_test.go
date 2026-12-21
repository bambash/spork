package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/gguf"
	"github.com/bambash/spork/internal/prep"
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

	adopted := fakeBasaltInstalls{in: engine.Installation{Version: "0.10.0", Root: root, Health: engine.HealthOK}}
	got, err := prepEngines{installs: adopted}.Basalt(context.Background())
	if err != nil {
		t.Fatalf("Basalt: %v", err)
	}
	if got.Python != pythonPath(root, runtime.GOOS) || got.Version != "0.10.0" || !got.Healthy || !got.Default {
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
			in := engine.Installation{Version: "0.10.0", Root: t.TempDir(), Managed: c.managed, Health: engine.HealthOK}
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

// TestPrepFleetBusyCountsInUse: a model that may run counts once.
func TestPrepFleetBusyCountsInUse(t *testing.T) {
	f := prepFleet{inUse: func() []fleet.Use { return []fleet.Use{{}, {}} }}
	if got := f.Busy(); got != 2 {
		t.Errorf("Busy = %d, want 2", got)
	}
	if got := (prepFleet{inUse: func() []fleet.Use { return nil }}).Busy(); got != 0 {
		t.Errorf("Busy with no instance = %d, want 0", got)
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
	opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "0.10.0", Root: home, Health: engine.HealthOK}}}
	opts.Converters = blockingConverters{entered: entered}
	opts.Fleet = idleFleet{}
	opts.Memory = idleMemory{}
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
