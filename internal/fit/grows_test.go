package fit

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The numbers of these tests come from a read of the fit verdicts on the
// reference machine, with a library of Basalt packs. The packs are invented and
// carry the sizes of the read. Pack 3 of the read was loaded and ready.

// readMachine is the kept reading of the read: a 96 GiB share, 8 GiB of
// available RAM, and 79 GiB committed of a 126.5 GiB commit limit.
func readMachine() Machine {
	return Machine{
		GPUShareBytes:     98304 * mib,
		WindowsRAMBytes:   32742236160,
		AvailableRAMBytes: ptr(int64(8192 * mib)),
		CommitChargeBytes: ptr(int64(80896 * mib)),
		CommitLimitBytes:  ptr(int64(129536 * mib)),
		DiskFreeBytes:     ptr(int64(623002 * mib)),
	}
}

// readPack returns a pack that states 1,048,576 tokens. Each KV layer of 4
// heads of 128 dimensions in fp16 holds 2 GiB at that context.
func readPack(sizeMiB, kvLayers int64) Model {
	return Model{Format: "basalt_pack", SizeBytes: sizeMiB * mib, OnDisk: true, Quant: "NVFP4", ContextTokens: 1048576,
		Geometry: Geometry{Layers: kvLayers, KVLayers: kvLayers, KVHeads: 4, KeyDim: 128, ValueDim: 128}}
}

// loadedPack is pack 3 of the read, 55.1 GiB with a full-context cache of 126 GiB,
// with the settings of a start with no saved settings: the full context, the
// proposed tier of 8 GiB, no cache type and no kv-pool.
func loadedPack() Input {
	return Input{Engine: EngineBasalt, Model: readPack(56422, 63), Machine: readMachine(),
		Settings: Settings{ContextTokens: 1048576, ResidentBudgetBytes: ptr(int64(8192 * mib)), KVGrows: true}}
}

// TestGrowingCacheLoadedPackIsTight checks that the pack that loaded is tight:
// its cache is soft, the weights take the GPU, and the commit limit binds. The
// Windows RAM passes, because the weights fit on the GPU.
func TestGrowingCacheLoadedPackIsTight(t *testing.T) {
	in := loadedPack()
	v := evalChecked(t, in, testCoefficients())
	if v.Label != LabelTight {
		t.Fatalf("label %q, want tight: reasons %v", v.Label, v.Reasons)
	}
	for _, code := range []LimitCode{LimitGPUMemory, LimitCommit} {
		if l := limitOf(t, v, code); l.Status != StatusTight {
			t.Errorf("%s %q, want tight", code, l.Status)
		}
	}
	if l := limitOf(t, v, LimitWindowsRAM); l.Status != StatusPass {
		t.Errorf("windows_ram %q, want pass: the RAM holds only the part of FN-48", l.Status)
	}
	if v.Binding != LimitCommit {
		t.Errorf("binding %q, want commit_limit", v.Binding)
	}
	gpu := limitOf(t, v, LimitGPUMemory)
	if w := termOf(t, gpu, TermWeightsGPU); !w.Known || w.Bytes != 56422*mib || w.Soft {
		t.Errorf("weights_gpu %+v, want known 56422 MiB and not soft", w)
	}
	if kv := termOf(t, gpu, TermKVCache); !kv.Known || kv.Bytes != 126*1024*mib || !kv.Soft {
		t.Errorf("kv_cache %+v, want known 126 GiB and soft", kv)
	}
	if c := termOf(t, limitOf(t, v, LimitCommit), TermCommitCharge); !c.Soft {
		t.Errorf("commit_charge %+v, want soft", c)
	}
	if tier := termOf(t, limitOf(t, v, LimitLockedRAM), TermRAMTier); tier.Soft {
		t.Errorf("ram_tier of locked_ram %+v, want not soft", tier)
	}
	if v.StreamedBytes != 0 {
		t.Errorf("streamed %d, want 0", v.StreamedBytes)
	}
}

