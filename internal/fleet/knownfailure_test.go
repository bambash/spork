package fleet

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/machine"
)

// failingPackID is the ID of the invented pack of failingPack.
const failingPackID = "library-example-pack"

// failingPack returns a catalog with one invented pack, and the library entry
// that has the facts of that pack. The catalog holds a long-prompt failure of
// the pack on discrete memory. It goes through catalog.Parse, so the tests
// match the model as the daemon does.
func failingPack(t *testing.T) (*catalog.Catalog, ModelEntry) {
	t.Helper()
	geom := fit.Geometry{Layers: 32, KVLayers: 32, KVHeads: 2, KeyDim: 128, ValueDim: 128}
	variant, entry := basaltPackPair(failingPackID, "MXFP4", 8_000_000_000, 131072, geom)
	source := apitypes.CatalogProvenance{Source: "Example notes"}
	variant.EngineProvenance = source
	variant.Download.Repo = "example-org/Example-14B-Basalt"
	variant.Download.Revision = strings.Repeat("a", 40)
	variant.Download.Choice = "pack:Example-14B-MXFP4.basalt"
	variant.Download.Provenance = source
	variant.KnownFailures = []apitypes.CatalogKnownFailure{{
		Code: apitypes.CatalogFailureLongPrompt, EngineVersion: "0.10.0",
		MemoryKind: apitypes.MachineMemoryDiscrete, Provenance: source,
	}}
	data, err := json.Marshal(apitypes.Catalog{
		SchemaVersion: catalog.SchemaVersion,
		Version:       1,
		Families: []apitypes.CatalogFamily{{
			ID: "example-14b", Name: "Example 14B", Variants: []apitypes.CatalogVariant{variant},
		}},
	})
	if err != nil {
		t.Fatalf("encode the catalog: %v", err)
	}
	cat, err := catalog.Parse(data, catalog.Names{
		RepoID:   func(string) bool { return true },
		FilePath: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("parse the catalog: %v", err)
	}
	return cat, entry
}

// knownFailuresInTheList returns the known failures that the model list of a
// fleet gives to each model, by the ID of the model. The fleet has the catalog
// and the library pack of failingPack.
func knownFailuresInTheList(t *testing.T, change func(*Deps)) map[string][]apitypes.CatalogKnownFailure {
	t.Helper()
	cat, entry := failingPack(t)
	h, _ := mixedHarness(t, []ModelEntry{entry}, func(d *Deps) { d.KnownFailures = cat.KnownFailures }, change)
	list, err := h.m.Advertised(t.Context())
	if err != nil {
		t.Fatalf("Advertised: %v", err)
	}
	out := make(map[string][]apitypes.CatalogKnownFailure)
	for _, a := range list {
		out[a.Entry.Ref.ID] = a.KnownFailures
	}
	return out
}

// TestTheModelListKnowsTheFailuresOfThisKindOfMemory checks that the model list
// names the known failure of a catalog pack only on the kind of GPU memory that
// the failure was measured on. A model without a kept profile gets none, and so
// does a demo model.
func TestTheModelListKnowsTheFailuresOfThisKindOfMemory(t *testing.T) {
	noProfile := func(d *Deps) {
		d.MachineKept = func() (machine.Profile, bool) { return machine.Profile{}, false }
	}
	tests := []struct {
		name   string
		change func(*Deps)
		want   []apitypes.CatalogFailure
	}{
		{"discrete memory names the failure", linuxCardChange(apitypes.MachineMemoryDiscrete), []apitypes.CatalogFailure{apitypes.CatalogFailureLongPrompt}},
		{"unified memory names none", linuxCardChange(apitypes.MachineMemoryUnified), nil},
		{"unknown memory names none", linuxCardChange(apitypes.MachineMemoryUnknown), nil},
		{"no kept profile names none", noProfile, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := knownFailuresInTheList(t, tt.change)
			failures := got[failingPackID]
			if len(failures) != len(tt.want) {
				t.Fatalf("the pack has %d known failures, want %d: %+v", len(failures), len(tt.want), failures)
			}
			for i, f := range failures {
				if f.Code != tt.want[i] {
					t.Errorf("failure %d = %q, want %q", i, f.Code, tt.want[i])
				}
			}
			for id, failures := range got {
				if id != failingPackID && len(failures) != 0 {
					t.Errorf("model %s has known failures %+v, want none", id, failures)
				}
			}
		})
	}
}

// knownFailureOn returns the change of a Linux machine with a card of the kind
// of GPU memory that is given. The catalog holds a long-prompt failure of every
// model on discrete memory, measured with 0.10.0.
func knownFailureOn(kind apitypes.MachineMemoryKind) func(*Deps) {
	return func(d *Deps) {
		linuxCardChange(kind)(d)
		d.KnownFailures = func(fit.Model) []apitypes.CatalogKnownFailure {
			return []apitypes.CatalogKnownFailure{{
				Code: apitypes.CatalogFailureLongPrompt, EngineVersion: "0.10.0", MemoryKind: apitypes.MachineMemoryDiscrete,
			}}
		}
	}
}

