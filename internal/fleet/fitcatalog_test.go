package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/machine"
)

// testVariant returns a catalog variant of the fit tests. Its facts are the
// facts of fitEntry: 4 GiB, 32 layers and 8 KV heads of 128 dimensions.
func testVariant(id string, eng engine.ID, format string, size int64) apitypes.CatalogVariant {
	return apitypes.CatalogVariant{
		ID: id, Format: format, Quant: "Q4_K_M", Engine: string(eng),
		Download: &apitypes.CatalogDownload{SizeBytes: size},
		Memory: &apitypes.CatalogMemory{
			ContextTokens: 32768, Layers: 32, KVLayers: 32, KVHeads: 8, KeyDim: 128, ValueDim: 128,
			Provenance: apitypes.CatalogProvenance{Source: "Example notes"},
		},
	}
}

// splitChange returns the change of the fit tests that sets the machine to a
// GPU share in GiB and a Windows RAM in MiB, as the profile of the machine gives.
func splitChange(shareGiB, windowsMiB int64) func(*Deps) {
	return func(d *Deps) {
		d.MachineKept = func() (machine.Profile, bool) {
			return machine.Profile{
				GPU:        &machine.GPU{Name: "Sample GPU", MemoryShareBytes: shareGiB << 30},
				Memory:     &machine.Memory{VisibleBytes: windowsMiB << 20},
				MemoryKind: apitypes.MachineMemoryUnified,
				Verdict:    machine.Verdict{Kind: machine.VerdictSpark, Reason: "A sample reason."},
			}, true
		}
	}
}

// splitSample returns a sample of the machine of splitChange with the given
// available RAM in GiB and commit limit in MiB. The commit charge is 35 GiB.
func splitSample(at time.Time, shareGiB, windowsMiB, availableGiB, limitMiB int64) apitypes.Vitals {
	s := fitSample(at, shareGiB*fitGiBTest)
	s.Memory.TotalBytes = ptrInt(windowsMiB << 20)
	s.Memory.AvailableBytes = ptrInt(availableGiB * fitGiBTest)
	s.Memory.CommitChargeBytes = ptrInt(35 * fitGiBTest)
	s.Memory.CommitLimitBytes = ptrInt(limitMiB << 20)
	return s
}

// basaltPackPair returns a catalog variant of a Basalt pack and the library model
// with the same facts. The sizes and geometry are the ones the test names.
func basaltPackPair(id, quant string, size, contextTokens int64, geom fit.Geometry) (apitypes.CatalogVariant, ModelEntry) {
	v := apitypes.CatalogVariant{
		ID: id, Format: "basalt_pack", Quant: quant, Engine: "basalt",
		Download: &apitypes.CatalogDownload{SizeBytes: size},
		Memory: &apitypes.CatalogMemory{
			ContextTokens: contextTokens, Layers: geom.Layers, KVLayers: geom.KVLayers, KVHeads: geom.KVHeads,
			KeyDim: geom.KeyDim, ValueDim: geom.ValueDim,
			Provenance: apitypes.CatalogProvenance{Source: "Example notes"},
		},
	}
	e := ModelEntry{
		Engine: engine.Basalt,
		Ref:    engine.ModelRef{ID: id, Name: id, Format: engine.FormatBasaltPack, ContextLength: int(contextTokens)},
		Title:  "Demo pack", SizeBytes: size,
		Fit: fit.Model{
			Format: string(engine.FormatBasaltPack), SizeBytes: size, OnDisk: true, Quant: quant,
			ContextTokens: contextTokens, Geometry: geom,
		},
	}
	return v, e
}

// checkOfficialLabels rates the official packs on the machine that the change
// and the sample give, checks the label of each pack in want, and returns the
// list that it rated.
func checkOfficialLabels(t *testing.T, change func(*Deps), sample func(at time.Time) apitypes.Vitals, want map[string]string) apitypes.FitListResponse {
	t.Helper()
	cat, err := catalog.Embedded(catalog.Names{
		RepoID:   func(string) bool { return true },
		FilePath: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	// The rules of the GPU-only weights, of the loaded size and of the measured
	// cache get the numbers of the catalog (D1749). A machine with its own memory takes the first; a machine whose
	// GPU shares its memory takes the second (D1294-2).
	withNumber := func(d *Deps) {
		change(d)
		d.GPUOnlyBytes = cat.GPUOnlyBytes
		d.LoadBytes = cat.LoadBytes
		d.CacheReads = cat.CacheReads
	}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt), withNumber)
	*samples = append(*samples, sample(h.clock.Now()))
	var variants []apitypes.CatalogVariant
	for _, family := range cat.Read(t.Context()).Families {
		variants = append(variants, family.Variants...)
	}
	list, err := h.m.FitCatalog(t.Context(), variants)
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	for id, label := range want {
		if got, reason := labelOf(t, list, id); got != label {
			t.Errorf("%s: label = %q (%q), want %s", id, got, reason, label)
		}
	}
	return list
}

// reasonOfEntry returns the reason that the list shows for a model, or "".
func reasonOfEntry(t *testing.T, list apitypes.FitListResponse, id string) string {
	t.Helper()
	for _, e := range list.Models {
		if e.Model != id {
			continue
		}
		if e.Reason == nil {
			return ""
		}
		return string(*e.Reason)
	}
	t.Fatalf("the list has no model %s", id)
	return ""
}

// noReasonOnTheWire checks that no entry of the list has a reason, and that the
// JSON of the list has no reason key, so an older page sees the list it had.
func noReasonOnTheWire(t *testing.T, list apitypes.FitListResponse) {
	t.Helper()
	for _, e := range list.Models {
		if e.Reason != nil {
			t.Errorf("%s has the reason %q, want none", e.Model, *e.Reason)
		}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("marshal the list: %v", err)
	}
	if strings.Contains(string(raw), `"reason"`) {
		t.Errorf("the JSON of the list has a reason key: %s", raw)
	}
}

