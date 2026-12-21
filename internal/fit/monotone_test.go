package fit

import (
	"fmt"
	"testing"
)

// rank orders the labels from the best (0) to the worst.
func rank(l Label) int {
	switch l {
	case LabelFits:
		return 0
	case LabelStreams:
		return 1
	case LabelTight:
		return 2
	}
	return 3
}

// gridCase is one load of the direction grid.
type gridCase struct {
	name string
	in   Input
}

// unlimitedCommit is a commit limit far above any sum of the grid. The
// direction tests check the GPU and RAM terms, and the commit limit is
// tested on its own. A bigger GPU share or context makes more GPU allocations,
// so with a limit in reach the commit term would move the label the other way.
var unlimitedCommit = ptr(int64(1) << 42)

// gridMachine returns a machine with the given GPU share in MiB and the Windows
// RAM of split96, with an unlimited commit limit.
func gridMachine(shareMiB int64) Machine {
	m := split96()
	m.GPUShareBytes = shareMiB * mib
	m.CommitLimitBytes = unlimitedCommit
	return m
}

// grid returns the loads of the direction tests, at one GPU share and one
// context. The context is a setting, or the model's stated context when the
// engine has no setting for it.
func grid(shareMiB int64) []gridCase {
	m := gridMachine(shareMiB)
	basaltResident := Settings{ContextTokens: 8192, KVResidentTokens: 4096, ResidentBudgetBytes: ptr(int64(8 * 1024 * mib))}
	basaltGrows := basaltCap(8)
	basaltGrows.KVGrows = true
	basaltF32 := Settings{ContextTokens: 8192, KType: "f32", VType: "f32", ResidentBudgetBytes: ptr(int64(10 * 1024 * mib))}
	return []gridCase{
		{"basalt fp4, no cap", Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{}, Machine: m}},
		{"basalt fp8, cap 8", Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(8), Machine: m}},
		{"basalt big, cap 8", Input{Engine: EngineBasalt, Model: bigPack(), Settings: basaltCap(8), Machine: m}},
		{"basalt big, cap 16, resident kv", Input{Engine: EngineBasalt, Model: bigPack(), Settings: basaltResident, Machine: m}},
		{"basalt fp8, cap 8, cache grows", Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltGrows, Machine: m}},
		{"basalt fp8, cap 10, kv f32", Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltF32, Machine: m}},
		{"llama big gguf, layers unset", Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192}, Machine: m}},
		{"llama big gguf, expert cache 80 GiB", Input{Engine: EngineLlamaCpp, Model: withContext(bigGGUF(), 8192),
			Settings: Settings{CPUMoE: true, ExpertCacheBytes: ptr(int64(80 * 1024 * mib)), MMap: ptr(true)}, Machine: m}},
		{"llama big gguf, gpu layers 20", Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192, GPULayers: intPtr(20)}, Machine: m}},
		{"llama big gguf, mmap off", Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192, MMap: ptr(false)}, Machine: m}},
		{"llama big gguf, kv offload off", Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192, KVOffload: ptr(false)}, Machine: m}},
		{"vllm safetensors, max-model-len 65536", Input{Engine: EngineVLLM, Model: fp8Safetensors(),
			Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8"}, Machine: m}},
		{"vllm safetensors, fixed kv cache", Input{Engine: EngineVLLM, Model: fp8Safetensors(),
			Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8", KVCacheBytes: ptr(int64(8 * 1024 * mib))}, Machine: m}},
	}
}

// TestMoreShareNeverWorse checks that a larger GPU share never gives a worse
// label, for each load of the grid, with the Windows RAM fixed.
func TestMoreShareNeverWorse(t *testing.T) {
	c := testCoefficients()
	shares := []int64{64, 72, 80, 88, 96, 104, 112}
	for i := range grid(shares[0]) {
		var prev Verdict
		for j, share := range shares {
			gc := grid(share)[i]
			v := evalChecked(t, gc.in, c)
			if j > 0 && rank(v.Label) > rank(prev.Label) {
				t.Errorf("%s: share %d GiB gives %q, worse than %q at %d GiB",
					gc.name, share, v.Label, prev.Label, shares[j-1])
			}
			prev = v
		}
	}
}

// TestShareTradesWithRAM checks that the RAM limits keep their status across the
// GPU shares for these Basalt loads. The locked-RAM limit counts the cap, and the
// Windows RAM counts at most the cap. When gpu_memory binds at the smaller share,
// a larger share never gives a worse label.
func TestShareTradesWithRAM(t *testing.T) {
	c := testCoefficients()
	shares := []int64{64, 80, 96, 112}
	for _, model := range []struct {
		name string
		m    Model
		s    Settings
	}{
		{"fp8, cap 8", fp8Pack(), basaltCap(8)},
		{"big, cap 8", bigPack(), basaltCap(8)},
		{"big, cap 16", bigPack(), basaltCap(16)},
		{"fp4, no cap", fp4Pack(), Settings{}},
	} {
		var prev Verdict
		for j, share := range shares {
			in := Input{Engine: EngineBasalt, Model: model.m, Settings: model.s, Machine: gridMachine(share)}
			v := evalChecked(t, in, c)
			if j > 0 {
				for _, code := range []LimitCode{LimitWindowsRAM, LimitLockedRAM} {
					if a, b := limitOf(t, prev, code).Status, limitOf(t, v, code).Status; a != b {
						t.Errorf("%s: %s is %q at %d GiB and %q at %d GiB",
							model.name, code, a, shares[j-1], b, share)
					}
				}
				if prev.Binding == LimitGPUMemory && rank(v.Label) > rank(prev.Label) {
					t.Errorf("%s: share %d GiB gives %q, worse than %q at %d GiB",
						model.name, share, v.Label, prev.Label, shares[j-1])
				}
			}
			prev = v
		}
	}
}

// TestLongerContextNeverBetter checks that a longer context never gives a better
// label, for each load of the grid, at a fixed machine.
func TestLongerContextNeverBetter(t *testing.T) {
	c := testCoefficients()
	contexts := []int64{4096, 8192, 32768, 65536, 262144, 1048576}
	for i := range grid(96 * 1024) {
		var prev Verdict
		for j, ctx := range contexts {
			gc := grid(96 * 1024)[i]
			gc.in.Settings.ContextTokens = ctx
			v := evalChecked(t, gc.in, c)
			if j > 0 && rank(v.Label) < rank(prev.Label) {
				t.Errorf("%s: context %d gives %q, better than %q at %d tokens",
					gc.name, ctx, v.Label, prev.Label, contexts[j-1])
			}
			prev = v
		}
	}
}

// TestTrailSums checks the arithmetic of every verdict that the grid and the
// recorded cases produce, with a set of machines that includes the empty
// machine and the unread readings.
func TestTrailSums(t *testing.T) {
	c := testCoefficients()
	machines := map[string]Machine{
		"split96": split96(),
		"split80": split80(),
		"empty":   {},
	}
	for name, m := range machines {
		for _, gc := range grid(98304) {
			t.Run(fmt.Sprintf("%s/%s", name, gc.name), func(t *testing.T) {
				in := gc.in
				in.Machine = m
				evalChecked(t, in, c)
			})
		}
	}
	for _, row := range recordedRows() {
		evalChecked(t, row.in, c)
	}
}

// TestMoreCommitNeverWorse checks that a larger commit limit never gives a worse
// label, across the page-file boundary: the rule makes a page file below the
// share tight, and a page file at the share is not tight by that rule.
func TestMoreCommitNeverWorse(t *testing.T) {
	c := testCoefficients()
	const winRAM = 31222
	const share = 98304
	for i := range grid(share) {
		var prev Verdict
		for j, pageFile := range []int64{16384, 49152, 81920, 98303, 98304, 110000, 150000} {
			gc := grid(share)[i]
			m := gridMachine(share)
			m.WindowsRAMBytes = winRAM * mib
			m.CommitLimitBytes = ptr((winRAM + pageFile) * mib)
			gc.in.Machine = m
			v := evalChecked(t, gc.in, c)
			if j > 0 && rank(v.Label) > rank(prev.Label) {
				t.Errorf("%s: page file %d MiB gives %q, worse than %q at a smaller page file",
					gc.name, pageFile, v.Label, prev.Label)
			}
			prev = v
		}
	}
}
