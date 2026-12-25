package catalog_test

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/hub"
)

// embedded parses the embedded catalog with the name rules of the Hub
// client, as the daemon does.
func embedded(t *testing.T) apitypes.Catalog {
	t.Helper()
	cat, err := catalog.Embedded(catalog.Names{RepoID: hub.ValidRepoID, FilePath: hub.ValidFilePath})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	return cat.Read(t.Context())
}

func TestEmbeddedCatalogPassesValidation(t *testing.T) {
	if c := embedded(t); len(c.Families) == 0 {
		t.Error("the embedded catalog holds no family")
	}
}

// The catalog is published. It names no folder and no host of a machine.
func TestEmbeddedCatalogNamesNoPrivatePathOrHost(t *testing.T) {
	raw, err := os.ReadFile("catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	refused := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"a backslash", regexp.MustCompile(`\\`)},
		{"a drive letter", regexp.MustCompile(`(?i)\b[a-z]:[\\/]`)},
		{"a folder of users", regexp.MustCompile(`(?i)(^|[^a-z])(users|home|documents)/`)},
		{"an address", regexp.MustCompile(`://`)},
		{"a local host", regexp.MustCompile(`(?i)localhost|\.local\b|\.lan\b|\.internal\b|\b127\.0\.0\.1\b|\b192\.168\.|\b10\.\d+\.\d+\.\d+\b`)},
	}
	for _, r := range refused {
		if loc := r.re.FindIndex(raw); loc != nil {
			t.Errorf("the catalog holds %s: %q", r.name, raw[loc[0]:loc[1]])
		}
	}
}

func TestEmbeddedCatalogPinsEveryRevision(t *testing.T) {
	commit := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.Download != nil && !commit.MatchString(v.Download.Revision) {
				t.Errorf("variant %s: revision %q is not a full commit hash", v.ID, v.Download.Revision)
			}
		}
	}
}

// The recommended picks are the variants with a download source, in the file
// order. The values are the ones that the owner's list pins: a commit, a
// choice and a size for each pack, all from the one publisher.
func TestEmbeddedCatalogRecommendsTheFourOfficialPacks(t *testing.T) {
	type pack struct {
		id, repo, revision, choice string
		size                       int64
	}
	want := []pack{
		{"qwen4-35b-a3b-nvfp4", "jesdga/Qwen4-35B-A3B-Basalt", "e986e975935d96b01f491dd9f9bf4ca9dce112d5", "pack:Qwen4-35B-A3B-NVFP4.basalt", 34384266513},
		{"qwen4-35b-a3b-mxfp8", "jesdga/Qwen4-35B-A3B-Basalt", "e986e975935d96b01f491dd9f9bf4ca9dce112d5", "pack:Qwen4-35B-A3B-MXFP8.basalt", 61871688510},
		{"muse-glimmer-1.5-nvfp4", "jesdga/Muse-Glimmer-1.5-Basalt", "cc9927ff66a17699b784c3840ca2537e61a841d3", "pack:Muse-Glimmer-1.5-30B-NVFP4.basalt", 19307681408},
		{"qwen3.8-flash-next-nvfp4-dq6-k", "jesdga/Qwen3.8-Flash-Next-Basalt", "b6a694483e1b7b5608b573830874ebaac1134359", "pack:Qwen3.8-FN-NVFP4-DQ6_K.basalt", 131681979197},
		{"mistral-5-nano-mxfp4", "jesdga/Mistral-5-Nano-Basalt", "3a5683425369909fd2b9cb48fb8793567c6e156b", "pack:Mistral-5-Nano-Preview-MXFP4.basalt", 59214119810},
	}
	commit := regexp.MustCompile(`^[0-9a-f]{40}$`)
	var got []pack
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.Download == nil {
				continue
			}
			d := v.Download
			got = append(got, pack{v.ID, d.Repo, d.Revision, d.Choice, d.SizeBytes})
			if !strings.HasPrefix(d.Repo, "jesdga/") {
				t.Errorf("variant %s: repo %q is not of the publisher of the packs", v.ID, d.Repo)
			}
			if !commit.MatchString(d.Revision) {
				t.Errorf("variant %s: revision %q is not 40 lower-case hexadecimal digits", v.ID, d.Revision)
			}
			if !strings.HasPrefix(d.Choice, "pack:") || !strings.HasSuffix(d.Choice, ".basalt") {
				t.Errorf("variant %s: choice %q is not a pack", v.ID, d.Choice)
			}
		}
	}
	if len(got) != len(want) {
		t.Fatalf("the catalog recommends %d packs, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pick %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A measured speed names where it was measured and with which engine: the
// engine that the variant was verified with.
func TestEmbeddedSpeedsNameTheMachineAndTheEngine(t *testing.T) {
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			for _, m := range v.Measurements {
				if m.Device == "" || m.Engine != v.Engine {
					t.Errorf("variant %s: measurement %+v names no device or another engine", v.ID, m)
				}
				if m.MemoryKind != apitypes.MachineMemoryUnified && m.MemoryKind != apitypes.MachineMemoryDiscrete {
					t.Errorf("variant %s: measurement %+v names no kind of memory", v.ID, m)
				}
			}
		}
	}
}

