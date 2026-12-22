package daemon

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/store"
)

// releaseSpy is an installer that records the engine and the refresh of a
// Releases call. Its other methods are never called.
type releaseSpy struct {
	api.EngineInstalls
	engineID string
	refresh  bool
}

func (s *releaseSpy) Releases(_ context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error) {
	s.engineID, s.refresh = engineID, refresh
	return apitypes.EngineReleases{}, nil
}

// TestDoctorCopiesNeedTheRecords: a record file that cannot be read gives an
// error, not a list without copies, so the doctor does not say that no engine
// is installed.
func TestDoctorCopiesNeedTheRecords(t *testing.T) {
	recordsFile := filepath.Join(t.TempDir(), enginemgr.FileName)
	if err := os.Mkdir(recordsFile, 0o700); err != nil {
		t.Fatal(err)
	}
	records := enginemgr.Open(recordsFile, nil, nil, nil)
	adapters := []engine.Engine{basalt.New(basalt.Options{GOOS: "windows"})}
	src := newDoctorEngines(adapters, records, []string{t.TempDir()}, func() api.EngineInstalls { return nil })
	got, _, err := src.Copies(t.Context(), engine.Basalt)
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("Copies error = %v, want a *store.NotReadError", err)
	}
	if len(got) != 0 {
		t.Errorf("copies = %d, want none", len(got))
	}
}

// TestNewDoctorEnginesReadsTheStore checks that the engine checks read the
// copies of the record in the folders, the saved default, and the cached
// release lists of the installer, without a refresh.
func TestNewDoctorEnginesReadsTheStore(t *testing.T) {
	ctx := context.Background()
	dirA := filepath.Join(t.TempDir(), "engines-a")
	dirB := filepath.Join(t.TempDir(), "engines-b")
	store := enginemgr.Open("", nil, nil, nil)
	note := func(id engine.ID, dir, version string, health engine.Health, problems ...engine.Problem) enginemgr.Record {
		t.Helper()
		r, err := store.Note(id, dir, engine.Installation{Engine: id, Version: version,
			Root: dir, Executable: filepath.Join(dir, "program.exe"), Health: health, Problems: problems})
		if err != nil {
			t.Fatalf("note the copy: %v", err)
		}
		return r
	}
	note(engine.Basalt, dirA, "0.10.0", engine.HealthOK)
	saved := note(engine.Basalt, dirB, "0.9.0", engine.HealthBroken,
		engine.Problem{Code: "library_missing", Message: "The library cublas64_13.dll is not beside basalt.exe."})
	note(engine.LlamaCpp, dirA, "b5000", engine.HealthOK)
	if err := store.SetDefault(engine.Basalt, saved.ID); err != nil {
		t.Fatalf("set the default: %v", err)
	}

	adapters := []engine.Engine{basalt.New(basalt.Options{GOOS: "windows"}), llamacpp.New(llamacpp.Deps{})}
	spy := &releaseSpy{}
	src := newDoctorEngines(adapters, store, []string{dirA, dirB}, func() api.EngineInstalls { return spy })
	if len(src.Engines) != 2 || src.Engines[0].ID != engine.Basalt || src.Engines[1].ID != engine.LlamaCpp {
		t.Fatalf("engines = %v, want Basalt then llama.cpp", src.Engines)
	}
	records, got, err := src.Copies(ctx, engine.Basalt)
	if err != nil || len(records) != 2 || got != saved.ID {
		t.Errorf("Basalt copies = %d, default %q, %v; want 2 copies and the saved default", len(records), got, err)
	}
	if records, _, _ := src.Copies(ctx, engine.LlamaCpp); len(records) != 1 {
		t.Errorf("llama.cpp copies = %d, want 1", len(records))
	}
	if _, err := src.Releases(ctx, engine.Basalt); err != nil {
		t.Fatalf("releases: %v", err)
	}
	if spy.engineID != string(engine.Basalt) || spy.refresh {
		t.Errorf("the installer got %q with refresh %t, want basalt without a refresh", spy.engineID, spy.refresh)
	}

	none := newDoctorEngines(adapters, store, []string{dirA, dirB}, func() api.EngineInstalls { return nil })
	if _, err := none.Releases(ctx, engine.Basalt); err == nil {
		t.Errorf("releases without installs = %v, want an error", err)
	}
}