// wantKnownFailureRefusal checks the refusal of a load on demand that a known
// failure makes. The loaded instance keeps running, and nothing stops or starts.
func wantKnownFailureRefusal(t *testing.T, h *harness, loaded apitypes.Instance, err error, model string) {
	t.Helper()
	var refused *LoadError
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want a *LoadError", err)
	}
	want := LoadError{
		Model: model, Class: "model_known_failure", Code: "model_known_failure",
		Reason: "The model answers short prompts, and the engine fails on a long one. This was measured with Fake engine 0.10.0.",
		Marked: true,
	}
	if *refused != want {
		t.Errorf("LoadError = %+v, want %+v", *refused, want)
	}
	if got := h.get(loaded.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// TestALoadWithAKnownFailureKeepsTheLoadedModel: the preparation and the swap
// both refuse a model with a known failure on this kind of GPU memory, while
// another model is loaded. Nothing stops or starts, no place is reserved, and
// the fleet remembers no failed load.
func TestALoadWithAKnownFailureKeepsTheLoadedModel(t *testing.T) {
	cases := []struct {
		name string
		load func(h *harness, loaded string) error
	}{
		{"the preparation", func(h *harness, _ string) error {
			return h.m.PrepareLoad(h.t.Context(), Want{Model: otherModel})
		}},
		{"the swap", func(h *harness, loaded string) error {
			_, err := h.m.Swap(h.t.Context(), Want{Model: otherModel}, loaded)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
			ready := h.readyDemo()
			seq, reserved := h.reservation()

			err := tc.load(h, ready.ID)
			wantKnownFailureRefusal(t, h, ready, err, otherModel)
			if stops, starts := len(h.procs.stops()), len(h.procs.specs()); stops != 0 || starts != 1 {
				t.Errorf("%d stops and %d starts, want no stop and the first start only", stops, starts)
			}
			if after, now := h.reservation(); after != seq || now != reserved {
				t.Errorf("start number %d to %d, reserved %v to %v; want no change", seq, after, reserved, now)
			}
			if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
				t.Errorf("CheckLoad after the refusal = %v, want nil: no load failed", err)
			}
		})
	}
}

// TestAMachineWithoutTheKnownFailureSwapsAsBefore: a load of the model swaps
// the loaded model out when the machine has no known failure of the model:
// unified memory, unknown memory, no kept profile, no catalog, or a catalog
// that holds none.
func TestAMachineWithoutTheKnownFailureSwapsAsBefore(t *testing.T) {
	noProfile := func(d *Deps) {
		knownFailureOn(apitypes.MachineMemoryDiscrete)(d)
		d.MachineKept = func() (machine.Profile, bool) { return machine.Profile{}, false }
	}
	cases := []struct {
		name   string
		change func(*Deps)
	}{
		{"unified memory", knownFailureOn(apitypes.MachineMemoryUnified)},
		{"unknown memory", knownFailureOn(apitypes.MachineMemoryUnknown)},
		{"no kept profile", noProfile},
		{"no catalog", linuxCardChange(apitypes.MachineMemoryDiscrete)},
		{"a catalog with no failure", func(d *Deps) {
			linuxCardChange(apitypes.MachineMemoryDiscrete)(d)
			d.KnownFailures = func(fit.Model) []apitypes.CatalogKnownFailure { return nil }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.change)
			old := h.readyDemo()
			if err := h.m.PrepareLoad(t.Context(), Want{Model: otherModel}); err != nil {
				t.Fatalf("PrepareLoad = %v, want nil", err)
			}
			swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
			if err != nil {
				t.Fatalf("Swap = %v, want nil", err)
			}
			if got := h.untilState(swapped.ID, apitypes.InstanceReady); got.Model != otherModel {
				t.Errorf("the new instance has the model %s, want %s", got.Model, otherModel)
			}
		})
	}
}