// catalogFitCase is one case of the catalog tests: a variant and the library
// model with the same facts, the sample of the machine and the expected label.
type catalogFitCase struct {
	name    string
	engine  engine.ID
	variant apitypes.CatalogVariant
	// library is the same model as the library lists it: the same facts.
	library ModelEntry
	sample  func(at time.Time) apitypes.Vitals
	change  func(*Deps)
	want    string
}

// catalogFitCases returns the cases that the catalog tests share.
func catalogFitCases() []catalogFitCase {
	// The 96 GB split and the sample of the official packs. Its Windows RAM
	// gives the proposed RAM cap of every Basalt pack.
	split96 := func(d *Deps) {
		d.MachineKept = func() (machine.Profile, bool) {
			return machine.Profile{
				GPU:     &machine.GPU{Name: "Sample GPU", MemoryShareBytes: 96 << 30},
				Memory:  &machine.Memory{VisibleBytes: 31222 << 20},
				Verdict: machine.Verdict{Kind: machine.VerdictSpark, Reason: "A sample reason."},
			}, true
		}
	}
	split96Sample := func(at time.Time) apitypes.Vitals {
		s := fitSample(at, 96*fitGiBTest)
		s.Memory.TotalBytes = ptrInt(31222 << 20)
		s.Memory.AvailableBytes = ptrInt(12 * fitGiBTest)
		s.Memory.CommitChargeBytes = ptrInt(35 * fitGiBTest)
		s.Memory.CommitLimitBytes = ptrInt(129536 << 20)
		return s
	}
	// The Qwen4 pack at the 80 GB split has no cap, so the rule of the measured
	// tier applies. The Qwen3.8 pack is the size of the official catalog, and its
	// cap is the one of the recipe.
	qwen4V80, qwen4L80 := basaltPackPair("demo-qwen4-nvfp4-80", "NVFP4", 34384266513, 1048576,
		fit.Geometry{Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256})
	qwen38V, qwen38L := basaltPackPair("demo-qwen3.8-flash-next", "NVFP4-DQ6_K", 131681979197, 262144,
		fit.Geometry{Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256})
	gguf40V := testVariant("demo-gguf-40b", engine.LlamaCpp, "gguf", 40*fitGiBTest)
	gguf40L := fitEntry(engine.LlamaCpp, "demo-gguf-40b")
	gguf40L.Ref.Format = engine.FormatGGUF
	gguf40L.SizeBytes = 40 * fitGiBTest
	gguf40L.Fit.SizeBytes = 40 * fitGiBTest
	// The Mistral pack has a file larger than its GPU share, and a long context.
	// On a shared GPU its cache is the pool that the load takes (D1294).
	mistralV, mistralL := basaltPackPair("demo-mistral-5-nano", "MXFP4", 59214119810, 1048576,
		fit.Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192})
	return []catalogFitCase{
		{
			name:    "a Basalt pack with a long context on a shared GPU",
			engine:  engine.Basalt,
			variant: mistralV,
			library: mistralL,
			sample: func(at time.Time) apitypes.Vitals {
				return splitSample(at, 96, 31222, 12, 129536)
			},
			change: splitChange(96, 31222),
			want:   "fits",
		},
		{
			name:   "a Qwen4 pack on the 96 GB split, with the proposed RAM cap",
			engine: engine.Basalt,
			variant: apitypes.CatalogVariant{
				ID: "demo-qwen4-nvfp4", Format: "basalt_pack", Quant: "NVFP4", Engine: "basalt",
				Download: &apitypes.CatalogDownload{SizeBytes: 34384266513},
				Memory: &apitypes.CatalogMemory{
					ContextTokens: 1048576, Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256,
					Provenance: apitypes.CatalogProvenance{Source: "Example notes"},
				},
			},
			library: ModelEntry{
				Engine: engine.Basalt,
				Ref:    engine.ModelRef{ID: "demo-qwen4-nvfp4", Name: "demo-qwen4-nvfp4", Format: engine.FormatBasaltPack, ContextLength: 1048576},
				Title:  "Demo Qwen4", SizeBytes: 34384266513,
				Fit: fit.Model{
					Format: string(engine.FormatBasaltPack), SizeBytes: 34384266513, OnDisk: true, Quant: "NVFP4",
					ContextTokens: 1048576,
					Geometry:      fit.Geometry{Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
				},
			},
			sample: split96Sample,
			change: split96,
			want:   "fits",
		},
		{
			name:    "a Basalt pack that is tight on a 16 GiB share",
			engine:  engine.Basalt,
			variant: testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest),
			library: func() ModelEntry {
				e := fitEntry(engine.Basalt, fitModelName)
				e.Ref.Format = engine.FormatBasaltPack
				e.Fit.Format = string(engine.FormatBasaltPack)
				return e
			}(),
			sample: func(at time.Time) apitypes.Vitals { return fitSample(at, 16*fitGiBTest) },
			want:   "tight",
		},
		{
			name:   "a vLLM checkpoint larger than the share",
			engine: engine.VLLM,
			variant: func() apitypes.CatalogVariant {
				v := testVariant("demo-checkpoint-100b", engine.VLLM, "safetensors", 100*fitGiBTest)
				v.Quant = ""
				v.Download.Choice = "checkpoint"
				return v
			}(),
			library: func() ModelEntry {
				e := fitEntry(engine.VLLM, "demo-checkpoint-100b")
				e.Ref.Format = engine.FormatSafetensors
				e.Fit.Format = string(engine.FormatSafetensors)
				e.Fit.Quant = ""
				e.SizeBytes = 100 * fitGiBTest
				e.Fit.SizeBytes = 100 * fitGiBTest
				return e
			}(),
			sample: func(at time.Time) apitypes.Vitals { return fitSample(at, 16*fitGiBTest) },
			want:   "will_not_fit",
		},
		{
			name:    "a Basalt pack with no cap at the 80 GB split",
			engine:  engine.Basalt,
			variant: qwen4V80,
			library: qwen4L80,
			sample:  func(at time.Time) apitypes.Vitals { return splitSample(at, 80, 47606, 26, 145910) },
			change:  splitChange(80, 47606),
			want:    "fits",
		},
		{
			name:    "a GGUF larger than the share",
			engine:  engine.LlamaCpp,
			variant: gguf40V,
			library: gguf40L,
			sample:  func(at time.Time) apitypes.Vitals { return fitSample(at, 16*fitGiBTest) },
			want:    "streams_from_disk",
		},
		{
			name:    "a GGUF on a Linux machine with a 16 GiB card",
			engine:  engine.LlamaCpp,
			variant: testVariant("demo-gguf-4b-linux", engine.LlamaCpp, "gguf", 4*fitGiBTest),
			library: fitEntry(engine.LlamaCpp, "demo-gguf-4b-linux"),
			sample: func(at time.Time) apitypes.Vitals {
				// Linux enforces no commit limit, so the commit numbers are not read.
				s := fitSample(at, 16*fitGiBTest)
				s.Memory.System = apitypes.MemorySystemLinux
				s.Memory.CommitChargeBytes = nil
				s.Memory.CommitLimitBytes = nil
				return s
			},
			want: "fits",
		},
		{
			name:    "a Basalt pack over the commit limit",
			engine:  engine.Basalt,
			variant: qwen38V,
			library: qwen38L,
			sample:  func(at time.Time) apitypes.Vitals { return splitSample(at, 96, 31222, 12, 65536) },
			change:  splitChange(96, 31222),
			want:    "will_not_fit",
		},
	}
}

