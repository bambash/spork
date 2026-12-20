package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// listedEngine is a probeEngine with the name and the formats that the
// engine list reads.
type listedEngine struct {
	*probeEngine
	name    string
	formats []engine.Format
}

func (l listedEngine) Name() string             { return l.name }
func (l listedEngine) Formats() []engine.Format { return l.formats }

// failingEngine is a listed engine whose probe ends with an error.
type failingEngine struct {
	listedEngine
	err error
}

func (f failingEngine) Probe(context.Context, string) (engine.Installation, error) {
	return engine.Installation{}, f.err
}

func listed(id engine.ID, name string, format engine.Format, copies map[string]engine.Installation) listedEngine {
	return listedEngine{probeEngine: &probeEngine{id: id, copies: copies}, name: name, formats: []engine.Format{format}}
}

// withoutCopies returns the engines without their copies, for a test of
// the card fields.
func withoutCopies(in apitypes.EnginesResponse) apitypes.EnginesResponse {
	out := apitypes.EnginesResponse{Engines: slices.Clone(in.Engines)}
	for i := range out.Engines {
		out.Engines[i].Installations = nil
	}
	return out
}

func TestEngineListShowsEachState(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	working := okCopy(d1)
	working.Executable = filepath.Join(d1, "bin", "tern")
	broken := engine.Installation{
		Engine: engine.LlamaCpp, Root: d2, Executable: filepath.Join(d2, "plover"), Health: engine.HealthBroken,
		Problems: []engine.Problem{
			{Code: "no_answer", Message: "The program did not answer."},
			{Code: "cuda_backend_missing", Message: "The copy runs on the CPU only."},
		},
	}
	engines := []engine.Engine{
		listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: working}),
		listed(engine.LlamaCpp, "llama.cpp", engine.FormatGGUF, map[string]engine.Installation{d2: broken}),
		listed(engine.VLLM, "vLLM", engine.FormatSafetensors, nil),
	}
	f := newFoundInstalls(engines, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))

	got, err := newEngineList(engines, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", Formats: []string{"basalt_pack"}, State: apitypes.EngineStateWorking,
			Folder: d1, Program: working.Executable, Version: "0.8.0"},
		{ID: "llamacpp", Name: "llama.cpp", Formats: []string{"gguf"}, State: apitypes.EngineStateFailed,
			Folder: d2, Program: broken.Executable, Problem: "The program did not answer."},
		{ID: "vllm", Name: "vLLM", Formats: []string{"safetensors"}, State: apitypes.EngineStateNotFound},
	}}
	if !reflect.DeepEqual(withoutCopies(got), want) {
		t.Errorf("engines = %+v\nwant %+v", got, want)
	}
}

func TestEngineListProbesOnlyTheEngineFolders(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d2: okCopy(d2)})
	// d2 is a folder of the search path, which a start would probe.
	e.candidates = func(func(string) string) []string { return []string{d2} }
	f := newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))

	got, err := newEngineList([]engine.Engine{e}, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Engines[0].State != apitypes.EngineStateNotFound {
		t.Errorf("state = %q, want not_found: the list probed the search path", got.Engines[0].State)
	}
	if want := []string{d1}; !slices.Equal(e.probes(), want) {
		t.Errorf("probed = %q, want %q", e.probes(), want)
	}
	if e.capsCalls != 0 {
		t.Errorf("the list read the capabilities %d times, want 0", e.capsCalls)
	}
}

func TestEngineListPrefersACopyThatRuns(t *testing.T) {
	d1, d2, d3 := t.TempDir(), t.TempDir(), t.TempDir()
	broken := okCopy(d1)
	broken.Health = engine.HealthBroken
	broken.Problems = []engine.Problem{{Code: "python_env_missing", Message: "The Python environment is missing."}}
	degraded := okCopy(d2)
	degraded.Health = engine.HealthDegraded
	degraded.Problems = []engine.Problem{{Code: "vision_sidecar_missing", Message: "The vision helper is missing."}}
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{d1: broken, d2: degraded, d3: okCopy(d3)})

	f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2, d3}, noEnv, testLogger(&syncBuffer{}))
	got, err := newEngineList([]engine.Engine{e}, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g := got.Engines[0]; g.State != apitypes.EngineStateWorking || g.Folder != d2 || g.Problem != "The vision helper is missing." {
		t.Errorf("engine = %+v, want the degraded copy in %s with its problem", g, d2)
	}

	// No copy can run: the first one found shows, with its problem.
	f = newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	got, err = newEngineList([]engine.Engine{e}, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g := got.Engines[0]; g.State != apitypes.EngineStateFailed || g.Folder != d1 || g.Problem != "The Python environment is missing." {
		t.Errorf("engine = %+v, want the broken copy in %s", g, d1)
	}
}

func TestEngineListShowsTheCopyThatAStartFound(t *testing.T) {
	d1 := t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1)})
	e.candidates = func(func(string) string) []string { return []string{d1} }
	f := newFoundInstalls([]engine.Engine{e}, nil, noEnv, testLogger(&syncBuffer{}))
	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	before := e.probes()

	got, err := newEngineList([]engine.Engine{e}, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g := got.Engines[0]; g.State != apitypes.EngineStateWorking || g.Folder != d1 {
		t.Errorf("engine = %+v, want the copy that the start found", g)
	}
	if !slices.Equal(e.probes(), before) {
		t.Errorf("the list probed again: %q", e.probes())
	}
}

