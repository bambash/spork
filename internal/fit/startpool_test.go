package fit

import (
	"reflect"
	"testing"
)

// sharedPack is pack 3 of FN-47 with the reading of FN-21 after 90 s without an
// engine, on a machine whose GPU shares its memory: 55.1 GiB, a full-context
// cache of 126 GiB, a cap of 8 GiB and a pool that grows.
func sharedPack() Input {
	in := keptPack(56422, 1048576, 63, 8)
	in.Machine.SharedGPU = true
	return in
}

// TestStartPoolRatesTheLoadThatWorked checks the load of FN-47, which ended well
// three times: the cache counts as the pool at the start, and the label fits.
func TestStartPoolRatesTheLoadThatWorked(t *testing.T) {
	v := evalChecked(t, sharedPack(), testCoefficients())
	if v.Label != LabelFits {
		t.Fatalf("label %q, want fits: reasons %v", v.Label, v.Reasons)
	}
	for _, code := range []LimitCode{LimitGPUMemory, LimitCommit} {
		kv := termOf(t, limitOf(t, v, code), TermKVCache)
		if !kv.Known || kv.Bytes != 3072*mib || !kv.Soft || kv.Note != "FN-47" {
			t.Errorf("%s kv_cache %+v, want 3072 MiB, soft, FN-47", code, kv)
		}
	}
}

// TestStartPoolHoldsOnlyWhereItWasMeasured changes one condition at a time. Each
// change counts the cache of the whole context again.
func TestStartPoolHoldsOnlyWhereItWasMeasured(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Input)
	}{
		{"the kind of memory is not known", func(in *Input) { in.Machine.SharedGPU = false }},
		{"the GPU has memory of its own", func(in *Input) { in.Machine.SharedGPU, in.Machine.DedicatedGPU = false, true }},
		{"both kinds are set", func(in *Input) { in.Machine.DedicatedGPU = true }},
		{"Linux", func(in *Input) { in.Machine.System = SystemLinux }},
		{"the pool is held from the start", func(in *Input) { in.Settings.KVGrows = false }},
		{"a plan of the engine", func(in *Input) { in.Plan = &EnginePlan{GPUFree: true} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sharedPack()
			tc.change(&in)
			v := Evaluate(in, testCoefficients())
			if kv := termOf(t, limitOf(t, v, LimitGPUMemory), TermKVCache); kv.Bytes != 126*1024*mib {
				t.Errorf("kv_cache %+v, want the 126 GiB of the whole context", kv)
			}
			if v.Label == LabelFits || v.Label == LabelStreams {
				t.Errorf("label %q, want tight or will_not_fit", v.Label)
			}
		})
	}
	t.Run("a resident cache", func(t *testing.T) {
		in := sharedPack()
		in.Settings.KVResidentTokens = 524288
		v := Evaluate(in, testCoefficients())
		if kv := termOf(t, limitOf(t, v, LimitGPUMemory), TermKVCache); kv.Bytes != 63*1024*mib {
			t.Errorf("kv_cache %+v, want the 63 GiB of the resident part", kv)
		}
	})
}

// TestStartPoolNeverMakesALabelWorse checks that the shared rule never turns a
// label into a worse one, so it refuses no load on demand that went on before.
func TestStartPoolNeverMakesALabelWorse(t *testing.T) {
	c := testCoefficients()
	for _, sizeGiB := range []int64{1, 18, 32, 55, 86, 90, 123, 241} {
		for _, kvLayers := range []int64{1, 5, 40, 63} {
			for _, capGiB := range []int64{0, 8, 12, 16} {
				for _, limitGiB := range []int64{40, 64, 96, 100, 104, 127, 200} {
					for _, tokens := range []int64{256, 8192, 262144, 1048576} {
						in := keptPack(sizeGiB*1024, 1048576, kvLayers, capGiB)
						in.Settings.ContextTokens = tokens
						in.Machine.CommitLimitBytes = ptr(limitGiB * 1024 * mib)
						before := evalChecked(t, in, c)
						in.Machine.SharedGPU = true
						after := evalChecked(t, in, c)
						if rank(after.Label) > rank(before.Label) {
							t.Errorf("%d GiB, %d KV layers, cap %d, limit %d GiB, %d tokens: %q, worse than %q",
								sizeGiB, kvLayers, capGiB, limitGiB, tokens, after.Label, before.Label)
						}
					}
				}
			}
		}
	}
}