// catalogCaseHarness builds the fleet of one case of catalogFitCases. It holds
// the library model of the case and the sample of the case.
func catalogCaseHarness(t *testing.T, tt catalogFitCase) *harness {
	t.Helper()
	var changes []func(*Deps)
	if tt.change != nil {
		changes = append(changes, tt.change)
	}
	h, samples := fitHarness(t, []engine.ID{tt.engine}, []ModelEntry{tt.library}, keptCopy(t, tt.engine), changes...)
	*samples = append(*samples, tt.sample(h.clock.Now()))
	return h
}

// TestFitCatalogAgreesWithTheLibrary checks that a variant gets the label that
// the same model gets in the library, once its files are on the disk.
func TestFitCatalogAgreesWithTheLibrary(t *testing.T) {
	for _, tt := range catalogFitCases() {
		t.Run(tt.name, func(t *testing.T) {
			h := catalogCaseHarness(t, tt)
			fromCatalog, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{tt.variant})
			if err != nil {
				t.Fatalf("FitCatalog: %v", err)
			}
			got, reason := labelOf(t, fromCatalog, tt.variant.ID)
			want, libraryReason := labelOf(t, listOf(t, h), tt.library.Ref.ID)
			if got != tt.want || want != tt.want {
				t.Errorf("catalog label = %q (%q), library label = %q (%q), want %s", got, reason, want, libraryReason, tt.want)
			}
			if got != want || reason != libraryReason {
				t.Errorf("catalog label = %q (%q), library label = %q (%q), want the same", got, reason, want, libraryReason)
			}
		})
	}
}

// TestFitCatalogModelAgreesWithTheList checks that the verdict of one variant
// has the label of the list and the numbers of the library model, with the
// variant ID in Model.
func TestFitCatalogModelAgreesWithTheList(t *testing.T) {
	for _, tt := range catalogFitCases() {
		t.Run(tt.name, func(t *testing.T) {
			h := catalogCaseHarness(t, tt)
			list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{tt.variant})
			if err != nil {
				t.Fatalf("FitCatalog: %v", err)
			}
			listLabel, _ := labelOf(t, list, tt.variant.ID)
			answer, err := h.m.FitCatalogModel(t.Context(), tt.variant)
			if err != nil {
				t.Fatalf("FitCatalogModel: %v", err)
			}
			if answer.Model != tt.variant.ID {
				t.Errorf("model = %q, want the variant ID %q", answer.Model, tt.variant.ID)
			}
			gotLabel := ""
			if answer.Verdict != nil {
				gotLabel = string(answer.Verdict.Label)
			}
			if gotLabel != listLabel || gotLabel != tt.want {
				t.Errorf("label = %q, the list gives %q, want %s", gotLabel, listLabel, tt.want)
			}
			fromLibrary, err := h.m.Fit(t.Context(), tt.library.Ref.ID, nil)
			if err != nil {
				t.Fatalf("Fit: %v", err)
			}
			fromLibrary.Model = tt.variant.ID
			if !reflect.DeepEqual(answer, fromLibrary) {
				t.Errorf("answer = %+v, the library model gives %+v, want the same apart from Model", answer, fromLibrary)
			}
		})
	}
}

// TestFitCatalogModelSaysWhyThereIsNoVerdict checks the reasons that give an
// answer with no verdict, and that the answer then has a reason.
func TestFitCatalogModelSaysWhyThereIsNoVerdict(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	tests := []struct {
		name   string
		setup  func(h *harness, samples *[]apitypes.Vitals)
		reason apitypes.FitUnavailable
	}{
		{"no sample", func(h *harness, samples *[]apitypes.Vitals) {}, apitypes.FitUnavailableMachineSettling},
		{"a ready instance with no kept reading", func(h *harness, samples *[]apitypes.Vitals) {
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
			h.addInstance("i-adopted", apitypes.InstanceReady, nil)
		}, apitypes.FitUnavailableNoIdleReading},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt))
			tt.setup(h, samples)
			answer, err := h.m.FitCatalogModel(t.Context(), variant)
			if err != nil {
				t.Fatalf("FitCatalogModel: %v", err)
			}
			if answer.Verdict != nil || answer.Unavailable == nil || *answer.Unavailable != tt.reason {
				t.Errorf("verdict = %v, unavailable = %v, want no verdict and %s", answer.Verdict, answer.Unavailable, tt.reason)
			}
		})
	}
	// An engine whose search finds no copy gives engine_not_checked.
	h, _ := fitHarness(t, []engine.ID{engine.Basalt}, nil, noCopyInstalls{err: fmt.Errorf("search: %w", ErrNotInstalled)})
	answer, err := h.m.FitCatalogModel(t.Context(), variant)
	if err != nil {
		t.Fatalf("FitCatalogModel: %v", err)
	}
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailableEngineNotChecked {
		t.Errorf("unavailable = %v, want engine_not_checked", answer.Unavailable)
	}
}