// The conversation speeds of the packs on a 16 GB GPU with memory of its own
// (FN-85 and FN-86). Each variant holds exactly one measurement of that kind,
// and the Qwen4 row of FN-85 keeps its speeds.
func TestEmbeddedSpeedsOnA16GBGPU(t *testing.T) {
	type speed struct {
		variant, device, engineVersion, fieldNote string
		kind                                      apitypes.MachineMemoryKind
		low, high                                 float64
	}
	want := []speed{
		{"qwen4-35b-a3b-nvfp4", "a WSL2 machine with an RTX 5080", "0.10.0", "FN-85", apitypes.MachineMemoryDiscrete, 239, 244},
		{"qwen3.8-flash-next-nvfp4-dq6-k", "a WSL2 machine with an RTX 5080", "0.10.0", "FN-86", apitypes.MachineMemoryDiscrete, 9, 12},
		{"mistral-5-nano-mxfp4", "a WSL2 machine with an RTX 5080", "0.10.0", "FN-86", apitypes.MachineMemoryDiscrete, 50, 73},
	}
	for _, w := range want {
		var found []apitypes.CatalogMeasurement
		for _, f := range embedded(t).Families {
			for _, v := range f.Variants {
				if v.ID != w.variant {
					continue
				}
				for _, m := range v.Measurements {
					if m.Provenance.FieldNote == w.fieldNote {
						found = append(found, m)
					}
				}
			}
		}
		if len(found) != 1 {
			t.Errorf("variant %s: %d measurements of %s, want 1", w.variant, len(found), w.fieldNote)
			continue
		}
		m := found[0]
		if m.Device != w.device || m.EngineVersion != w.engineVersion || m.MemoryKind != w.kind {
			t.Errorf("variant %s: measurement %+v, want device %q, engine version %q, kind %q", w.variant, m, w.device, w.engineVersion, w.kind)
		}
		if len(m.Speeds) != 1 || m.Speeds[0].Workload != apitypes.CatalogWorkloadConversation ||
			m.Speeds[0].TokensPerSecond != w.low || m.Speeds[0].TokensPerSecondHigh != w.high {
			t.Errorf("variant %s: speeds %+v, want the conversation speed %g to %g", w.variant, m.Speeds, w.low, w.high)
		}
	}
}