// TestStartPoolKeepsTheRefusals checks that a cap above the failed lock ratio of
// FN-46 and a commit limit below the load still refuse it.
func TestStartPoolKeepsTheRefusals(t *testing.T) {
	for name, change := range map[string]func(*Input){
		"cap 13 GiB":          func(in *Input) { in.Settings.ResidentBudgetBytes = ptr(int64(13312 * mib)) },
		"commit limit 50 GiB": func(in *Input) { in.Machine.CommitLimitBytes = ptr(int64(51200 * mib)) },
	} {
		in := sharedPack()
		change(&in)
		if v := evalChecked(t, in, testCoefficients()); v.Label != LabelWillNotFit {
			t.Errorf("%s: label %q, want will_not_fit", name, v.Label)
		}
	}
}

// TestStartPoolLeavesRoomForThePool checks that a pack larger than the share
// ends at the tight threshold with the pool beside it. Its weights must leave
// the 3 GiB of the pool, so the GPU sum does not pass the threshold.
func TestStartPoolLeavesRoomForThePool(t *testing.T) {
	in := keptPack(102400, 1048576, 63, 8)
	in.Machine.SharedGPU = true
	gpu := limitOf(t, evalChecked(t, in, testCoefficients()), LimitGPUMemory)
	if gpu.Status == StatusTight || gpu.Status == StatusOver {
		t.Errorf("gpu_memory %s with sum %d, want a sum at or below %d", gpu.Status, gpu.SumBytes, gpu.TightAboveBytes)
	}
}

// TestStartPoolKeepsTheWholeCacheInTheSearch checks that the context of the step
// shorter_context counts the whole cache, although the label does not. The pack
// of FN-47 fits at the launch context, and its longest context that the whole
// cache fits beside it is 202,752 tokens.
func TestStartPoolKeepsTheWholeCacheInTheSearch(t *testing.T) {
	got, ok := SoftCacheContext(sharedPack(), testCoefficients())
	if !ok || got != 202752 {
		t.Errorf("SoftCacheContext = %d, %v, want 202752, true", got, ok)
	}
}

// TestStartPoolKeepsTheSoftPathForAnUnknownCache checks the gate of the pool
// rule. With a cache shape that is unknown, the rule does not run: the verdict
// on a shared GPU is the one of a machine that does not share its memory, with
// the same label and reasons, and the weights keep the soft path.
func TestStartPoolKeepsTheSoftPathForAnUnknownCache(t *testing.T) {
	c := testCoefficients()
	in := sharedPack()
	in.Model.Geometry.KVLayers = 0
	shared := Evaluate(in, c)
	if kv := termOf(t, limitOf(t, shared, LimitGPUMemory), TermKVCache); kv.Known {
		t.Fatalf("kv_cache %+v is known, want an unknown cache shape", kv)
	}
	in.Machine.SharedGPU = false
	plain := Evaluate(in, c)
	if !reflect.DeepEqual(shared, plain) {
		t.Errorf("shared verdict %+v, want the verdict of the plain machine %+v", shared, plain)
	}
}

// TestConversationRoom checks the longest conversation that fits beside the
// weights. It counts the whole cache, and has no answer when all of it fits.
func TestConversationRoom(t *testing.T) {
	c := testCoefficients()
	if got, ok := ConversationRoom(sharedPack(), c); !ok || got != 202752 {
		t.Errorf("room %d, %v, want 202752", got, ok)
	}
	small := sharedPack()
	small.Settings.ContextTokens = 8192
	if got, ok := ConversationRoom(small, c); ok {
		t.Errorf("room %d for a context that fits, want none", got)
	}
}