func TestEngineListShowsAProbeThatFails(t *testing.T) {
	d1 := t.TempDir()
	e := failingEngine{listedEngine: listed(engine.LlamaCpp, "llama.cpp", engine.FormatGGUF, nil), err: errors.New("access is denied")}
	f := newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	got, err := newEngineList([]engine.Engine{e}, f).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := apitypes.Engine{
		ID: "llamacpp", Name: "llama.cpp", Formats: []string{"gguf"}, State: apitypes.EngineStateFailed,
		Folder: d1, Problem: "Spork could not probe the copy in this folder: access is denied",
	}
	if !reflect.DeepEqual(withoutCopies(got).Engines[0], want) {
		t.Errorf("engine = %+v, want %+v", got.Engines[0], want)
	}
}

func TestEngineListStopsWhenTheContextEnds(t *testing.T) {
	d1 := t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1)})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newEngineList([]engine.Engine{e}, f).Engines(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestEngineListInDemoMode(t *testing.T) {
	e := listed(engine.Fake, "Fake engine", engine.FormatFake, nil)
	inst := engine.Installation{
		Engine: engine.Fake, Root: "/opt/sample", Executable: "/opt/sample/spork", Version: "0.9.0", Health: engine.HealthOK,
	}
	got, err := newEngineList([]engine.Engine{e}, builtInCopies{engine.Fake: inst}).Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := apitypes.Engine{
		ID: "fake", Name: "Fake engine", Formats: []string{"fake"}, State: apitypes.EngineStateWorking,
		Folder: "/opt/sample", Program: "/opt/sample/spork", Version: "0.9.0",
	}
	if len(got.Engines) != 1 || !reflect.DeepEqual(withoutCopies(got).Engines[0], want) {
		t.Errorf("engines = %+v, want %+v", got.Engines, want)
	}
	wantCopies := []apitypes.EngineInstallation{{ID: "builtin", Folder: "/opt/sample", Program: "/opt/sample/spork",
		Version: "0.9.0", Health: "ok", Problems: []apitypes.EngineProblem{}, Default: true}}
	if !reflect.DeepEqual(got.Engines[0].Installations, wantCopies) {
		t.Errorf("installations = %+v, want %+v", got.Engines[0].Installations, wantCopies)
	}
	if len(e.probes()) != 0 {
		t.Errorf("demo mode probed %q", e.probes())
	}
}

func TestEngineListProbesARecordedCopyOnce(t *testing.T) {
	d1 := t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1)})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	for range 2 {
		got, err := newEngineList([]engine.Engine{e}, f).Engines(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n := len(got.Engines[0].Installations); n != 1 {
			t.Fatalf("installations = %d, want 1", n)
		}
	}
	if want := []string{d1}; !slices.Equal(e.probes(), want) {
		t.Errorf("probed = %q, want %q: a recorded copy is not probed again by a list", e.probes(), want)
	}
}

func TestEngineListShowsEachCopyAndTheDefault(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	broken := okCopy(d1)
	broken.Health = engine.HealthBroken
	broken.Problems = []engine.Problem{{Code: "python_env_missing", Message: "The Python environment is missing."}}
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{d1: broken, d2: okCopy(d2)})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
	ctx := context.Background()

	got, err := newEngineList([]engine.Engine{e}, f).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copies := got.Engines[0].Installations
	id1, id2 := enginemgr.RecordID(engine.Basalt, d1), enginemgr.RecordID(engine.Basalt, d2)
	if len(copies) != 2 || copies[0].ID != id1 || copies[1].ID != id2 {
		t.Fatalf("installations = %+v, want the copies in folder order", copies)
	}
	if copies[0].Health != "broken" || copies[1].Health != "ok" || copies[0].Problems[0].Code != "python_env_missing" {
		t.Errorf("installations = %+v, want a broken copy with its problem, then an ok copy", copies)
	}
	// No default is saved: the flag goes to the copy that a start uses, the
	// copy that can run, and not to the broken copy.
	if !copies[0].Adopted || !copies[1].Adopted || copies[0].AddedAt == nil || !copies[1].Default || copies[0].Default {
		t.Errorf("installations = %+v, want adopted copies with a time, and the flag on the copy that can run", copies)
	}
	if got.Engines[0].Folder != d2 {
		t.Errorf("card folder = %q, want %q: the card shows the copy that can run", got.Engines[0].Folder, d2)
	}

	if err := f.setDefault(engine.Basalt, id2); err != nil {
		t.Fatal(err)
	}
	got, err = newEngineList([]engine.Engine{e}, f).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if copies := got.Engines[0].Installations; copies[0].Default || !copies[1].Default {
		t.Errorf("after the default moved, installations = %+v", copies)
	}
}

func TestEngineListProbesAnEmptyFolderOnce(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	basalt := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{dir: okCopy(dir)})
	llama := listed(engine.LlamaCpp, "llama.cpp", engine.FormatGGUF, nil)
	engines := []engine.Engine{basalt, llama}
	f := newFoundInstalls(engines, []string{dir}, noEnv, testLogger(&syncBuffer{}))
	list := newEngineList(engines, f)
	if _, err := list.Engines(ctx); err != nil {
		t.Fatal(err)
	}
	before := len(basalt.probes()) + len(llama.probes())
	if _, err := list.Engines(ctx); err != nil {
		t.Fatal(err)
	}
	if after := len(basalt.probes()) + len(llama.probes()); after != before {
		t.Errorf("the second list made %d probe calls, want none", after-before)
	}
}