// The speeds of two packs on an RTX Spark with Basalt 0.11.0 (FN-101). Each
// pack holds one measurement of that kind, with the three speeds of its
// benchmark and no range.
func TestEmbeddedSpeedsOnAnRTXSpark(t *testing.T) {
	type speeds struct{ conversation, structured, prose float64 }
	want := map[string]speeds{
		"qwen3.8-flash-next-nvfp4-dq6-k": {conversation: 75.6, structured: 91.7, prose: 59.9},
		"muse-glimmer-1.5-nvfp4":         {conversation: 51.4, structured: 59.2, prose: 38.8},
	}
	for id, w := range want {
		var found []apitypes.CatalogMeasurement
		for _, f := range embedded(t).Families {
			for _, v := range f.Variants {
				if v.ID != id {
					continue
				}
				for _, m := range v.Measurements {
					if m.Provenance.FieldNote == "FN-101" {
						found = append(found, m)
					}
				}
			}
		}
		if len(found) != 1 {
			t.Errorf("variant %s: %d measurements of FN-101, want 1", id, len(found))
			continue
		}
		m := found[0]
		if m.Device != "an RTX Spark" || m.EngineVersion != "0.11.0" || m.MemoryKind != apitypes.MachineMemoryUnified {
			t.Errorf("variant %s: measurement %+v, want an RTX Spark, engine version 0.11.0, kind unified", id, m)
		}
		got := map[apitypes.CatalogWorkload]float64{}
		for _, s := range m.Speeds {
			if s.TokensPerSecondHigh != 0 {
				t.Errorf("variant %s: %s has a range, want one value", id, s.Workload)
			}
			got[s.Workload] = s.TokensPerSecond
		}
		if len(m.Speeds) != 3 ||
			got[apitypes.CatalogWorkloadConversation] != w.conversation ||
			got[apitypes.CatalogWorkloadStructured] != w.structured ||
			got[apitypes.CatalogWorkloadProse] != w.prose {
			t.Errorf("variant %s: speeds %+v, want conversation %g, structured %g, prose %g", id, m.Speeds, w.conversation, w.structured, w.prose)
		}
	}
}

// The field notes mark one row of the reference speeds as larger than
// memory. A reader of the speeds needs that caveat.
func TestEmbeddedCatalogKeepsTheCaveatOfTheNotes(t *testing.T) {
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.ID == "deepseek-v4.1-flash-iq1-m" && v.Note == "" {
				t.Errorf("variant %s has no note", v.ID)
			}
		}
	}
}

