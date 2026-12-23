package fleet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// The architecture names of the tests are invented. The program file of the
// test engine holds the anchor and knownArch, and not unknownArch.
const (
	anchorArch  = "tern"
	knownArch   = "heron"
	unknownArch = "osprey"
)

// programFile writes the program file of the test engine: the anchor, the
// known name and the extra names, each ended by a NUL byte, as a linker stores
// them.
func programFile(t *testing.T, names ...string) string {
	t.Helper()
	content := []byte("\x01\x02junk\x00")
	for _, n := range append([]string{anchorArch, knownArch}, names...) {
		content = append(content, n...)
		content = append(content, 0)
	}
	path := filepath.Join(t.TempDir(), "fake-engine.bin")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// tabledEngine is the fake engine with an architecture table. The other
// methods come from the embedded engine.
type tabledEngine struct {
	engine.Engine
	table engine.ArchitectureTable
}

func (e tabledEngine) ArchitectureTable(engine.Installation) engine.ArchitectureTable {
	return e.table
}

// withArchitecture gives the demo models and the draft model of the test the
// architectures in archs, by model ID. A nil table gives the fake engine no
// table, so the fleet cannot tell.
func withArchitecture(t *testing.T, archs map[string]string, table *engine.ArchitectureTable) func(*Deps) {
	t.Helper()
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatal(err)
		}
		adapter := inner
		if table != nil {
			adapter = tabledEngine{Engine: inner, table: *table}
		}
		d.Engines = mustRegistry(t, adapter)
		var entries []ModelEntry
		for _, m := range fake.DemoModels() {
			entries = append(entries, ModelEntry{
				Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes,
				Demo: true, Architecture: archs[m.Ref.ID],
			})
		}
		entries = append(entries, ModelEntry{
			Engine:       engine.Fake,
			Ref:          engine.ModelRef{ID: draftModel, Name: "heron-draft", Format: engine.FormatGGUF, Path: filepath.Join(t.TempDir(), "heron-draft.gguf")},
			Title:        "Heron Draft",
			SizeBytes:    300 << 20,
			Kind:         KindDraft,
			Architecture: archs[draftModel],
		})
		source, err := NewStaticModels(entries)
		if err != nil {
			t.Fatal(err)
		}
		d.Models = source
	}
}

// unsupportedHarness returns a fleet whose demo model has an architecture
// that the program file does not hold. The running model of the swap tests is
// the other demo model, which the file holds.
func unsupportedHarness(t *testing.T) (*harness, string) {
	t.Helper()
	file := programFile(t)
	table := engine.ArchitectureTable{Files: []string{file}, Anchors: []string{anchorArch}}
	archs := map[string]string{demoModel: unknownArch, otherModel: knownArch, draftModel: unknownArch}
	return newHarness(t, withArchitecture(t, archs, &table)), file
}

func TestStartRefusesAnUnsupportedModel(t *testing.T) {
	h, _ := unsupportedHarness(t)
	seq, _ := h.reservation()
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeModelNotSupported)

	version := h.adapter.BuiltIn().Version
	if got := coded.Detail["model"]; got != demoModel {
		t.Errorf("detail model = %v, want %s", got, demoModel)
	}
	if got := coded.Detail["engine"]; got != string(engine.Fake) {
		t.Errorf("detail engine = %v, want %s", got, engine.Fake)
	}
	if got := coded.Detail["engine_version"]; got != version {
		t.Errorf("detail engine_version = %v, want %q", got, version)
	}
	if got := coded.Detail["architecture"]; got != unknownArch {
		t.Errorf("detail architecture = %v, want %s", got, unknownArch)
	}
	advice, ok := coded.Detail["advice"].(*apitypes.FailureAdvice)
	if !ok {
		t.Fatalf("detail advice = %T, want *apitypes.FailureAdvice", coded.Detail["advice"])
	}
	if advice.Code != "model_not_supported" || !advice.Certain || advice.Action != apitypes.AdviceActionEngines {
		t.Errorf("advice = %+v, want a certain model_not_supported with the action engines", advice)
	}
	if advice.HarmlessLines == nil || len(advice.HarmlessLines) != 0 {
		t.Errorf("harmless lines = %#v, want an empty list", advice.HarmlessLines)
	}
	if after, reserved := h.reservation(); after != seq || reserved {
		t.Errorf("start number %d to %d, reserved %v; want no reservation", seq, after, reserved)
	}
	if n := len(h.procs.specs()); n != 0 {
		t.Errorf("%d engine processes started, want none", n)
	}
	h.wantNothingLeft()
}