// TestFitCatalogModelNeedsFacts checks that a variant with no download source
// or no memory facts is an error, and that no search runs for it.
func TestFitCatalogModelNeedsFacts(t *testing.T) {
	noSource := testVariant("demo-no-source", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	noSource.Download = nil
	noFacts := testVariant("demo-no-facts", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	noFacts.Memory = nil
	installs := &countingInstalls{}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	for _, v := range []apitypes.CatalogVariant{noSource, noFacts} {
		if _, err := h.m.FitCatalogModel(t.Context(), v); err == nil {
			t.Errorf("%s: FitCatalogModel gave no error", v.ID)
		}
	}
	if n := installs.searches.Load(); n != 0 {
		t.Errorf("searches = %d, want none for a variant with no facts", n)
	}
}

// countingInstalls answers every search with ErrNotInstalled and counts them.
// It keeps no copy.
type countingInstalls struct {
	searches atomic.Int64
}

func (s *countingInstalls) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.searches.Add(1)
	return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("search: %w", ErrNotInstalled)
}

func (s *countingInstalls) Kept(engine.ID) (Install, bool) { return Install{}, false }

// TestFitCatalogKeepsASearchThatFoundNothing checks that a search that finds no
// copy stands for copyMissHold, and that a later search runs after it.
func TestFitCatalogKeepsASearchThatFoundNothing(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	installs := &countingInstalls{}
	h, _ := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	list := func() {
		t.Helper()
		if _, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant}); err != nil {
			t.Fatalf("FitCatalog: %v", err)
		}
	}
	list()
	list()
	if n := installs.searches.Load(); n != 1 {
		t.Fatalf("searches after two calls = %d, want 1", n)
	}
	h.clock.moveTo(h.clock.Now().Add(copyMissHold), false)
	list()
	if n := installs.searches.Load(); n != 2 {
		t.Errorf("searches after %s = %d, want 2", copyMissHold, n)
	}

	// A miss that lies in the future is a clock that stepped back. It does not
	// stand, so the search runs again.
	h.m.copySearch.mu.Lock()
	h.m.copySearch.missed[engine.Basalt] = h.clock.Now().Add(time.Hour)
	h.m.copySearch.mu.Unlock()
	list()
	if n := installs.searches.Load(); n != 3 {
		t.Errorf("searches with a miss in the future = %d, want 3", n)
	}

	// FitCatalog then FitCatalogModel share the miss: one search.
	h, _ = fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	before := installs.searches.Load()
	if _, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant}); err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if _, err := h.m.FitCatalogModel(t.Context(), variant); err != nil {
		t.Fatalf("FitCatalogModel: %v", err)
	}
	if n := installs.searches.Load() - before; n != 1 {
		t.Errorf("searches for FitCatalog then FitCatalogModel = %d, want 1", n)
	}
}

// TestFitCatalogDoesNotKeepAnotherError checks that a search that fails with an
// error other than ErrNotInstalled is not kept, so the next call searches again.
func TestFitCatalogDoesNotKeepAnotherError(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	installs := &failingSearch{err: errors.New("search failed")}
	h, _ := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	for range 2 {
		if _, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant}); err != nil {
			t.Fatalf("FitCatalog: %v", err)
		}
	}
	if n := installs.searches.Load(); n != 2 {
		t.Errorf("searches = %d, want 2", n)
	}
}

// failingSearch answers every search with err and keeps no copy.
type failingSearch struct {
	err      error
	searches atomic.Int64
}

func (s *failingSearch) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.searches.Add(1)
	return engine.Installation{}, engine.Capabilities{}, s.err
}

func (s *failingSearch) Kept(engine.ID) (Install, bool) { return Install{}, false }

// blockingSearch holds every search until release is closed. Its search ignores
// its context, as an installs that waits for a lock may do.
type blockingSearch struct {
	entered  chan struct{}
	release  chan struct{}
	searches atomic.Int64
	// found says the search finds a copy. The copy is then kept after the search.
	found bool
	keep  atomic.Bool
}

func (s *blockingSearch) Installation(_ context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.searches.Add(1)
	s.entered <- struct{}{}
	<-s.release
	if s.found {
		s.keep.Store(true)
		return engine.Installation{Engine: id}, engine.NewCapabilities(nil, nil, nil), nil
	}
	return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("search: %w", ErrNotInstalled)
}

func (s *blockingSearch) Kept(id engine.ID) (Install, bool) {
	if !s.keep.Load() {
		return Install{}, false
	}
	return Install{Installation: engine.Installation{Engine: id}, Capabilities: engine.NewCapabilities(nil, nil, nil)}, true
}

// TestFitCatalogWaiterGetsTheAnswerOfTheSearch checks that two live requests on
// one blocked search both succeed, and that the search runs once. It runs for a
// search that finds a copy and for one that finds none. The order of the two
// requests is not fixed: a request that starts after the release finds the
// copy or the miss, and gives the same answer.
func TestFitCatalogWaiterGetsTheAnswerOfTheSearch(t *testing.T) {
	variants := []apitypes.CatalogVariant{testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)}
	for _, found := range []bool{true, false} {
		t.Run(fmt.Sprintf("found=%v", found), func(t *testing.T) {
			installs := &blockingSearch{entered: make(chan struct{}, 4), release: make(chan struct{}), found: found}
			h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
			results := make(chan error, 2)
			start := func() {
				go func() {
					_, err := h.m.FitCatalog(t.Context(), variants)
					results <- err
				}()
			}
			start()
			<-installs.entered
			start()
			close(installs.release)
			for range 2 {
				if err := <-results; err != nil {
					t.Errorf("FitCatalog: %v", err)
				}
			}
			if n := installs.searches.Load(); n != 1 {
				t.Errorf("searches = %d, want 1", n)
			}
		})
	}
}

