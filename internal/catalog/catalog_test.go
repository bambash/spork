package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fit"
)

// testCommit is an invented commit.
const testCommit = "0123456789abcdef0123456789abcdef01234567"

// testNames stands in for the name rules of the Hub client. The test of the
// embedded catalog uses the real rules.
func testNames() Names {
	return Names{
		RepoID: func(id string) bool {
			owner, name, ok := strings.Cut(id, "/")
			return ok && owner != "" && name != "" && !strings.Contains(name, "/")
		},
		FilePath: func(p string) bool { return p != "" && !strings.Contains(p, "..") },
	}
}

// validCatalog returns a catalog that passes every check. The names and the
// values are invented.
func validCatalog() apitypes.Catalog {
	return apitypes.Catalog{
		SchemaVersion: SchemaVersion,
		Version:       3,
		Families: []apitypes.CatalogFamily{{
			ID: "heron-7b", Name: "Heron 7B",
			GoodAt: "Short answers.", GoodAtProvenance: &apitypes.CatalogProvenance{Source: "Example bench notes"},
			Variants: []apitypes.CatalogVariant{{
				ID: "heron-7b-q4-k-m", Format: "gguf", Quant: "Q4_K_M", Engine: "llamacpp",
				EngineProvenance: apitypes.CatalogProvenance{FieldNote: "FN-51"},
				Note:             "Needs the larger share.", NoteProvenance: &apitypes.CatalogProvenance{Source: "Example bench notes"},
				Download: &apitypes.CatalogDownload{
					Repo: "mapleworks/heron-7b-gguf", Revision: testCommit,
					Choice: "gguf:heron-7b-Q4_K_M.gguf", SizeBytes: 4_400_000_000,
					Provenance: apitypes.CatalogProvenance{Source: "Example bench notes"},
				},
				Memory: &apitypes.CatalogMemory{
					ContextTokens: 32768, Layers: 32, KVLayers: 8, KVHeads: 8, KeyDim: 128, ValueDim: 128,
					Provenance: apitypes.CatalogProvenance{Source: "Example bench notes"},
				},
				Measurements: []apitypes.CatalogMeasurement{{
					Device: "Example laptop", Engine: "llamacpp", EngineVersion: "b0001",
					MemoryKind: apitypes.MachineMemoryUnified,
					Provenance: apitypes.CatalogProvenance{FieldNote: "FN-52"},
					Speeds: []apitypes.CatalogSpeed{
						{Workload: apitypes.CatalogWorkloadConversation, TokensPerSecond: 40},
						{Workload: apitypes.CatalogWorkloadPrompt, TokensPerSecond: 900, TokensPerSecondHigh: 1100},
					},
				}},
			}},
		}},
	}
}

func encode(t *testing.T, c apitypes.Catalog) []byte {
	t.Helper()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("encode the catalog: %v", err)
	}
	return data
}

func variantOf(c *apitypes.Catalog) *apitypes.CatalogVariant { return &c.Families[0].Variants[0] }

func measurementOf(c *apitypes.Catalog) *apitypes.CatalogMeasurement {
	return &c.Families[0].Variants[0].Measurements[0]
}

// knownFailure returns a valid known failure with an invented source.
func knownFailure() apitypes.CatalogKnownFailure {
	return apitypes.CatalogKnownFailure{
		Code: apitypes.CatalogFailureLongPrompt, EngineVersion: "0.8.0",
		MemoryKind: apitypes.MachineMemoryDiscrete,
		Provenance: apitypes.CatalogProvenance{Source: "Example bench notes"},
	}
}

// TestParseKeepsAKnownFailure checks that one failure for each kind of GPU
// memory passes, and that the entries come back as they were given.
func TestParseKeepsAKnownFailure(t *testing.T) {
	c := validCatalog()
	unified := knownFailure()
	unified.MemoryKind = apitypes.MachineMemoryUnified
	variantOf(&c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure(), unified}
	cat, err := Parse(encode(t, c), testNames())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cat.Read(t.Context()); !reflect.DeepEqual(got, c) {
		t.Errorf("Read = %+v, want %+v", got, c)
	}
}

func TestParseKeepsAValidCatalog(t *testing.T) {
	cat, err := Parse(encode(t, validCatalog()), testNames())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cat.Read(t.Context()); !reflect.DeepEqual(got, validCatalog()) {
		t.Errorf("Read = %+v, want %+v", got, validCatalog())
	}
}