// TestBenchTargetOfKeepsTheLoadTime checks that the target of a run copies
// the load time of the instance, so the saved run keeps it.
func TestBenchTargetOfKeepsTheLoadTime(t *testing.T) {
	load := 12.5
	in := apitypes.Instance{
		ID: "i-test0001", Model: "demo-chat", ModelName: "Demo Chat 1B", ServedName: "demo-chat",
		Engine: "fake", EngineName: "Fake engine", ContextLength: 8192,
		Settings: map[string]any{"context": 8192}, LoadSeconds: &load,
	}
	got := benchTargetOf(in, "0.0.1-test")
	if got.LoadSeconds == nil || *got.LoadSeconds != 12.5 {
		t.Fatalf("LoadSeconds = %v, want 12.5", got.LoadSeconds)
	}
	if got.LoadSeconds == in.LoadSeconds {
		t.Error("LoadSeconds shares the pointer of the instance, want a copy")
	}
	if got.InstanceID != "i-test0001" || got.EngineVersion != "0.0.1-test" || got.ContextLength != 8192 {
		t.Errorf("target = %+v, want the instance and the engine version", got)
	}
	if got.LaunchSettings["context"] != 8192 {
		t.Errorf("LaunchSettings = %v, want the context", got.LaunchSettings)
	}
}

// TestBenchTargetOfWithoutALoadTime checks that an instance without a load
// time gives a target without one.
func TestBenchTargetOfWithoutALoadTime(t *testing.T) {
	got := benchTargetOf(apitypes.Instance{ID: "i-test0001"}, "")
	if got.LoadSeconds != nil {
		t.Errorf("LoadSeconds = %v, want nil", *got.LoadSeconds)
	}
}

// TestBenchTargetOfDropsAnUnusableLoadTime checks that a load time that is not
// a real duration is not stored with the run. A zero load time is usable.
func TestBenchTargetOfDropsAnUnusableLoadTime(t *testing.T) {
	tests := []struct {
		name string
		v    float64
		want bool
	}{
		{name: "a negative value", v: -5, want: false},
		{name: "NaN", v: math.NaN(), want: false},
		{name: "positive infinity", v: math.Inf(1), want: false},
		{name: "negative infinity", v: math.Inf(-1), want: false},
		{name: "zero", v: 0, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.v
			got := benchTargetOf(apitypes.Instance{ID: "i-test0001", LoadSeconds: &v}, "")
			if kept := got.LoadSeconds != nil; kept != tt.want {
				t.Errorf("kept the load time = %v, want %v (value %v)", kept, tt.want, tt.v)
			}
		})
	}
}

// TestNewDoctorEnginesOrdersCopiesAsAStartDoes checks the rule with two
// runnable copies in two folders: with no saved default, the copy in the first
// folder is the one that a start uses.
func TestNewDoctorEnginesOrdersCopiesAsAStartDoes(t *testing.T) {
	first := filepath.Join(t.TempDir(), "first")
	second := filepath.Join(t.TempDir(), "second")
	store := enginemgr.Open("", nil, nil, nil)
	for _, dir := range []string{second, first} {
		if _, err := store.Note(engine.Basalt, dir, engine.Installation{Engine: engine.Basalt, Version: "0.10.0",
			Root: dir, Executable: filepath.Join(dir, "basalt.exe"), Health: engine.HealthOK}); err != nil {
			t.Fatalf("note the copy: %v", err)
		}
	}
	src := newDoctorEngines([]engine.Engine{basalt.New(basalt.Options{GOOS: "windows"})}, store, []string{first, second},
		func() api.EngineInstalls { return nil })
	records, saved, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(records) != 2 {
		t.Fatalf("copies = %d, %v; want 2", len(records), err)
	}
	if records[0].Dir != first {
		t.Errorf("first copy is in %s, want the first folder", records[0].Dir)
	}
	if got := startCopyID(records, saved); got != records[0].ID {
		t.Errorf("the start copy = %s, want the copy in the first folder", got)
	}
}
