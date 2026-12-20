package vllm

import (
	"math"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestAdmission(t *testing.T) {
	tests := []struct {
		name    string
		options engine.Options
		want    Admission
	}{
		{"no options", nil, Admission{Kind: AdmitExclusive}},
		{"no size", engine.Options{"max-model-len": engine.Int(4096)}, Admission{Kind: AdmitExclusive}},
		{"a fixed size", engine.Options{"kv-cache-memory-bytes": engine.Int(8_000_000_000)}, Admission{Kind: AdmitBudgeted, KVCacheBytes: 8_000_000_000}},
		{"the underscore spelling", engine.Options{"kv_cache_memory_bytes": engine.Int(16)}, Admission{Kind: AdmitBudgeted, KVCacheBytes: 16}},
		{"both spellings, the first is junk", engine.Options{"kv-cache-memory-bytes": engine.Int(0), "kv_cache_memory_bytes": engine.Int(5)}, Admission{Kind: AdmitBudgeted, KVCacheBytes: 5}},
		{"a size of zero", engine.Options{"kv-cache-memory-bytes": engine.Int(0)}, Admission{Kind: AdmitExclusive}},
		{"a negative size", engine.Options{"kv-cache-memory-bytes": engine.Int(-5)}, Admission{Kind: AdmitExclusive}},
		{"a size that is not a number", engine.Options{"kv-cache-memory-bytes": engine.String("lots")}, Admission{Kind: AdmitExclusive}},
		{"a size as a text of digits", engine.Options{"kv-cache-memory-bytes": engine.String("8000000000")}, Admission{Kind: AdmitExclusive}},
		{"a size with a fraction", engine.Options{"kv-cache-memory-bytes": engine.Float(1.5)}, Admission{Kind: AdmitExclusive}},
		{"a switch", engine.Options{"kv-cache-memory-bytes": engine.Bool(true)}, Admission{Kind: AdmitExclusive}},
		{"a size that is not set", engine.Options{"kv-cache-memory-bytes": {}}, Admission{Kind: AdmitExclusive}},
		{"the largest size", engine.Options{"kv-cache-memory-bytes": engine.Int(math.MaxInt64)}, Admission{Kind: AdmitBudgeted, KVCacheBytes: math.MaxInt64}},
		{"the gpu share is no size", engine.Options{"gpu-memory-utilization": engine.Float(0.5)}, Admission{Kind: AdmitExclusive}},
	}
	a := New(Options{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := engine.LaunchRequest{Options: tt.options}
			if got := a.Admission(req); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