// TestGrowingCacheOtherPacksOfTheRead checks that two other packs of the read
// are not over. The read did not say whether these packs load, so the test pins
// only that their label is tight and that no limit is over.
func TestGrowingCacheOtherPacksOfTheRead(t *testing.T) {
	cases := []struct {
		name     string
		sizeMiB  int64
		kvLayers int64
	}{
		{"pack 1, 241.2 GiB, cache 80 GiB", 246989, 40},
		{"pack 8, 57.1 GiB, cache 10 GiB", 58470, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := loadedPack()
			in.Model = readPack(tc.sizeMiB, tc.kvLayers)
			v := evalChecked(t, in, testCoefficients())
			if v.Label != LabelTight {
				t.Fatalf("label %q, want tight: reasons %v", v.Label, v.Reasons)
			}
			for _, l := range v.Limits {
				if l.Status == StatusOver {
					t.Errorf("%s is over, want no limit over", l.Code)
				}
			}
		})
	}
}

// TestGrowingCacheKeepsRefusals checks that the terms that cannot be soft still
// refuse the load: a cache held from the start, weights above the share, and a
// load alone above the commit limit.
func TestGrowingCacheKeepsRefusals(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Input)
		limit  LimitCode
	}{
		{"the cache is held from the start (kv-pool full)", func(in *Input) {
			in.Settings.KVGrows = false
		}, LimitGPUMemory},
		{"the engine plan puts 100 GiB of weights on a 96 GiB share", func(in *Input) {
			in.Plan = &EnginePlan{GPUFree: true, WeightsGPUBytes: ptr(int64(102400 * mib))}
		}, LimitGPUMemory},
		{"the load alone passes a commit limit of 60 GiB", func(in *Input) {
			in.Machine.CommitLimitBytes = ptr(int64(61440 * mib))
		}, LimitCommit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := loadedPack()
			tc.change(&in)
			v := evalChecked(t, in, testCoefficients())
			if v.Label != LabelWillNotFit {
				t.Fatalf("label %q, want will_not_fit: reasons %v", v.Label, v.Reasons)
			}
			if l := limitOf(t, v, tc.limit); l.Status != StatusOver {
				t.Errorf("%s %q, want over", tc.limit, l.Status)
			}
		})
	}
}

// TestGrowingCacheUnknownWeightsStayUnknown checks that a pack without a size
// leaves its weights unknown, so no label says fits or streams.
func TestGrowingCacheUnknownWeightsStayUnknown(t *testing.T) {
	in := loadedPack()
	in.Model.SizeBytes = 0
	v := evalChecked(t, in, testCoefficients())
	if termOf(t, limitOf(t, v, LimitGPUMemory), TermWeightsGPU).Known {
		t.Errorf("weights_gpu is known, want unknown")
	}
	for _, l := range v.Wire(nil).Limits {
		for _, term := range l.Terms {
			if term.Code == apitypes.FitTermCode(TermWeightsGPU) && term.Bytes != nil {
				t.Errorf("weights_gpu on the wire has %d bytes, want null", *term.Bytes)
			}
		}
	}
	if v.Label == LabelFits || v.Label == LabelStreams {
		t.Errorf("label %q, want neither fits nor streams_from_disk", v.Label)
	}
}

// TestGrowingCacheContextIsNotRefused checks that the largest context of the
// loaded pack is the model's full context, not a refusal.
func TestGrowingCacheContextIsNotRefused(t *testing.T) {
	for _, cf := range LargestContext(loadedPack(), testCoefficients()) {
		if cf.Tokens != 1048576 {
			t.Errorf("context %d, want 1048576", cf.Tokens)
		}
		if cf.BoundBy != LimitModelContext {
			t.Errorf("bound by %q, want model_context", cf.BoundBy)
		}
		if cf.Reason != "" {
			t.Errorf("reason %q, want none", cf.Reason)
		}
	}
}
