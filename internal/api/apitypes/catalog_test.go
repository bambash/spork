package apitypes

import (
	"encoding/json"
	"testing"
)

func TestCatalogWireForm(t *testing.T) {
	c := Catalog{SchemaVersion: 1, Version: 2, Families: []CatalogFamily{{
		ID: "heron-7b", Name: "Heron 7B",
		Variants: []CatalogVariant{{
			ID: "heron-7b-q4-k-m", Format: "gguf", Quant: "Q4_K_M", Engine: "llamacpp",
			EngineProvenance: CatalogProvenance{FieldNote: "FN-51"},
			Measurements: []CatalogMeasurement{{
				Device: "Example laptop", Engine: "llamacpp", EngineVersion: "b0001", MemoryKind: MachineMemoryUnified,
				Provenance: CatalogProvenance{Source: "Example notes"},
				Speeds:     []CatalogSpeed{{Workload: CatalogWorkloadPrompt, TokensPerSecond: 900, TokensPerSecondHigh: 1100}},
			}},
		}},
	}}}
	got, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"version":2,"families":[{"id":"heron-7b","name":"Heron 7B","good_at":"","good_at_provenance":null,` +
		`"variants":[{"id":"heron-7b-q4-k-m","format":"gguf","quant":"Q4_K_M","engine":"llamacpp",` +
		`"engine_provenance":{"field_note":"FN-51","source":""},"download":null,"memory":null,"measurements":[{"device":"Example laptop",` +
		`"engine":"llamacpp","engine_version":"b0001","memory_kind":"unified","provenance":{"field_note":"","source":"Example notes"},` +
		`"speeds":[{"workload":"prompt","tokens_per_second":900,"tokens_per_second_high":1100}]}],"note":"","note_provenance":null}]}]}`
	if string(got) != want {
		t.Errorf("catalog:\n got %s\nwant %s", got, want)
	}

	d, err := json.Marshal(CatalogDownload{Repo: "mapleworks/heron-7b-gguf", Revision: "0123456789abcdef0123456789abcdef01234567",
		Choice: "gguf:heron-7b-Q4_K_M.gguf", SizeBytes: 4400000000, Provenance: CatalogProvenance{Source: "Example notes"}})
	if err != nil {
		t.Fatal(err)
	}
	wantDownload := `{"repo":"mapleworks/heron-7b-gguf","revision":"0123456789abcdef0123456789abcdef01234567",` +
		`"choice":"gguf:heron-7b-Q4_K_M.gguf","size_bytes":4400000000,"provenance":{"field_note":"","source":"Example notes"}}`
	if string(d) != wantDownload {
		t.Errorf("download:\n got %s\nwant %s", d, wantDownload)
	}

	m, err := json.Marshal(CatalogMemory{ContextTokens: 32768, Layers: 32, KVLayers: 8, KVHeads: 8,
		KeyDim: 128, ValueDim: 128, Provenance: CatalogProvenance{Source: "Example notes"}})
	if err != nil {
		t.Fatal(err)
	}
	wantMemory := `{"context_tokens":32768,"layers":32,"kv_layers":8,"kv_heads":8,"key_dim":128,"value_dim":128,` +
		`"latent_dim":0,"gpu_only_bytes":0,"load_bytes":0,"provenance":{"field_note":"","source":"Example notes"}}`
	if string(m) != wantMemory {
		t.Errorf("memory:\n got %s\nwant %s", m, wantMemory)
	}

	r, err := json.Marshal(CatalogMemory{ContextTokens: 32768, Layers: 32, KVLayers: 8, KVHeads: 8,
		KeyDim: 128, ValueDim: 128, CacheReads: []CatalogCacheRead{{Tokens: 16384, Slots: 4, Bytes: 1073741824,
			EngineVersion: "0.11.0", Provenance: CatalogProvenance{FieldNote: "FN-103"}}},
		Provenance: CatalogProvenance{Source: "Example notes"}})
	if err != nil {
		t.Fatal(err)
	}
	wantReads := `{"context_tokens":32768,"layers":32,"kv_layers":8,"kv_heads":8,"key_dim":128,"value_dim":128,` +
		`"latent_dim":0,"gpu_only_bytes":0,"load_bytes":0,"cache_reads":[{"tokens":16384,"slots":4,"bytes":1073741824,` +
		`"engine_version":"0.11.0","provenance":{"field_note":"FN-103","source":""}}],"provenance":{"field_note":"","source":"Example notes"}}`
	if string(r) != wantReads {
		t.Errorf("memory with cache reads:\n got %s\nwant %s", r, wantReads)
	}
}