func TestStartIgnoresUnsupportedWhenAsked(t *testing.T) {
	h, _ := unsupportedHarness(t)
	started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, IgnoreUnsupported: true})
	if err != nil {
		t.Fatalf("Start with IgnoreUnsupported: %v", err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
}

// TestStartSaysNothingWhenItCannotTell checks each case that is silent: the
// start works, and nothing is refused.
func TestStartSaysNothingWhenItCannotTell(t *testing.T) {
	missingFile := filepath.Join(t.TempDir(), "absent.bin")
	tests := []struct {
		name  string
		arch  string
		table *engine.ArchitectureTable
	}{
		{"anchor absent", unknownArch, &engine.ArchitectureTable{Files: []string{programFile(t)}, Anchors: []string{"owl"}}},
		{"no file", unknownArch, &engine.ArchitectureTable{Files: []string{missingFile}, Anchors: []string{anchorArch}}},
		{"no architecture", "", &engine.ArchitectureTable{Files: []string{programFile(t)}, Anchors: []string{anchorArch}}},
		{"no table", unknownArch, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, withArchitecture(t, map[string]string{demoModel: tt.arch}, tt.table))
			started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
			if err != nil {
				t.Fatalf("Start: %v; want no refusal when the fleet cannot tell", err)
			}
			h.untilState(started.ID, apitypes.InstanceReady)
		})
	}
}

func TestSwapRefusesAnUnsupportedModelAndKeepsTheRunningModel(t *testing.T) {
	h, _ := unsupportedHarness(t)
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("Start of the supported model: %v", err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
	seq, _ := h.reservation()

	_, err = h.m.Swap(t.Context(), Want{Model: demoModel}, started.ID)
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("Swap error = %v, want a *LoadError", err)
	}
	if loadErr.Class != unsupportedLoadClass || !loadErr.Marked || loadErr.Model != demoModel {
		t.Errorf("load error = %+v, want the class %s, marked, for %s", loadErr, unsupportedLoadClass, demoModel)
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the running instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d engine processes started, want 1: the running model only", n)
	}
	if after, reserved := h.reservation(); after != seq || reserved {
		t.Errorf("start number %d to %d, reserved %v; want no reservation", seq, after, reserved)
	}
}

// shapedInstalls is the list of copies with its two ways of naming a copy
// switched on or off.
type shapedInstalls struct {
	*StaticInstalls
	hideKept bool
	likely   bool
	calls    *int
}

func (s shapedInstalls) Kept(id engine.ID) (Install, bool) {
	if s.hideKept {
		return Install{}, false
	}
	return s.StaticInstalls.Kept(id)
}

func (s shapedInstalls) Likely(id engine.ID) (engine.Installation, bool) {
	if !s.likely {
		return engine.Installation{}, false
	}
	in, ok := s.StaticInstalls.Kept(id)
	return in.Installation, ok
}

func (s shapedInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	if s.calls != nil {
		*s.calls++
	}
	return s.StaticInstalls.Installation(ctx, id)
}

// withInstalls replaces the list of copies with one that has the given shape.
func withInstalls(hideKept, likely bool, calls *int) func(*Deps) {
	return func(d *Deps) {
		inner := d.Installs.(*StaticInstalls)
		d.Installs = shapedInstalls{StaticInstalls: inner, hideKept: hideKept, likely: likely, calls: calls}
	}
}

func TestCheckLoadOfAnUnsupportedModel(t *testing.T) {
	t.Run("kept copy", func(t *testing.T) {
		h, _ := unsupportedHarness(t)
		err := h.m.CheckLoad(t.Context(), Want{Model: demoModel})
		var loadErr *LoadError
		if !errors.As(err, &loadErr) {
			t.Fatalf("CheckLoad of %s = %v, want a *LoadError", demoModel, err)
		}
		if loadErr.Class != unsupportedLoadClass || !loadErr.Marked {
			t.Errorf("load error = %+v, want the class %s and marked", loadErr, unsupportedLoadClass)
		}
	})
	t.Run("no kept copy reads no copy", func(t *testing.T) {
		calls := 0
		h := newHarness(t, withArchitecture(t, map[string]string{otherModel: unknownArch},
			&engine.ArchitectureTable{Files: []string{programFile(t)}, Anchors: []string{anchorArch}}), withInstalls(true, false, &calls))
		if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
			t.Errorf("CheckLoad with no kept copy = %v, want nil", err)
		}
		if calls != 0 {
			t.Errorf("the fleet read the copy %d times, want none", calls)
		}
	})
	t.Run("nil while an instance of the model runs", func(t *testing.T) {
		h, _ := unsupportedHarness(t)
		// The model runs only because the start ignores its architecture.
		started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, IgnoreUnsupported: true})
		if err != nil {
			t.Fatalf("Start with IgnoreUnsupported: %v", err)
		}
		h.untilState(started.ID, apitypes.InstanceReady)
		if err := h.m.CheckLoad(t.Context(), Want{Model: demoModel}); err != nil {
			t.Errorf("CheckLoad of the running model = %v, want nil", err)
		}
	})
}