// A variant without a source and without a measurement is valid: the
// catalog then says only that it runs on its engine. Its lists are never null.
func TestParseTakesAVariantWithoutSourceOrMeasurement(t *testing.T) {
	c := validCatalog()
	c.Families[0].GoodAt = ""
	c.Families[0].GoodAtProvenance = nil
	variantOf(&c).Download = nil
	variantOf(&c).Memory = nil
	variantOf(&c).Measurements = nil
	variantOf(&c).Note = ""
	variantOf(&c).NoteProvenance = nil
	cat, err := Parse(encode(t, c), testNames())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	body, err := json.Marshal(cat.Read(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"measurements":[]`, `"download":null`, `"memory":null`, `"good_at_provenance":null`, `"note":"","note_provenance":null`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("catalog %s holds no %s", body, want)
		}
	}
}

func TestParseTakesAnEmptyCatalog(t *testing.T) {
	cat, err := Parse([]byte(`{"schema_version":1,"version":1,"families":null}`), testNames())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cat.Read(t.Context()).Families; got == nil || len(got) != 0 {
		t.Errorf("families = %#v, want an empty list that is not nil", got)
	}
}

func TestParseRefuses(t *testing.T) {
	tests := []struct {
		name   string
		change func(c *apitypes.Catalog)
		path   string
	}{
		{"a schema from the future", func(c *apitypes.Catalog) { c.SchemaVersion = SchemaVersion + 1 }, "schema_version"},
		{"no version", func(c *apitypes.Catalog) { c.Version = 0 }, "version"},
		{"too many families", func(c *apitypes.Catalog) {
			for len(c.Families) <= maxFamilies {
				c.Families = append(c.Families, c.Families[0])
			}
		}, "families"},
		{"a family ID with a space", func(c *apitypes.Catalog) { c.Families[0].ID = "Heron 7B" }, "families[0].id"},
		{"an ID used twice", func(c *apitypes.Catalog) { variantOf(c).ID = "heron-7b" }, "families[0].variants[0].id"},
		{"a family without a name", func(c *apitypes.Catalog) { c.Families[0].Name = "" }, "families[0].name"},
		{"a name with a control character", func(c *apitypes.Catalog) { c.Families[0].Name = "Heron\n7B" }, "families[0].name"},
		{"a claim of what it is good at without a source", func(c *apitypes.Catalog) { c.Families[0].GoodAtProvenance = nil }, "families[0].good_at_provenance"},
		{"a source without a claim", func(c *apitypes.Catalog) { c.Families[0].GoodAt = "" }, "families[0].good_at_provenance"},
		{"a family without variants", func(c *apitypes.Catalog) { c.Families[0].Variants = nil }, "families[0].variants"},
		{"an engine claim without a source", func(c *apitypes.Catalog) {
			variantOf(c).EngineProvenance = apitypes.CatalogProvenance{}
		}, "families[0].variants[0].engine_provenance"},
		{"a field note and a source at once", func(c *apitypes.Catalog) {
			variantOf(c).EngineProvenance = apitypes.CatalogProvenance{FieldNote: "FN-51", Source: "Example bench notes"}
		}, "families[0].variants[0].engine_provenance"},
		{"a field note that is not an ID", func(c *apitypes.Catalog) {
			variantOf(c).EngineProvenance = apitypes.CatalogProvenance{FieldNote: "note 51"}
		}, "families[0].variants[0].engine_provenance.field_note"},
		{"a source with a backslash path", func(c *apitypes.Catalog) {
			variantOf(c).EngineProvenance = apitypes.CatalogProvenance{Source: `models\heron`}
		}, "families[0].variants[0].engine_provenance.source"},
		{"a source with an address", func(c *apitypes.Catalog) {
			variantOf(c).EngineProvenance = apitypes.CatalogProvenance{Source: "https://example.invalid/notes"}
		}, "families[0].variants[0].engine_provenance.source"},
		{"an engine that Spork does not know", func(c *apitypes.Catalog) { variantOf(c).Engine = "example-engine" }, "families[0].variants[0].engine"},
		{"a format that the engine does not serve", func(c *apitypes.Catalog) { variantOf(c).Format = "basalt_pack" }, "families[0].variants[0].format"},
		{"a quantisation with a space", func(c *apitypes.Catalog) { variantOf(c).Quant = "Q4 K M" }, "families[0].variants[0].quant"},
		{"a repo without an owner", func(c *apitypes.Catalog) { variantOf(c).Download.Repo = "heron-7b-gguf" }, "families[0].variants[0].download.repo"},
		{"a branch in place of a commit", func(c *apitypes.Catalog) { variantOf(c).Download.Revision = "main" }, "families[0].variants[0].download.revision"},
		{"a commit in upper case", func(c *apitypes.Catalog) {
			variantOf(c).Download.Revision = strings.ToUpper(testCommit)
		}, "families[0].variants[0].download.revision"},
		{"a short commit", func(c *apitypes.Catalog) { variantOf(c).Download.Revision = testCommit[:12] }, "families[0].variants[0].download.revision"},
		{"a choice of another format", func(c *apitypes.Catalog) { variantOf(c).Download.Choice = "pack:heron.basalt" }, "families[0].variants[0].download.choice"},
		{"a choice with a path that the Hub client refuses", func(c *apitypes.Catalog) {
			variantOf(c).Download.Choice = "gguf:../heron.gguf"
		}, "families[0].variants[0].download.choice"},
		{"a download without a size", func(c *apitypes.Catalog) { variantOf(c).Download.SizeBytes = 0 }, "families[0].variants[0].download.size_bytes"},
		{"a download without a source", func(c *apitypes.Catalog) {
			variantOf(c).Download.Provenance = apitypes.CatalogProvenance{}
		}, "families[0].variants[0].download.provenance"},
		{"a note without a source", func(c *apitypes.Catalog) { variantOf(c).NoteProvenance = nil }, "families[0].variants[0].note_provenance"},
		{"a source without a note", func(c *apitypes.Catalog) { variantOf(c).Note = "" }, "families[0].variants[0].note_provenance"},
		{"a note with a backslash path", func(c *apitypes.Catalog) { variantOf(c).Note = `models\heron` }, "families[0].variants[0].note"},
		{"a context length of zero", func(c *apitypes.Catalog) { variantOf(c).Memory.ContextTokens = 0 }, "families[0].variants[0].memory.context_tokens"},
		{"a context length over the limit", func(c *apitypes.Catalog) {
			variantOf(c).Memory.ContextTokens = maxContextTokens + 1
		}, "families[0].variants[0].memory.context_tokens"},
		{"a negative number of GPU-only weights", func(c *apitypes.Catalog) { variantOf(c).Memory.GPUOnlyBytes = -1 }, "families[0].variants[0].memory.gpu_only_bytes"},
		{"GPU-only weights above the download", func(c *apitypes.Catalog) {
			variantOf(c).Memory.GPUOnlyBytes = variantOf(c).Download.SizeBytes + 1
		}, "families[0].variants[0].memory.gpu_only_bytes"},
		{"a negative loaded size", func(c *apitypes.Catalog) { variantOf(c).Memory.LoadBytes = -1 }, "families[0].variants[0].memory.load_bytes"},
		{"a loaded size above the download", func(c *apitypes.Catalog) {
			variantOf(c).Memory.LoadBytes = variantOf(c).Download.SizeBytes + 1
		}, "families[0].variants[0].memory.load_bytes"},
		{"a loaded size below the GPU-only weights", func(c *apitypes.Catalog) {
			variantOf(c).Memory.GPUOnlyBytes = 2_000_000_000
			variantOf(c).Memory.LoadBytes = 1_000_000_000
		}, "families[0].variants[0].memory.load_bytes"},
		{"no KV layers", func(c *apitypes.Catalog) { variantOf(c).Memory.KVLayers = 0 }, "families[0].variants[0].memory.kv_layers"},
		{"more KV layers than layers", func(c *apitypes.Catalog) {
			variantOf(c).Memory.KVLayers = 40
		}, "families[0].variants[0].memory.kv_layers"},
		{"a value dimension of zero", func(c *apitypes.Catalog) { variantOf(c).Memory.ValueDim = 0 }, "families[0].variants[0].memory.value_dim"},
		{"a negative latent dimension", func(c *apitypes.Catalog) { variantOf(c).Memory.LatentDim = -1 }, "families[0].variants[0].memory.latent_dim"},
		{"a key dimension over the limit", func(c *apitypes.Catalog) {
			variantOf(c).Memory.KeyDim = maxMemoryValue + 1
		}, "families[0].variants[0].memory.key_dim"},
		{"memory facts without a source", func(c *apitypes.Catalog) {
			variantOf(c).Memory.Provenance = apitypes.CatalogProvenance{}
		}, "families[0].variants[0].memory.provenance"},
		{"a measurement without a device", func(c *apitypes.Catalog) { measurementOf(c).Device = "" }, "families[0].variants[0].measurements[0].device"},
		{"a measurement with an engine that does not serve the format", func(c *apitypes.Catalog) {
			measurementOf(c).Engine = "basalt"
		}, "families[0].variants[0].measurements[0].engine"},
		{"an engine version with a space", func(c *apitypes.Catalog) { measurementOf(c).EngineVersion = "0.8 beta" }, "families[0].variants[0].measurements[0].engine_version"},
		{"a measurement without a kind of memory", func(c *apitypes.Catalog) { measurementOf(c).MemoryKind = "" }, "families[0].variants[0].measurements[0].memory_kind"},
		{"a measurement with an unknown kind of memory", func(c *apitypes.Catalog) {
			measurementOf(c).MemoryKind = apitypes.MachineMemoryUnknown
		}, "families[0].variants[0].measurements[0].memory_kind"},
		{"a measurement with another kind of memory", func(c *apitypes.Catalog) { measurementOf(c).MemoryKind = "shared" }, "families[0].variants[0].measurements[0].memory_kind"},
		{"a measurement without a source", func(c *apitypes.Catalog) {
			measurementOf(c).Provenance = apitypes.CatalogProvenance{}
		}, "families[0].variants[0].measurements[0].provenance"},
		{"a measurement without speeds", func(c *apitypes.Catalog) { measurementOf(c).Speeds = nil }, "families[0].variants[0].measurements[0].speeds"},
		{"an unknown workload", func(c *apitypes.Catalog) { measurementOf(c).Speeds[0].Workload = "poetry" }, "families[0].variants[0].measurements[0].speeds[0].workload"},
		{"a workload twice", func(c *apitypes.Catalog) {
			m := measurementOf(c)
			m.Speeds[1].Workload = m.Speeds[0].Workload
		}, "families[0].variants[0].measurements[0].speeds[1].workload"},
		{"a speed of zero", func(c *apitypes.Catalog) { measurementOf(c).Speeds[0].TokensPerSecond = 0 }, "families[0].variants[0].measurements[0].speeds[0].tokens_per_second"},
		{"a range that ends below its start", func(c *apitypes.Catalog) {
			measurementOf(c).Speeds[1].TokensPerSecondHigh = 800
		}, "families[0].variants[0].measurements[0].speeds[1].tokens_per_second_high"},
		{"five known failures", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{
				knownFailure(), knownFailure(), knownFailure(), knownFailure(), knownFailure(),
			}
		}, "families[0].variants[0].known_failures"},
		{"a known failure with a code that Spork does not know", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].Code = "sings_badly"
		}, "families[0].variants[0].known_failures[0].code"},
		{"the same known failure twice for one kind of memory", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure(), knownFailure()}
		}, "families[0].variants[0].known_failures[1].code"},
		{"a known failure without an engine version", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].EngineVersion = ""
		}, "families[0].variants[0].known_failures[0].engine_version"},
		{"a known failure with an engine version that has a space", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].EngineVersion = "0.8 beta"
		}, "families[0].variants[0].known_failures[0].engine_version"},
		{"a known failure with the memory kind unknown", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].MemoryKind = apitypes.MachineMemoryUnknown
		}, "families[0].variants[0].known_failures[0].memory_kind"},
		{"a known failure without a memory kind", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].MemoryKind = ""
		}, "families[0].variants[0].known_failures[0].memory_kind"},
		{"a known failure without a source", func(c *apitypes.Catalog) {
			variantOf(c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure()}
			variantOf(c).KnownFailures[0].Provenance = apitypes.CatalogProvenance{}
		}, "families[0].variants[0].known_failures[0].provenance"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validCatalog()
			tt.change(&c)
			_, err := Parse(encode(t, c), testNames())
			if err == nil {
				t.Fatal("Parse took the catalog")
			}
			if want := "catalog: " + tt.path + ":"; !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to name %q", err, want)
			}
		})
	}
}

// TestGPUOnlyBytesNeedsTheSameModel checks that the number of a variant is
// given only to a model with the same facts. A change of one field gives 0.
func TestGPUOnlyBytesNeedsTheSameModel(t *testing.T) {
	c := validCatalog()
	variantOf(&c).Memory.GPUOnlyBytes = 3_000_000_000
	cat, err := Parse(encode(t, c), testNames())
	if err != nil {
		t.Fatal(err)
	}
	same := fit.Model{
		Format: "gguf", SizeBytes: 4_400_000_000, Quant: "Q4_K_M", ContextTokens: 32768,
		Geometry: fit.Geometry{Layers: 32, KVLayers: 8, KVHeads: 8, KeyDim: 128, ValueDim: 128},
	}
	if got := cat.GPUOnlyBytes(same); got != 3_000_000_000 {
		t.Fatalf("the same model gives %d, want 3000000000", got)
	}
	var none *Catalog
	if got := none.GPUOnlyBytes(same); got != 0 {
		t.Errorf("a nil catalog gives %d, want 0", got)
	}
	changes := map[string]func(m *fit.Model){
		"format":       func(m *fit.Model) { m.Format = "safetensors" },
		"quantization": func(m *fit.Model) { m.Quant = "Q5_K_M" },
		"size":         func(m *fit.Model) { m.SizeBytes++ },
		"context":      func(m *fit.Model) { m.ContextTokens = 4096 },
		"layers":       func(m *fit.Model) { m.Geometry.Layers = 33 },
		"KV layers":    func(m *fit.Model) { m.Geometry.KVLayers = 9 },
		"KV heads":     func(m *fit.Model) { m.Geometry.KVHeads = 4 },
		"key size":     func(m *fit.Model) { m.Geometry.KeyDim = 64 },
		"value size":   func(m *fit.Model) { m.Geometry.ValueDim = 64 },
		"latent size":  func(m *fit.Model) { m.Geometry.LatentDim = 1 },
	}
	for name, change := range changes {
		m := same
		change(&m)
		if got := cat.GPUOnlyBytes(m); got != 0 {
			t.Errorf("a changed %s gives %d, want 0", name, got)
		}
	}
}

// TestKnownFailuresNeedTheSameModel checks that the known failures of a variant
// are given only to a model with the same facts. A change of one field gives
// none, and a change of the returned slice does not change the next answer.
func TestKnownFailuresNeedTheSameModel(t *testing.T) {
	c := validCatalog()
	unified := knownFailure()
	unified.MemoryKind = apitypes.MachineMemoryUnified
	variantOf(&c).KnownFailures = []apitypes.CatalogKnownFailure{knownFailure(), unified}
	cat, err := Parse(encode(t, c), testNames())
	if err != nil {
		t.Fatal(err)
	}
	same := fit.Model{
		Format: "gguf", SizeBytes: 4_400_000_000, Quant: "Q4_K_M", ContextTokens: 32768,
		Geometry: fit.Geometry{Layers: 32, KVLayers: 8, KVHeads: 8, KeyDim: 128, ValueDim: 128},
	}
	got := cat.KnownFailures(same)
	if !reflect.DeepEqual(got, []apitypes.CatalogKnownFailure{knownFailure(), unified}) {
		t.Fatalf("the same model gives %+v, want both failures", got)
	}
	got[0].EngineVersion = "changed"
	if again := cat.KnownFailures(same); again[0].EngineVersion != "0.8.0" {
		t.Errorf("a changed answer reaches the next one: %+v", again)
	}
	var none *Catalog
	if got := none.KnownFailures(same); got != nil {
		t.Errorf("a nil catalog gives %+v, want none", got)
	}
	changes := map[string]func(m *fit.Model){
		"format":       func(m *fit.Model) { m.Format = "safetensors" },
		"quantization": func(m *fit.Model) { m.Quant = "Q5_K_M" },
		"size":         func(m *fit.Model) { m.SizeBytes++ },
		"context":      func(m *fit.Model) { m.ContextTokens = 4096 },
		"layers":       func(m *fit.Model) { m.Geometry.Layers = 33 },
	}
	for name, change := range changes {
		m := same
		change(&m)
		if got := cat.KnownFailures(m); got != nil {
			t.Errorf("a changed %s gives %+v, want none", name, got)
		}
	}
}

// TestLoadBytesNeedsTheSameModel checks that the loaded size of a variant is
// given only to the model that has its facts, as GPUOnlyBytes is.
func TestLoadBytesNeedsTheSameModel(t *testing.T) {
	c := validCatalog()
	variantOf(&c).Memory.LoadBytes = 3_000_000_000
	cat, err := Parse(encode(t, c), testNames())
	if err != nil {
		t.Fatal(err)
	}
	same := fit.Model{
		Format: "gguf", SizeBytes: 4_400_000_000, Quant: "Q4_K_M", ContextTokens: 32768,
		Geometry: fit.Geometry{Layers: 32, KVLayers: 8, KVHeads: 8, KeyDim: 128, ValueDim: 128},
	}
	if got := cat.LoadBytes(same); got != 3_000_000_000 {
		t.Fatalf("the same model gives %d, want 3000000000", got)
	}
	var none *Catalog
	if got := none.LoadBytes(same); got != 0 {
		t.Errorf("a nil catalog gives %d, want 0", got)
	}
	changes := map[string]func(m *fit.Model){
		"format":       func(m *fit.Model) { m.Format = "safetensors" },
		"quantization": func(m *fit.Model) { m.Quant = "Q5_K_M" },
		"size":         func(m *fit.Model) { m.SizeBytes++ },
		"context":      func(m *fit.Model) { m.ContextTokens = 4096 },
		"layers":       func(m *fit.Model) { m.Geometry.Layers = 33 },
	}
	for name, change := range changes {
		m := same
		change(&m)
		if got := cat.LoadBytes(m); got != 0 {
			t.Errorf("a changed %s gives %d, want 0", name, got)
		}
	}
}

// basaltCacheCatalog returns the test catalog as a Basalt variant with the
// measured cache reads of the test. Its measurements name llamacpp, so it has
// none.
func basaltCacheCatalog() apitypes.Catalog {
	c := validCatalog()
	v := variantOf(&c)
	v.Engine, v.Format = "basalt", "basalt_pack"
	v.Download.Choice = "pack:heron-7b.basalt"
	v.Measurements = nil
	v.Memory.CacheReads = []apitypes.CatalogCacheRead{
		cacheRead(16384, 4, 3_000_000_000),
		cacheRead(32768, 4, 6_000_000_000),
	}
	return c
}

// cacheRead returns a valid measured cache read with an invented source.
func cacheRead(tokens, slots, bytes int64) apitypes.CatalogCacheRead {
	return apitypes.CatalogCacheRead{
		Tokens: tokens, Slots: slots, Bytes: bytes, EngineVersion: "0.11.0",
		Provenance: apitypes.CatalogProvenance{FieldNote: "FN-103"},
	}
}

// TestCacheReadsNeedTheSameModel checks that the measured cache of a variant is
// given only to a model with the same facts, and never to a model that is not
// in the catalog (D1749).
func TestCacheReadsNeedTheSameModel(t *testing.T) {
	cat, err := Parse(encode(t, basaltCacheCatalog()), testNames())
	if err != nil {
		t.Fatal(err)
	}
	same := fit.Model{
		Format: "basalt_pack", SizeBytes: 4_400_000_000, Quant: "Q4_K_M", ContextTokens: 32768,
		Geometry: fit.Geometry{Layers: 32, KVLayers: 8, KVHeads: 8, KeyDim: 128, ValueDim: 128},
	}
	want := []fit.CacheRead{{Tokens: 16384, Slots: 4, Bytes: 3_000_000_000}, {Tokens: 32768, Slots: 4, Bytes: 6_000_000_000}}
	if got := cat.CacheReads(same); !reflect.DeepEqual(got, want) {
		t.Fatalf("the same model gives %+v, want %+v", got, want)
	}
	var none *Catalog
	if got := none.CacheReads(same); got != nil {
		t.Errorf("a nil catalog gives %+v, want nil", got)
	}
	changes := map[string]func(m *fit.Model){
		"format":       func(m *fit.Model) { m.Format = "gguf" },
		"quantization": func(m *fit.Model) { m.Quant = "Q5_K_M" },
		"size":         func(m *fit.Model) { m.SizeBytes++ },
		"context":      func(m *fit.Model) { m.ContextTokens = 4096 },
		"layers":       func(m *fit.Model) { m.Geometry.Layers = 33 },
	}
	for name, change := range changes {
		m := same
		change(&m)
		if got := cat.CacheReads(m); got != nil {
			t.Errorf("a changed %s gives %+v, want nil", name, got)
		}
	}
	// The returned slice is a copy: a caller cannot change the catalog.
	got := cat.CacheReads(same)
	got[0].Bytes = 1
	if again := cat.CacheReads(same); again[0].Bytes != 3_000_000_000 {
		t.Errorf("a change of the answer reached the catalog: %d", again[0].Bytes)
	}
}

// TestCacheReadsAreChecked checks each refusal of the measured cache reads.
func TestCacheReadsAreChecked(t *testing.T) {
	const path = "families[0].variants[0].memory.cache_reads"
	tests := []struct {
		name   string
		change func(c *apitypes.Catalog)
		path   string
	}{
		{"more than four reads", func(c *apitypes.Catalog) {
			reads := []apitypes.CatalogCacheRead{}
			for i := int64(1); i <= 5; i++ {
				reads = append(reads, cacheRead(i*1000, 4, i*1_000_000_000))
			}
			variantOf(c).Memory.CacheReads = reads
		}, path},
		{"a read on an engine other than Basalt", func(c *apitypes.Catalog) {
			v := variantOf(c)
			v.Engine, v.Format, v.Download.Choice = "llamacpp", "gguf", "gguf:heron-7b-Q4_K_M.gguf"
			v.Memory.CacheReads = []apitypes.CatalogCacheRead{cacheRead(16384, 4, 3_000_000_000)}
		}, path},
		{"a length of zero", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Tokens = 0 }, path + "[0].tokens"},
		{"a length above the context", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[1].Tokens = 32769 }, path + "[1].tokens"},
		{"a length not above the one before", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[1].Tokens = 16384 }, path + "[1].tokens"},
		{"zero slots", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Slots = 0 }, path + "[0].slots"},
		{"65 slots", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Slots = 65 }, path + "[0].slots"},
		{"zero bytes", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Bytes = 0 }, path + "[0].bytes"},
		{"bytes above the limit", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Bytes = maxSizeBytes + 1 }, path + "[0].bytes"},
		{"bytes below the one before", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[1].Bytes = 1_000_000_000 }, path + "[1].bytes"},
		{"an engine version with a space", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].EngineVersion = "0.11 beta" }, path + "[0].engine_version"},
		{"a read without a source", func(c *apitypes.Catalog) { variantOf(c).Memory.CacheReads[0].Provenance = apitypes.CatalogProvenance{} }, path + "[0].provenance"},
		{"a read with a field note that is not an ID", func(c *apitypes.Catalog) {
			variantOf(c).Memory.CacheReads[0].Provenance = apitypes.CatalogProvenance{FieldNote: "note 103"}
		}, path + "[0].provenance.field_note"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := basaltCacheCatalog()
			tt.change(&c)
			_, err := Parse(encode(t, c), testNames())
			if err == nil {
				t.Fatal("Parse took the catalog")
			}
			if want := "catalog: " + tt.path + ":"; !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to name %q", err, want)
			}
		})
	}
}

func TestParseRefusesAnUnknownField(t *testing.T) {
	raw := encode(t, validCatalog())
	tests := []struct{ name, before, after string }{
		{"at the top", `"version":3`, `"version":3,"signature":"example"`},
		{"in a variant", `"quant":"Q4_K_M"`, `"quant":"Q4_K_M","recipe":{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := bytes.Replace(raw, []byte(tt.before), []byte(tt.after), 1)
			if bytes.Equal(data, raw) {
				t.Fatal("the test did not change the file")
			}
			_, err := Parse(data, testNames())
			if err == nil || !strings.Contains(err.Error(), "unknown field") {
				t.Errorf("Parse error = %v, want an unknown field", err)
			}
		})
	}
}

func TestParseRefusesASecondValue(t *testing.T) {
	data := append(encode(t, validCatalog()), []byte(" {}")...)
	if _, err := Parse(data, testNames()); err == nil {
		t.Error("Parse took a file with two JSON values")
	}
}

func TestParseRefusesAFileOverTheLimit(t *testing.T) {
	data := append(encode(t, validCatalog()), bytes.Repeat([]byte(" "), MaxFileBytes)...)
	_, err := Parse(data, testNames())
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("Parse error = %v, want the limit of the file", err)
	}
}

func TestParseRefusesNull(t *testing.T) {
	_, err := Parse([]byte("null"), testNames())
	if err == nil || !strings.Contains(err.Error(), "catalog: schema_version:") {
		t.Errorf("Parse error = %v, want the schema version", err)
	}
}

func TestParseNeedsTheNameChecks(t *testing.T) {
	if _, err := Parse(encode(t, validCatalog()), Names{}); err == nil {
		t.Error("Parse ran without the name checks")
	}
}
