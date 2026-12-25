package fleet

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/machine"
)

// knownFailuresInTheList returns the known failures that the model list of a
// fleet gives to each model, by the ID of the model. The fleet has the catalog
// of the build and one library pack that has the facts of a catalog variant.
func knownFailuresInTheList(t *testing.T, change func(*Deps)) map[string][]apitypes.CatalogKnownFailure {
	t.Helper()
	cat, err := catalog.Embedded(catalog.Names{
		RepoID:   func(string) bool { return true },
		FilePath: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	geom := fit.Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192}
	_, entry := basaltPackPair("library-mistral-5-nano", "MXFP4", 59214119810, 1048576, geom)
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
	const pack = "library-mistral-5-nano"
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
			failures := got[pack]
			if len(failures) != len(tt.want) {
				t.Fatalf("the pack has %d known failures, want %d: %+v", len(failures), len(tt.want), failures)
			}
			for i, f := range failures {
				if f.Code != tt.want[i] {
					t.Errorf("failure %d = %q, want %q", i, f.Code, tt.want[i])
				}
			}
			for id, failures := range got {
				if id != pack && len(failures) != 0 {
					t.Errorf("model %s has known failures %+v, want none", id, failures)
				}
			}
		})
	}
}
