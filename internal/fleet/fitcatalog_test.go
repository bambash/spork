package fleet

import (
	"context"
	"errors"
	"fmt"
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
				GPU:     &machine.GPU{Name: "Sample GPU", MemoryShareBytes: shareGiB << 30},
				Memory:  &machine.Memory{VisibleBytes: windowsMiB << 20},
				Verdict: machine.Verdict{Kind: machine.VerdictSpark, Reason: "A sample reason."},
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
// and the sample give, and checks the label of each pack in want.
func checkOfficialLabels(t *testing.T, change func(*Deps), sample func(at time.Time) apitypes.Vitals, want map[string]string) {
	t.Helper()
	cat, err := catalog.Embedded(catalog.Names{
		RepoID:   func(string) bool { return true },
		FilePath: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, nil, keptCopy(t, engine.Basalt), change)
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
}

// TestFitCatalogAgreesWithTheLibrary checks that a variant gets the label that
// the same model gets in the library, once its files are on the disk.
func TestFitCatalogAgreesWithTheLibrary(t *testing.T) {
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
	tests := []struct {
		name    string
		engine  engine.ID
		variant apitypes.CatalogVariant
		// library is the same model as the library lists it: the same facts.
		library ModelEntry
		sample  func(at time.Time) apitypes.Vitals
		change  func(*Deps)
		want    string
	}{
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var changes []func(*Deps)
			if tt.change != nil {
				changes = append(changes, tt.change)
			}
			h, samples := fitHarness(t, []engine.ID{tt.engine}, []ModelEntry{tt.library}, keptCopy(t, tt.engine), changes...)
			*samples = append(*samples, tt.sample(h.clock.Now()))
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
	checkOfficialLabels(t, splitChange(96, 31222), func(at time.Time) apitypes.Vitals {
		return splitSample(at, 96, 31222, 12, 129536)
	}, map[string]string{
		"qwen4-35b-a3b-nvfp4":            "fits",
		"qwen4-35b-a3b-mxfp8":            "fits",
		"muse-glimmer-1.5-nvfp4":         "fits",
		"qwen3.8-flash-next-nvfp4-dq6-k": "tight",
		"mistral-5-nano-mxfp4":           "tight",
	})
}

// TestFitCatalogRatesTheOfficialPacksAtThe80GBSplit checks the labels of the
// official packs on an 80 GiB GPU share, with 47,606 MiB of Windows RAM. The
// packs that fit the share have no cap, so the measured tier of FN-46 applies to
// them. The expected labels are worked out by hand.
func TestFitCatalogRatesTheOfficialPacksAtThe80GBSplit(t *testing.T) {
	checkOfficialLabels(t, splitChange(80, 47606), func(at time.Time) apitypes.Vitals {
		return splitSample(at, 80, 47606, 26, 145910)
	}, map[string]string{
		"muse-glimmer-1.5-nvfp4":         "fits",
		"qwen4-35b-a3b-nvfp4":            "fits",
		"qwen4-35b-a3b-mxfp8":            "tight",
		"mistral-5-nano-mxfp4":           "tight",
		"qwen3.8-flash-next-nvfp4-dq6-k": "tight",
	})
}