// lateKept is a blockingSearch whose next call of Kept, once hold is set,
// reads the kept copy and then returns only when the test closes resume.
type lateKept struct {
	*blockingSearch
	hold   atomic.Bool
	read   chan struct{}
	resume chan struct{}
}

func (s *lateKept) Kept(id engine.ID) (Install, bool) {
	in, ok := s.blockingSearch.Kept(id)
	if s.hold.CompareAndSwap(true, false) {
		close(s.read)
		<-s.resume
	}
	return in, ok
}

// TestFitCatalogUsesACopyKeptAfterItsFirstLook checks a request that reads no
// kept copy, and goes on only after the search of another request has kept one.
// It takes that copy and calls no second search.
func TestFitCatalogUsesACopyKeptAfterItsFirstLook(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	installs := &lateKept{
		blockingSearch: &blockingSearch{entered: make(chan struct{}, 4), release: make(chan struct{}), found: true},
		read:           make(chan struct{}),
		resume:         make(chan struct{}),
	}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	type result struct {
		list apitypes.FitListResponse
		err  error
	}
	ask := func() chan result {
		out := make(chan result, 1)
		go func() {
			list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
			out <- result{list, err}
		}()
		return out
	}
	first := ask()
	<-installs.entered
	installs.hold.Store(true)
	second := ask()
	<-installs.read
	close(installs.release)
	firstResult := <-first
	close(installs.resume)
	for i, got := range []result{firstResult, <-second} {
		if got.err != nil {
			t.Fatalf("request %d: %v", i+1, got.err)
		}
		if label, reason := labelOf(t, got.list, variant.ID); label == "" {
			t.Errorf("request %d has no label (%q), want one", i+1, reason)
		}
	}
	if n := installs.searches.Load(); n != 1 {
		t.Errorf("searches = %d, want 1", n)
	}
}

// panickingSearch panics in every search and keeps no copy.
type panickingSearch struct {
	searches atomic.Int64
}

func (s *panickingSearch) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.searches.Add(1)
	panic("a fault with a value that must not reach the log")
}

func (s *panickingSearch) Kept(engine.ID) (Install, bool) { return Install{}, false }

// TestFitCatalogSearchThatPanicsIsContained checks that a panic in the search
// does not reach the caller, clears the running search, keeps no miss, and
// logs the engine and the fault type without the value.
func TestFitCatalogSearchThatPanicsIsContained(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	installs := &panickingSearch{}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	variants := []apitypes.CatalogVariant{variant}
	for range 2 {
		list, err := h.m.FitCatalog(t.Context(), variants)
		if err != nil {
			t.Fatalf("FitCatalog: %v", err)
		}
		if label, reason := labelOf(t, list, variant.ID); label != "" || reason != "engine_not_checked" {
			t.Errorf("label = %q (%q), want engine_not_checked", label, reason)
		}
	}
	// Each call searched, so the panic cleared the running search both times.
	if n := installs.searches.Load(); n != 2 {
		t.Errorf("searches = %d, want 2: a panic must clear the running search", n)
	}
	h.m.copySearch.mu.Lock()
	_, kept := h.m.copySearch.missed[engine.Basalt]
	h.m.copySearch.mu.Unlock()
	if kept {
		t.Error("a panic kept a miss")
	}
	logged := h.logs.String()
	if !strings.Contains(logged, "engine="+string(engine.Basalt)) || !strings.Contains(logged, "fault=string") {
		t.Errorf("log = %q, want the engine and the fault type", logged)
	}
	if strings.Contains(logged, "must not reach the log") {
		t.Errorf("log = %q holds the value of the fault", logged)
	}
}

// TestFitCatalogWaitStopsWithItsContext checks that a request that waits for a
// running search stops with its own context, and that the search runs once.
func TestFitCatalogWaitStopsWithItsContext(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	installs := &blockingSearch{entered: make(chan struct{}, 4), release: make(chan struct{})}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	variants := []apitypes.CatalogVariant{variant}

	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()
	first := make(chan error, 1)
	go func() {
		_, err := h.m.FitCatalog(ctx1, variants)
		first <- err
	}()
	<-installs.entered

	ctx2, cancel2 := context.WithCancel(t.Context())
	second := make(chan error, 1)
	go func() {
		_, err := h.m.FitCatalog(ctx2, variants)
		second <- err
	}()
	cancel2()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting request: err = %v, want context.Canceled", err)
	}
	select {
	case err := <-first:
		t.Fatalf("the running request returned while its search runs: %v", err)
	default:
	}

	cancel1()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("running request: err = %v, want context.Canceled", err)
	}
	close(installs.release)

	// The cancelled search kept no miss, so a new request searches again. It
	// waits for the running search first, and only one runs at a time.
	if _, err := h.m.FitCatalog(t.Context(), variants); err != nil {
		t.Fatalf("FitCatalog after the release: %v", err)
	}
	if n := installs.searches.Load(); n != 2 {
		t.Errorf("searches = %d, want 2: the cancelled one and the new one", n)
	}
}

