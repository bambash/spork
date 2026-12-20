package vllm

import "github.com/bambash/spork/internal/engine"

// AdmissionKind says how much of the GPU a start takes.
type AdmissionKind string

const (
	// AdmitExclusive means that the recipe sets no fixed size of the KV
	// cache, so the engine takes the whole GPU and no other model can run
	// beside it.
	AdmitExclusive AdmissionKind = "exclusive"
	// AdmitBudgeted means that the recipe fixes the size of the KV cache, so
	// the engine takes the weights, that size and a small overhead, and small
	// models can share the GPU.
	AdmitBudgeted AdmissionKind = "budgeted"
)

// Admission is what the fleet needs to know about a start before it admits
// it.
type Admission struct {
	Kind AdmissionKind
	// KVCacheBytes is the fixed size of the KV cache in bytes. It is 0 for an
	// exclusive start.
	KVCacheBytes int64
}

// kvKeys are the spellings of the option that fixes the size of the KV
// cache. The engine reads both. A recipe can set the first only, because the
// contract refuses a name with an underscore. The second is read anyway, so
// a request that holds it is never taken for a small one.
func kvKeys() []string { return []string{optKVCacheMemoryBytes, "kv_cache_memory_bytes"} }

// Admission reads the recipe of a request and says how much of the GPU the
// start takes (field note FN-67). The fleet owns the admission itself.
//
// A start is budgeted when the recipe holds a whole positive number for the
// size of the KV cache. A size of 0, a negative size, a number with a
// fraction, a text or a switch counts as no size: the engine would take the
// whole GPU or refuse to start, so the safe answer is "exclusive".
func (a *Adapter) Admission(req engine.LaunchRequest) Admission {
	for _, key := range kvKeys() {
		v, ok := req.Options[key]
		if !ok {
			continue
		}
		if n, isInt := v.AsInt(); isInt && n > 0 {
			return Admission{Kind: AdmitBudgeted, KVCacheBytes: n}
		}
	}
	return Admission{Kind: AdmitExclusive}
}