// The only known failure of the catalog is the long-prompt fault of Mistral 5
// Nano on a GPU with memory of its own (FN-86). A measurement without the fault
// removes the entry, and then this test changes with it.
func TestEmbeddedCatalogKnownFailures(t *testing.T) {
	type entry struct {
		variant, version string
		code             apitypes.CatalogFailure
		kind             apitypes.MachineMemoryKind
	}
	var got []entry
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			for _, k := range v.KnownFailures {
				got = append(got, entry{v.ID, k.EngineVersion, k.Code, k.MemoryKind})
			}
		}
	}
	want := []entry{{"mistral-5-nano-mxfp4", "0.10.0", apitypes.CatalogFailureLongPrompt, apitypes.MachineMemoryDiscrete}}
	if len(got) != len(want) {
		t.Fatalf("the catalog holds %d known failures, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("known failure %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Every field note that the catalog cites is in docs/field-notes.md.
// TestEmbeddedCatalogHoldsTheMemoryFactsOfThePacks checks the facts of the
// fit check against the metadata of the pinned packs, and that every variant
// with a download has them.
func TestEmbeddedCatalogHoldsTheMemoryFactsOfThePacks(t *testing.T) {
	want := map[string]apitypes.CatalogMemory{
		"qwen4-35b-a3b-nvfp4":            {ContextTokens: 1048576, Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		"qwen4-35b-a3b-mxfp8":            {ContextTokens: 1048576, Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		"muse-glimmer-1.5-nvfp4":         {ContextTokens: 1048576, Layers: 52, KVLayers: 52, KVHeads: 2, KeyDim: 128, ValueDim: 128, GPUOnlyBytes: 17541002328},
		"qwen3.8-flash-next-nvfp4-dq6-k": {ContextTokens: 262144, Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256, LoadBytes: 75967234048},
		"mistral-5-nano-mxfp4": {ContextTokens: 1048576, Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192,
			CacheReads: []apitypes.CatalogCacheRead{
				{Tokens: 199883, Slots: 4, Bytes: 3640655872, EngineVersion: "0.11.0"},
				{Tokens: 364761, Slots: 4, Bytes: 6282018816, EngineVersion: "0.11.0"},
				{Tokens: 999311, Slots: 1, Bytes: 8901320704, EngineVersion: "0.11.0"},
			}},
	}
	found := map[string]bool{}
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.Download == nil {
				if v.Memory != nil {
					t.Errorf("%s has memory facts but no download", v.ID)
				}
				continue
			}
			if v.Memory == nil {
				t.Errorf("%s has a download but no memory facts", v.ID)
				continue
			}
			w, ok := want[v.ID]
			if !ok {
				t.Errorf("%s has memory facts that the test does not know", v.ID)
				continue
			}
			found[v.ID] = true
			got := *v.Memory
			got.Provenance = apitypes.CatalogProvenance{}
			for i := range got.CacheReads {
				got.CacheReads[i].Provenance = apitypes.CatalogProvenance{}
			}
			if !reflect.DeepEqual(got, w) {
				t.Errorf("%s memory = %+v, want %+v", v.ID, got, w)
			}
		}
	}
	for id := range want {
		if !found[id] {
			t.Errorf("the catalog holds no memory facts for %s", id)
		}
	}
}

func TestEmbeddedCatalogCitesFieldNotesThatExist(t *testing.T) {
	notes, err := os.ReadFile("../../docs/field-notes.md")
	if err != nil {
		t.Fatal(err)
	}
	var cited []string
	add := func(p apitypes.CatalogProvenance) {
		if p.FieldNote != "" {
			cited = append(cited, p.FieldNote)
		}
	}
	for _, f := range embedded(t).Families {
		if f.GoodAtProvenance != nil {
			add(*f.GoodAtProvenance)
		}
		for _, v := range f.Variants {
			add(v.EngineProvenance)
			if v.Download != nil {
				add(v.Download.Provenance)
			}
			if v.Memory != nil {
				add(v.Memory.Provenance)
				for _, r := range v.Memory.CacheReads {
					add(r.Provenance)
				}
			}
			for _, m := range v.Measurements {
				add(m.Provenance)
			}
			if v.NoteProvenance != nil {
				add(*v.NoteProvenance)
			}
			for _, f := range v.KnownFailures {
				add(f.Provenance)
			}
		}
	}
	if len(cited) == 0 {
		t.Fatal("the catalog cites no field note")
	}
	for _, id := range cited {
		if !strings.Contains(string(notes), "| "+id+" |") {
			t.Errorf("the catalog cites %s, which the field notes do not have", id)
		}
	}
}

// TestEmbeddedCacheReadsAreBelowTheCacheShape checks that each measured size is
// at most the size that the cache shape gives for its length: the layers that
// keep a cache, the key and value heads, and two bytes for each value. A read
// above that size means that the shape is not careful for the pack, and the
// pack needs its own fix (D1749).
func TestEmbeddedCacheReadsAreBelowTheCacheShape(t *testing.T) {
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.Memory == nil {
				continue
			}
			m := v.Memory
			perToken := m.KVLayers * m.KVHeads * (m.KeyDim + m.ValueDim) * 2
			for _, r := range m.CacheReads {
				if shape := r.Tokens * perToken; r.Bytes > shape {
					t.Errorf("%s: a measured %d bytes for %d tokens is above the cache shape of %d bytes", v.ID, r.Bytes, r.Tokens, shape)
				}
			}
		}
	}
}