// TestFitCatalogLeavesOutAVariantWithoutFacts checks that a variant with no
// download or no memory facts gets no entry, and that the order is kept.
func TestFitCatalogLeavesOutAVariantWithoutFacts(t *testing.T) {
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	noSource := testVariant("demo-no-source", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	noSource.Download = nil
	noFacts := testVariant("demo-no-facts", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	noFacts.Memory = nil
	first := testVariant("demo-first", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	second := testVariant("demo-second", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{second, noSource, noFacts, first})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if len(list.Models) != 2 || list.Models[0].Model != "demo-second" || list.Models[1].Model != "demo-first" {
		t.Errorf("models = %+v, want demo-second and demo-first in that order", list.Models)
	}
	empty, err := h.m.FitCatalog(t.Context(), nil)
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if empty.Models == nil || len(empty.Models) != 0 {
		t.Errorf("models = %#v, want an empty list that is not nil", empty.Models)
	}
}

// TestFitCatalogRatesAModelLargerThanTheShare checks that a checkpoint larger
// than the GPU share and the RAM reads will not fit.
func TestFitCatalogRatesAModelLargerThanTheShare(t *testing.T) {
	h, samples := fitHarness(t, []engine.ID{engine.VLLM}, nil, keptCopy(t, engine.VLLM))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	variant := testVariant("demo-checkpoint-100b", engine.VLLM, "safetensors", 100*fitGiBTest)
	variant.Quant = ""
	variant.Download.Choice = "checkpoint"
	list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if label, reason := labelOf(t, list, variant.ID); label != "will_not_fit" {
		t.Errorf("label = %q (%q), want will_not_fit", label, reason)
	}
}

// TestFitCatalogSaysWhyThereIsNoLabel checks the reasons that give no label.
func TestFitCatalogSaysWhyThereIsNoLabel(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	tests := []struct {
		name   string
		setup  func(h *harness, samples *[]apitypes.Vitals)
		reason string
	}{
		{"no sample", func(h *harness, samples *[]apitypes.Vitals) {}, "machine_settling"},
		{"a ready instance with no kept reading", func(h *harness, samples *[]apitypes.Vitals) {
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
			h.addInstance("i-adopted", apitypes.InstanceReady, nil)
		}, "no_idle_reading"},
		{"an instance that ended 1 s ago", func(h *harness, samples *[]apitypes.Vitals) {
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
			ended := h.clock.Now().Add(-time.Second)
			h.addInstance("i-ended", apitypes.InstanceStopped, &ended)
		}, "machine_settling"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt))
			tt.setup(h, samples)
			list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
			if err != nil {
				t.Fatalf("FitCatalog: %v", err)
			}
			if label, reason := labelOf(t, list, variant.ID); label != "" || reason != tt.reason {
				t.Errorf("label = %q (%q), want %s", label, reason, tt.reason)
			}
		})
	}
}

// searchInstalls holds no kept copy. Its search returns one copy and counts the
// searches.
type searchInstalls struct {
	searches int
}

func (s *searchInstalls) Installation(_ context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.searches++
	return engine.Installation{Engine: id}, engine.NewCapabilities(nil, nil, nil), nil
}

func (s *searchInstalls) Kept(engine.ID) (Install, bool) { return Install{}, false }

// TestFitCatalogFindsACopyThatIsNotKept checks that one search serves every
// variant of an engine, and that the labels then come.
func TestFitCatalogFindsACopyThatIsNotKept(t *testing.T) {
	installs := &searchInstalls{}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	first := testVariant("demo-first", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	second := testVariant("demo-second", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{first, second})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if installs.searches != 1 {
		t.Errorf("searches = %d, want 1", installs.searches)
	}
	for _, id := range []string{"demo-first", "demo-second"} {
		if label, reason := labelOf(t, list, id); label == "" {
			t.Errorf("%s: no label (%q)", id, reason)
		}
	}
}

// noCopyInstalls answers every search with the given error and keeps no copy.
type noCopyInstalls struct {
	err error
}

func (s noCopyInstalls) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	return engine.Installation{}, engine.Capabilities{}, s.err
}

func (s noCopyInstalls) Kept(engine.ID) (Install, bool) { return Install{}, false }

// TestFitCatalogWithoutACopy checks that an engine with no copy gives
// engine_not_checked and no error, and that a cancelled search gives an error.
func TestFitCatalogWithoutACopy(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil,
		noCopyInstalls{err: fmt.Errorf("search: %w", ErrNotInstalled)})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if label, reason := labelOf(t, list, variant.ID); label != "" || reason != "engine_not_checked" {
		t.Errorf("label = %q (%q), want engine_not_checked", label, reason)
	}

	h, samples = fitHarness(t, []engine.ID{engine.Basalt}, nil, noCopyInstalls{err: errors.New("search failed")})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.m.FitCatalog(ctx, []apitypes.CatalogVariant{variant}); err == nil {
		t.Error("FitCatalog with a cancelled context gave no error")
	}
}

// TestFitCatalogIgnoresTheDisk checks that the free space of the disks does not
// change the label. The caller compares the size with the models disk.
func TestFitCatalogIgnoresTheDisk(t *testing.T) {
	variant := testVariant("demo-tarragon-7b-q4", engine.Basalt, "basalt_pack", 4*fitGiBTest)
	label := func(freeBytes int64) string {
		h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt))
		sample := fitSample(h.clock.Now(), 16*fitGiBTest)
		for i := range sample.Disks {
			sample.Disks[i].FreeBytes = ptrInt(freeBytes)
		}
		*samples = append(*samples, sample)
		list, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
		if err != nil {
			t.Fatalf("FitCatalog: %v", err)
		}
		got, reason := labelOf(t, list, variant.ID)
		if got == "" {
			t.Fatalf("no label: %s", reason)
		}
		return got
	}
	if small, large := label(1*fitGiBTest), label(400*fitGiBTest); small != large {
		t.Errorf("label with 1 GiB free = %q, with 400 GiB free = %q, want the same", small, large)
	}
}

// TestFitCatalogRatesTheOfficialPacks checks the labels of the official packs
// on a 96 GiB GPU share. The expected labels are worked out by hand.
func TestFitCatalogRatesTheOfficialPacks(t *testing.T) {
	list := checkOfficialLabels(t, splitChange(96, 31222), func(at time.Time) apitypes.Vitals {
		return splitSample(at, 96, 31222, 12, 129536)
	}, map[string]string{
		"qwen4-35b-a3b-nvfp4":            "fits",
		"qwen4-35b-a3b-mxfp8":            "fits",
		"muse-glimmer-1.5-nvfp4":         "fits",
		"qwen3.8-flash-next-nvfp4-dq6-k": "fits",
		"mistral-5-nano-mxfp4":           "fits",
	})
	noReasonOnTheWire(t, list)
}