// TestAKnownFailureRefusesNothingWhenNoOtherModelIsLost: with nothing loaded, or
// with the model loaded already, or with another recipe of the loaded model,
// the load goes on.
func TestAKnownFailureRefusesNothingWhenNoOtherModelIsLost(t *testing.T) {
	t.Run("nothing is loaded", func(t *testing.T) {
		h := newHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		if err := h.m.PrepareLoad(t.Context(), Want{Model: otherModel}); err != nil {
			t.Fatalf("PrepareLoad = %v, want nil", err)
		}
		started, err := h.m.Swap(t.Context(), Want{Model: otherModel}, "")
		if err != nil {
			t.Fatalf("Swap = %v, want nil", err)
		}
		h.untilState(started.ID, apitypes.InstanceReady)
	})
	t.Run("the model is loaded", func(t *testing.T) {
		h := newHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		loaded := h.readyWith(otherModel, "")
		if err := h.m.PrepareLoad(t.Context(), Want{Model: otherModel}); err != nil {
			t.Fatalf("PrepareLoad = %v, want nil", err)
		}
		same, err := h.m.Swap(t.Context(), Want{Model: otherModel}, "")
		if err != nil {
			t.Fatalf("Swap = %v, want nil", err)
		}
		if same.ID != loaded.ID {
			t.Errorf("Swap gave instance %s, want the loaded %s", same.ID, loaded.ID)
		}
	})
	t.Run("another recipe of the loaded model", func(t *testing.T) {
		h := newHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		loaded := h.readyWith(otherModel, "")
		h.saveRecipeFor(otherModel, "long", map[string]any{"speed": 5.0})
		want := Want{Model: otherModel, Recipe: "long"}
		if err := h.m.PrepareLoad(t.Context(), want); err != nil {
			t.Fatalf("PrepareLoad = %v, want nil", err)
		}
		swapped, err := h.m.Swap(t.Context(), want, loaded.ID)
		if err != nil {
			t.Fatalf("Swap = %v, want nil", err)
		}
		if swapped.ID == loaded.ID {
			t.Errorf("Swap gave the loaded instance %s, want a new one with the recipe", swapped.ID)
		}
	})
}

// TestAPersonLoadsAModelWithAKnownFailure: a load that a person starts in place
// of the loaded model is not checked for a known failure, with or without a
// recipe.
func TestAPersonLoadsAModelWithAKnownFailure(t *testing.T) {
	h := newHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
	old := h.readyDemo()
	queued, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Replace: old.ID})
	if err != nil {
		t.Fatalf("Start with replace = %v, want nil", err)
	}
	h.untilState(queued.ID, apitypes.InstanceReady)

	h.saveRecipeFor(demoModel, "long", map[string]any{"speed": 5.0})
	again, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Recipe: "long", Replace: queued.ID})
	if err != nil {
		t.Fatalf("Start with a recipe and replace = %v, want nil", err)
	}
	h.untilState(again.ID, apitypes.InstanceReady)
}

// TestThePinAndTheFitRefuseBeforeTheKnownFailure: a pinned model, and a model
// that will not fit, are refused for their own reasons, first.
func TestThePinAndTheFitRefuseBeforeTheKnownFailure(t *testing.T) {
	t.Run("the pin", func(t *testing.T) {
		h, _ := wontFitHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		h.setPolicy(0, demoModel)
		ready := h.readyDemo()
		wantCode(t, h.m.PrepareLoad(t.Context(), Want{Model: otherModel}), apitypes.CodeModelPinned)
		_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, ready.ID)
		wantCode(t, err, apitypes.CodeModelPinned)
	})
	t.Run("the fit", func(t *testing.T) {
		h, _ := wontFitHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		h.readyDemo()
		h.wantFit(apitypes.FitLabelWillNotFit)
		err := h.m.PrepareLoad(t.Context(), Want{Model: fitModelName})
		var refused *LoadError
		if !errors.As(err, &refused) || refused.Class != apitypes.CodeModelWontFit {
			t.Fatalf("PrepareLoad = %v, want the class model_wont_fit", err)
		}
	})
	t.Run("the known failure after the fit passes", func(t *testing.T) {
		// The fit has the label tight, so only the known failure refuses.
		h, need := wontFitHarness(t, knownFailureOn(apitypes.MachineMemoryDiscrete))
		need.Store(0)
		h.readyDemo()
		h.wantFit(apitypes.FitLabelTight)
		err := h.m.PrepareLoad(t.Context(), Want{Model: fitModelName})
		var refused *LoadError
		if !errors.As(err, &refused) || refused.Class != "model_known_failure" {
			t.Fatalf("PrepareLoad = %v, want the class model_known_failure", err)
		}
	})
}

// TestTheCatalogPackWithAKnownFailureIsRefusedOnItsKindOfMemory: a parsed
// catalog holds the failure of the pack. On discrete memory the load is
// refused, and on unified memory it passes.
func TestTheCatalogPackWithAKnownFailureIsRefusedOnItsKindOfMemory(t *testing.T) {
	cat, entry := failingPack(t)
	run := func(t *testing.T, kind apitypes.MachineMemoryKind) error {
		h, _ := mixedHarness(t, []ModelEntry{entry}, func(d *Deps) {
			d.KnownFailures = cat.KnownFailures
			d.Samples = nil
		}, linuxCardChange(kind))
		h.readyDemo()
		return h.m.PrepareLoad(t.Context(), Want{Model: entry.Ref.ID})
	}
	t.Run("discrete memory refuses", func(t *testing.T) {
		var refused *LoadError
		if err := run(t, apitypes.MachineMemoryDiscrete); !errors.As(err, &refused) || refused.Class != "model_known_failure" {
			t.Fatalf("PrepareLoad = %v, want the class model_known_failure", err)
		}
	})
	t.Run("unified memory passes", func(t *testing.T) {
		if err := run(t, apitypes.MachineMemoryUnified); err != nil {
			t.Fatalf("PrepareLoad = %v, want nil", err)
		}
	})
}