// TestPrepareLoad checks the answer of PrepareLoad for each case. It starts
// and stops no engine and reserves no place, so each case checks that.
func TestPrepareLoad(t *testing.T) {
	t.Run("no kept copy searches once and refuses", func(t *testing.T) {
		calls := 0
		h := newHarness(t, withArchitecture(t, map[string]string{demoModel: unknownArch},
			&engine.ArchitectureTable{Files: []string{programFile(t)}, Anchors: []string{anchorArch}}), withInstalls(true, false, &calls))
		seq, _ := h.reservation()
		err := h.m.PrepareLoad(t.Context(), Want{Model: demoModel})
		var loadErr *LoadError
		if !errors.As(err, &loadErr) {
			t.Fatalf("PrepareLoad = %v, want a *LoadError", err)
		}
		if loadErr.Class != unsupportedLoadClass || !loadErr.Marked || loadErr.Model != demoModel {
			t.Errorf("load error = %+v, want the class %s, marked, for %s", loadErr, unsupportedLoadClass, demoModel)
		}
		if calls != 1 {
			t.Errorf("the fleet read the copy %d times, want 1: the search of the start", calls)
		}
		if n := len(h.procs.stops()); n != 0 {
			t.Errorf("%d stops, want none", n)
		}
		if n := len(h.procs.specs()); n != 0 {
			t.Errorf("%d engine processes started, want none", n)
		}
		if after, reserved := h.reservation(); after != seq || reserved {
			t.Errorf("start number %d to %d, reserved %v; want no reservation", seq, after, reserved)
		}
		h.wantNothingLeft()
	})
	t.Run("the copy knows the model", func(t *testing.T) {
		h, _ := unsupportedHarness(t)
		if err := h.m.PrepareLoad(t.Context(), Want{Model: otherModel}); err != nil {
			t.Errorf("PrepareLoad of a supported model = %v, want nil", err)
		}
	})
	t.Run("the fleet cannot tell", func(t *testing.T) {
		h := newHarness(t, withArchitecture(t, map[string]string{demoModel: unknownArch}, nil))
		if err := h.m.PrepareLoad(t.Context(), Want{Model: demoModel}); err != nil {
			t.Errorf("PrepareLoad with no table = %v, want nil", err)
		}
	})
	t.Run("a draft", func(t *testing.T) {
		h, _ := unsupportedHarness(t)
		wantCode(t, h.m.PrepareLoad(t.Context(), Want{Model: draftModel}), apitypes.CodeModelIsDraft)
	})
	t.Run("an unknown model", func(t *testing.T) {
		h, _ := unsupportedHarness(t)
		wantCode(t, h.m.PrepareLoad(t.Context(), Want{Model: "no-such-model"}), apitypes.CodeModelNotFound)
	})
}

func TestModelsMarkUnsupported(t *testing.T) {
	archs := map[string]string{demoModel: unknownArch, otherModel: knownArch, draftModel: unknownArch}
	table := func(file string) *engine.ArchitectureTable {
		return &engine.ArchitectureTable{Files: []string{file}, Anchors: []string{anchorArch}}
	}
	marked := func(t *testing.T, h *harness, id string) bool {
		t.Helper()
		models, err := h.m.Models(t.Context())
		if err != nil {
			t.Fatalf("Models: %v", err)
		}
		for _, m := range models {
			if m.ID == id {
				return m.Unsupported != nil
			}
		}
		t.Fatalf("Models has no model %s", id)
		return false
	}
	t.Run("kept copy", func(t *testing.T) {
		h := newHarness(t, withArchitecture(t, archs, table(programFile(t))))
		if !marked(t, h, demoModel) {
			t.Error("the unsupported model has no mark")
		}
		if marked(t, h, otherModel) {
			t.Error("the supported model has a mark")
		}
		if marked(t, h, draftModel) {
			t.Error("a draft has a mark")
		}
	})
	t.Run("likely copy", func(t *testing.T) {
		h := newHarness(t, withArchitecture(t, archs, table(programFile(t))), withInstalls(true, true, nil))
		if !marked(t, h, demoModel) {
			t.Error("the unsupported model has no mark with the likely copy")
		}
	})
	t.Run("neither copy", func(t *testing.T) {
		h := newHarness(t, withArchitecture(t, archs, table(programFile(t))), withInstalls(true, false, nil))
		if marked(t, h, demoModel) {
			t.Error("a model has a mark when the fleet cannot name a copy")
		}
	})
	t.Run("the mark goes after the file gains the name", func(t *testing.T) {
		file := programFile(t)
		h := newHarness(t, withArchitecture(t, archs, table(file)))
		if !marked(t, h, demoModel) {
			t.Fatal("the unsupported model has no mark before the change")
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, unknownArch...)
		content = append(content, 0)
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if marked(t, h, demoModel) {
			t.Error("the model is still marked after the file gained its name")
		}
	})
}

func TestBringBackIgnoresSupport(t *testing.T) {
	h, _ := unsupportedHarness(t)
	h.m.bringBack(&comebackTarget{model: demoModel}, 0)
	list := h.m.List()
	if len(list) != 1 || list[0].Model != demoModel {
		t.Fatalf("instances = %+v, want one instance of %s", list, demoModel)
	}
	h.untilState(list[0].ID, apitypes.InstanceReady)
}