// TestFitCatalogRatesTheOfficialPacksAtThe80GBSplit checks the labels of the
// official packs on an 80 GiB GPU share, with 47,606 MiB of Windows RAM. The
// packs that fit the share have no cap, so the measured tier of FN-46 applies to
// them. The expected labels are worked out by hand.
func TestFitCatalogRatesTheOfficialPacksAtThe80GBSplit(t *testing.T) {
	list := checkOfficialLabels(t, splitChange(80, 47606), func(at time.Time) apitypes.Vitals {
		return splitSample(at, 80, 47606, 26, 145910)
	}, map[string]string{
		"muse-glimmer-1.5-nvfp4":         "fits",
		"qwen4-35b-a3b-nvfp4":            "fits",
		"qwen4-35b-a3b-mxfp8":            "fits",
		"mistral-5-nano-mxfp4":           "fits",
		"qwen3.8-flash-next-nvfp4-dq6-k": "fits",
	})
	noReasonOnTheWire(t, list)
}

// linuxCardChange returns the change of a Linux machine with a 16 GiB card. The
// kept profile has the kind of memory that is given.
func linuxCardChange(kind apitypes.MachineMemoryKind) func(*Deps) {
	return func(d *Deps) {
		d.MachineKept = func() (machine.Profile, bool) {
			return machine.Profile{
				GPU:        &machine.GPU{Name: "Sample GPU", MemoryShareBytes: 16303 << 20},
				Memory:     &machine.Memory{VisibleBytes: 32000 << 20},
				MemoryKind: kind,
			}, true
		}
	}
}

// linuxCardSample returns a sample of the machine of linuxCardChange on Linux:
// a 16,303 MiB card, 32,000 MiB of RAM and 24,000 MiB free. Linux enforces no
// commit limit, so the limit is nil.
func linuxCardSample(at time.Time) apitypes.Vitals {
	s := fitSample(at, 16303<<20)
	s.Memory.System = apitypes.MemorySystemLinux
	s.Memory.TotalBytes = ptrInt(32000 << 20)
	s.Memory.AvailableBytes = ptrInt(24000 << 20)
	s.Memory.CommitLimitBytes = nil
	return s
}

// TestFitCatalogRatesTheOfficialPacksOnA16GBGPU checks that the rule marks
// Muse Glimmer as will not fit on a 16 GiB card with its own memory. The other
// packs have no number, so they keep their label, which is tight on Linux.
func TestFitCatalogRatesTheOfficialPacksOnA16GBGPU(t *testing.T) {
	list := checkOfficialLabels(t, linuxCardChange(apitypes.MachineMemoryDiscrete), linuxCardSample, map[string]string{
		"muse-glimmer-1.5-nvfp4":         "will_not_fit",
		"qwen4-35b-a3b-nvfp4":            "tight",
		"qwen4-35b-a3b-mxfp8":            "tight",
		"qwen3.8-flash-next-nvfp4-dq6-k": "tight",
		"mistral-5-nano-mxfp4":           "tight",
	})
	// The sample has 15.9 GiB of GPU memory and 23.4 GiB free: 39.3 GiB together.
	for id, want := range map[string]string{
		"qwen4-35b-a3b-mxfp8":            "weights_exceed_memory",
		"qwen3.8-flash-next-nvfp4-dq6-k": "weights_exceed_memory",
		"mistral-5-nano-mxfp4":           "weights_exceed_memory",
		"qwen4-35b-a3b-nvfp4":            "",
		"muse-glimmer-1.5-nvfp4":         "",
	} {
		if got := reasonOfEntry(t, list, id); got != want {
			t.Errorf("%s: reason = %q, want %q", id, got, want)
		}
	}
}

// TestFitCatalogKeepsTheLabelForAnUnknownMemoryKind checks that the rule does
// not run when the kind of memory is unknown, or when no profile is kept. Every
// pack then keeps the label of today.
func TestFitCatalogKeepsTheLabelForAnUnknownMemoryKind(t *testing.T) {
	want := map[string]string{
		"muse-glimmer-1.5-nvfp4":         "tight",
		"qwen4-35b-a3b-nvfp4":            "tight",
		"qwen4-35b-a3b-mxfp8":            "tight",
		"qwen3.8-flash-next-nvfp4-dq6-k": "tight",
		"mistral-5-nano-mxfp4":           "tight",
	}
	t.Run("unknown kind", func(t *testing.T) {
		noReasonOnTheWire(t, checkOfficialLabels(t, linuxCardChange(apitypes.MachineMemoryUnknown), linuxCardSample, want))
	})
	t.Run("no kept profile", func(t *testing.T) {
		noProfile := func(d *Deps) {
			d.MachineKept = func() (machine.Profile, bool) { return machine.Profile{}, false }
		}
		noReasonOnTheWire(t, checkOfficialLabels(t, noProfile, linuxCardSample, want))
	})
}

// TestLibraryAndCatalogAgreeOnGPUOnlyWeights checks that a library model with the
// facts of Muse Glimmer gets the label of the catalog variant, before and after
// its download.
func TestLibraryAndCatalogAgreeOnGPUOnlyWeights(t *testing.T) {
	cat, err := catalog.Embedded(catalog.Names{
		RepoID:   func(string) bool { return true },
		FilePath: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	var muse apitypes.CatalogVariant
	for _, family := range cat.Read(t.Context()).Families {
		for _, v := range family.Variants {
			if v.ID == "muse-glimmer-1.5-nvfp4" {
				muse = v
			}
		}
	}
	if muse.ID == "" {
		t.Fatal("the catalog has no Muse Glimmer variant")
	}
	geom := fit.Geometry{Layers: 52, KVLayers: 52, KVHeads: 2, KeyDim: 128, ValueDim: 128}
	_, entry := basaltPackPair("library-muse-glimmer", "NVFP4", 19307681408, 1048576, geom)

	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt),
		linuxCardChange(apitypes.MachineMemoryDiscrete), func(d *Deps) { d.GPUOnlyBytes = cat.GPUOnlyBytes })
	*samples = append(*samples, linuxCardSample(h.clock.Now()))
	list, err := h.m.FitList(t.Context())
	if err != nil {
		t.Fatalf("FitList: %v", err)
	}
	if got, reason := labelOf(t, list, entry.Ref.ID); got != "will_not_fit" {
		t.Errorf("library model: label = %q (%q), want will_not_fit", got, reason)
	}
	catalogList, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{muse})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	if got, reason := labelOf(t, catalogList, muse.ID); got != "will_not_fit" {
		t.Errorf("catalog variant: label = %q (%q), want will_not_fit", got, reason)
	}
}

// TestGPUOnlyPackReplacementIsRefused checks that a swap to a pack whose weights
// are larger than the GPU memory is refused with model_wont_fit, before any
// wait, and that the loaded model stays ready (D1459).
func TestGPUOnlyPackReplacementIsRefused(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 19307681408
	entry.Fit.SizeBytes = 19307681408
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 52, KVLayers: 52, KVHeads: 2, KeyDim: 128, ValueDim: 128}
	rig := newRigCounts()
	h, samples := mixedHarness(t, []ModelEntry{entry}, func(d *Deps) {
		d.InFlight = func(string) int { return 0 }
		d.Hold = func(id string) func() {
			rig.mu.Lock()
			rig.holds = append(rig.holds, id)
			rig.held[id]++
			rig.mu.Unlock()
			return func() {}
		}
		d.GPUOnlyBytes = func(fit.Model) int64 { return 17541002328 }
		d.MachineKept = func() (machine.Profile, bool) {
			return machine.Profile{MemoryKind: apitypes.MachineMemoryDiscrete}, true
		}
	})
	*samples = append(*samples, linuxCardSample(h.clock.Now()))
	old := h.readyDemo()

	_, err := h.m.Start(t.Context(), StartRequest{Model: fitModelName, Replace: old.ID})
	wantCode(t, err, apitypes.CodeModelWontFit)
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the running instance is %s after the refusal, want ready", got.State)
	}
	if len(rig.holds) != 0 {
		t.Fatalf("holds = %v, want none: the refusal came before the wait", rig.holds)
	}
}

// largePackSize is the file size of the Basalt pack of 122.6 GiB, and
// largePackGeometry is its geometry. The pack is larger than a 16 GiB card and
// 24 GiB of free RAM together (D1517-3).
const largePackSize int64 = 131681979197

func largePackGeometry() fit.Geometry {
	return fit.Geometry{Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256}
}

// checkLargePackLabel checks that the list gives the large pack the label tight,
// the reason weights_exceed_memory and the basis that is given.
func checkLargePackLabel(t *testing.T, list apitypes.FitListResponse, id string, basis apitypes.FitBasis) {
	t.Helper()
	if label, reason := labelOf(t, list, id); label != "tight" {
		t.Errorf("%s: label = %q (%q), want tight", id, label, reason)
	}
	if got := reasonOfEntry(t, list, id); got != "weights_exceed_memory" {
		t.Errorf("%s: reason = %q, want weights_exceed_memory", id, got)
	}
	if list.Basis == nil || *list.Basis != basis {
		t.Errorf("basis = %v, want %s", list.Basis, basis)
	}
}

// TestLibraryAndCatalogAgreeOnTheReason checks that a library pack and the catalog
// variant with the same facts get the label and the reason of the same rule, and
// that the single-model route says what to expect.
func TestLibraryAndCatalogAgreeOnTheReason(t *testing.T) {
	variant, entry := basaltPackPair("large-pack", "NVFP4", largePackSize, 32768, largePackGeometry())
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt),
		linuxCardChange(apitypes.MachineMemoryDiscrete))
	*samples = append(*samples, linuxCardSample(h.clock.Now()))

	checkLargePackLabel(t, listOf(t, h), entry.Ref.ID, apitypes.FitBasisCurrent)
	catalogList, err := h.m.FitCatalog(t.Context(), []apitypes.CatalogVariant{variant})
	if err != nil {
		t.Fatalf("FitCatalog: %v", err)
	}
	checkLargePackLabel(t, catalogList, variant.ID, apitypes.FitBasisCurrent)

	answer, err := h.m.Fit(t.Context(), entry.Ref.ID, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Shown == nil || answer.Shown.NextStep == nil || *answer.Shown.NextStep != apitypes.FitNextStepExpectSlowReplies {
		t.Errorf("the single-model route shows %+v, want expect_slow_replies", answer.Shown)
	}
	if answer.Shown != nil && (answer.Shown.Reason == nil || *answer.Shown.Reason != apitypes.FitReasonWeightsExceedMemory) {
		t.Errorf("the single-model route shows the reason %v, want weights_exceed_memory", answer.Shown.Reason)
	}
}

// TestALibraryPackHasALabelWhileAnotherModelIsLoaded checks that a library pack
// keeps its label while another model runs, and after a restart of the daemon
// with that model still running.
func TestALibraryPackHasALabelWhileAnotherModelIsLoaded(t *testing.T) {
	_, entry := basaltPackPair("library-large-pack", "NVFP4", largePackSize, 32768, largePackGeometry())
	change, samples := mixedChange(t, []ModelEntry{entry}, linuxCardChange(apitypes.MachineMemoryDiscrete))
	h := newHarness(t, change)
	*samples = append(*samples, linuxCardSample(h.clock.Now()))
	h.readyDemo()

	checkLargePackLabel(t, listOf(t, h), entry.Ref.ID, apitypes.FitBasisBeforeLoad)
	h = h.restart(change)
	checkLargePackLabel(t, listOf(t, h), entry.Ref.ID, apitypes.FitBasisBeforeLoad)
}
