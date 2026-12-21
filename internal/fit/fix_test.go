package fit

import (
	"encoding/json"
	"testing"
)

// termOf returns the term with the code of a limit. It fails the test when the
// limit has no such term.
func termOf(t testing.TB, l Limit, code TermCode) Term {
	t.Helper()
	for _, term := range l.Terms {
		if term.Code == code {
			return term
		}
	}
	t.Fatalf("%s has no term %q", l.Code, code)
	return Term{}
}

// TestCPUMoEWithoutCacheIsUnknown: cpu-moe with no expert cache keeps the expert
// weights in RAM. The model facts do not give their share, so the GPU and RAM
// weights are unknown and the label is tight, never fits.
func TestCPUMoEWithoutCacheIsUnknown(t *testing.T) {
	in := Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{CPUMoE: true, ContextTokens: 8192}, Machine: split96()}
	v := evalChecked(t, in, testCoefficients())
	if v.Label != LabelTight {
		t.Errorf("label %q, want tight", v.Label)
	}
	if !hasReasonOf(v, ReasonExpertShareUnknown) {
		t.Errorf("reasons %v lack expert_share_unknown", v.Reasons)
	}
	if termOf(t, limitOf(t, v, LimitGPUMemory), TermWeightsGPU).Known {
		t.Errorf("weights_gpu is known; the expert share is not")
	}
	if termOf(t, limitOf(t, v, LimitWindowsRAM), TermWeightsRAM).Known {
		t.Errorf("weights_ram is known; the expert share is not")
	}
}

// TestLargestContextUncappedBasalt: an uncapped Basalt load is tight for a reason
// that does not depend on the context. The answer is the largest context whose
// label is not will_not_fit, so it is not 0 tokens.
func TestLargestContextUncappedBasalt(t *testing.T) {
	in := Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(0), Machine: split96()}
	cfs := LargestContext(in, testCoefficients())
	if len(cfs) == 0 {
		t.Fatal("no cache types")
	}
	for _, cf := range cfs {
		if cf.Tokens == 0 {
			t.Errorf("%s: no answer, but a tight load has a context that is not will_not_fit", cf.KType)
		}
		if cf.Label != LabelTight {
			t.Errorf("%s: label %q at the answer, want tight", cf.KType, cf.Label)
		}
	}
}

// TestLargestContextNoAnswerNamesWhy: with a RAM cap that fails at every context,
// no context answers, and the answer names why: the binding limit does not
// depend on the context.
func TestLargestContextNoAnswerNamesWhy(t *testing.T) {
	in := Input{Engine: EngineBasalt, Model: bigPack(), Settings: basaltCap(12), Machine: split96()}
	cfs := LargestContext(in, testCoefficients())
	for _, cf := range cfs {
		if cf.Tokens != 0 {
			t.Errorf("%s: answer %d, want none", cf.KType, cf.Tokens)
		}
		if cf.Reason != ReasonLimitIgnoresContext {
			t.Errorf("%s: reason %q, want %q", cf.KType, cf.Reason, ReasonLimitIgnoresContext)
		}
		if cf.Label != LabelWillNotFit {
			t.Errorf("%s: label %q, want will_not_fit", cf.KType, cf.Label)
		}
	}
}

// TestVLLMFixedKVTooSmall: a fixed KV cache smaller than the model length needs
// makes the GPU limit over. The trail shows the fixed bytes and the shortfall,
// which together are the need.
func TestVLLMFixedKVTooSmall(t *testing.T) {
	in := Input{Engine: EngineVLLM, Model: fp8Safetensors(), Machine: split96(),
		Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8", KVCacheBytes: ptr(int64(64 * mib))}}
	v := evalChecked(t, in, testCoefficients())
	gpu := limitOf(t, v, LimitGPUMemory)
	if gpu.Status != StatusOver {
		t.Errorf("gpu_memory %q, want over", gpu.Status)
	}
	if !hasReasonOf(v, ReasonKVCacheTooSmall) {
		t.Errorf("reasons %v lack kv_cache_too_small", v.Reasons)
	}
	if kv := termOf(t, gpu, TermKVCache); !kv.Known || kv.Bytes != 64*mib {
		t.Errorf("kv_cache %+v, want the fixed 64 MiB", kv)
	}
	if sf := termOf(t, gpu, TermKVCacheShortfall); !sf.Known || sf.Bytes != 576*mib {
		t.Errorf("kv_cache_shortfall %+v, want 576 MiB (the 640 MiB need less the fixed 64 MiB)", sf)
	}
	if v.Label != LabelWillNotFit {
		t.Errorf("label %q, want will_not_fit", v.Label)
	}
}

// TestVLLMFixedKVUnknownGeometry: with the geometry unknown the need is unknown,
// and the fixed bytes are the known term of the cache.
func TestVLLMFixedKVUnknownGeometry(t *testing.T) {
	m := fp8Safetensors()
	m.Geometry = Geometry{}
	in := Input{Engine: EngineVLLM, Model: m, Machine: split96(),
		Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8", KVCacheBytes: ptr(int64(64 * mib))}}
	v := evalChecked(t, in, testCoefficients())
	gpu := limitOf(t, v, LimitGPUMemory)
	if kv := termOf(t, gpu, TermKVCache); !kv.Known || kv.Bytes != 64*mib {
		t.Errorf("kv_cache %+v, want the fixed 64 MiB as the known term", kv)
	}
	if sf := termOf(t, gpu, TermKVCacheShortfall); sf.Known {
		t.Errorf("kv_cache_shortfall %+v, want unknown: the need is not known", sf)
	}
	if got := gpu.Status; got != StatusUnknown {
		t.Errorf("gpu_memory %q, want unknown", got)
	}
	if v.Label == LabelFits {
		t.Errorf("label fits with an unknown need")
	}
}

// TestGPULayersZeroIsASetting: n-gpu-layers 0 puts every weight off the GPU. Only
// a nil pointer is unset.
func TestGPULayersZeroIsASetting(t *testing.T) {
	in := Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Machine: split96(),
		Settings: Settings{GPULayers: intPtr(0), ContextTokens: 8192}}
	v := evalChecked(t, in, testCoefficients())
	w := termOf(t, limitOf(t, v, LimitGPUMemory), TermWeightsGPU)
	if !w.Known || w.Bytes != 0 {
		t.Errorf("weights_gpu %+v, want known 0", w)
	}
	if hasReasonOf(v, ReasonInputInvalid) {
		t.Errorf("reasons %v: 0 is a setting, not an invalid input", v.Reasons)
	}
	neg := in
	neg.Settings.GPULayers = intPtr(-1)
	nv := evalChecked(t, neg, testCoefficients())
	if !hasReasonOf(nv, ReasonInputInvalid) {
		t.Errorf("negative layers: reasons %v lack input_invalid", nv.Reasons)
	}
}

// TestCommitKeepsKnownParts: a commit sum with an unknown part still counts the
// known parts. Here the known parts alone are above the commit limit.
func TestCommitKeepsKnownParts(t *testing.T) {
	m := split96()
	m.CommitChargeBytes = ptr(int64(0))
	m.CommitLimitBytes = ptr(int64(3000 * mib))
	// The geometry is unknown, so the KV cache and the weights on the GPU are
	// unknown. The engine overhead of 2,048 MiB is known, and so is the engine
	// process of 2,048 MiB in RAM. Together they are 4,096 MiB, above 3,000 MiB.
	m0 := fp8Pack()
	m0.Geometry = Geometry{}
	in := Input{Engine: EngineBasalt, Model: m0, Settings: basaltCap(0), Machine: m}
	v := evalChecked(t, in, testCoefficients())
	commit := limitOf(t, v, LimitCommit)
	if commit.Status != StatusOver {
		t.Errorf("commit_limit %q with known parts above the limit, want over (sum %d)", commit.Status, commit.SumBytes)
	}
}

// TestEveryUnknownHasReason: every verdict of the table, the grid and the
// never-panics inputs that has an unknown term or limit lists a reason.
func TestEveryUnknownHasReason(t *testing.T) {
	c := testCoefficients()
	cases := map[string]Input{}
	for _, r := range recordedRows() {
		cases["row "+r.name] = r.in
	}
	for i, g := range grid(98304) {
		cases["grid "+g.name+" "+string(rune('a'+i))] = g.in
	}
	noSize := Input{Engine: EngineBasalt, Model: Model{Format: "pack", Geometry: moeGeometry()}, Settings: basaltCap(8), Machine: split96()}
	cases["model size 0"] = noSize
	nilCharge := split96()
	nilCharge.CommitChargeBytes = nil
	cases["nil commit charge"] = Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: nilCharge}
	for name, in := range weirdInputs() {
		cases["weird "+name] = in
	}
	for name, in := range cases {
		v := Evaluate(in, c)
		unknownAny := false
		for _, l := range v.Limits {
			if l.Status == StatusUnknown {
				unknownAny = true
			}
			for _, term := range l.Terms {
				if !term.Known {
					unknownAny = true
				}
			}
		}
		if unknownAny && len(v.Reasons) == 0 {
			t.Errorf("%s: an unknown term or limit and no reason", name)
		}
	}
}

// TestUtilizationFloors: vLLM's utilization is cut to thousandths by flooring,
// so 0.9199999 is 919, not 920.
func TestUtilizationFloors(t *testing.T) {
	c := testCoefficients()
	for u, want := range map[float64]int64{0.92: 920, 0.9199999: 919, 0.5: 500, 1: 1000, 0.0015: 1} {
		st := newState(Input{Engine: EngineVLLM, Machine: split96(), Settings: Settings{GPUMemoryUtilization: u}}, c)
		if st.utilPerMill != want {
			t.Errorf("utilization %v: %d thousandths, want %d", u, st.utilPerMill, want)
		}
	}
}

// TestLockedBandSplitUntested: page-lock points are measured between 29 and 48
// GiB of Windows RAM. Outside that band a load that the rule passes is tight.
func TestLockedBandSplitUntested(t *testing.T) {
	m := split96()
	m.WindowsRAMBytes = 60000 * mib
	in := Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: m}
	v := evalChecked(t, in, testCoefficients())
	l := limitOf(t, v, LimitLockedRAM)
	if l.Status != StatusTight {
		t.Errorf("locked_ram %q outside the band, want tight", l.Status)
	}
	if !hasReasonOf(v, ReasonSplitUntested) {
		t.Errorf("reasons %v lack split_untested", v.Reasons)
	}
}

// TestLockedBandNoLockedTermNoReason: an engine with no locked term does not
// report the split, because its locked limit has no sum to test.
func TestLockedBandNoLockedTermNoReason(t *testing.T) {
	m := split96()
	m.WindowsRAMBytes = 60000 * mib
	in := Input{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192, GPULayers: intPtr(20)}, Machine: m}
	v := evalChecked(t, in, testCoefficients())
	if hasReasonOf(v, ReasonSplitUntested) {
		t.Errorf("reasons %v report split_untested for an engine with no locked term", v.Reasons)
	}
	if got := limitOf(t, v, LimitLockedRAM).Status; got != StatusPass {
		t.Errorf("locked_ram %q, want pass", got)
	}
}

// TestValidateRefusesUnknownEngine: a table with an engine outside the three is
// refused.
func TestValidateRefusesUnknownEngine(t *testing.T) {
	c := cloneCoefficients(testCoefficients())
	// A llama.cpp-shaped entry is valid in every field but the name, so the name
	// is the only reason for the refusal.
	extra := llamaCoefficients()
	extra.Engine = "nope"
	c.Engines = append(c.Engines, extra)
	if err := c.Validate(); err == nil {
		t.Errorf("Validate accepted engine %q", extra.Engine)
	}
}

// TestUnknownEngineIsInputInvalid: an engine name outside the three is an invalid
// input, and it never takes the vLLM path.
func TestUnknownEngineIsInputInvalid(t *testing.T) {
	v := Evaluate(Input{Engine: "nope", Model: fp4Pack(), Machine: split96()}, testCoefficients())
	if !hasReasonOf(v, ReasonInputInvalid) {
		t.Errorf("reasons %v lack input_invalid", v.Reasons)
	}
	if v.Label != LabelTight {
		t.Errorf("label %q, want tight", v.Label)
	}
}

// TestGeometryReadsJSONNumber: a json.Number that is a whole number is read; one
// that is not is 0.
func TestGeometryReadsJSONNumber(t *testing.T) {
	g := GeometryFromGGUF("example", map[string]any{
		"example.block_count":             json.Number("10"),
		"example.attention.head_count_kv": json.Number("2.5"),
		"example.attention.key_length":    json.Number("256"),
		"example.attention.value_length":  json.Number("256"),
	})
	if g.Layers != 10 || g.KVHeads != 0 || g.KeyDim != 256 {
		t.Errorf("GeometryFromGGUF = %+v, want layers 10, heads 0, key dim 256", g)
	}
	c := GeometryFromConfig(map[string]any{
		"num_hidden_layers":   json.Number("61"),
		"num_key_value_heads": json.Number("1e2"),
		"head_dim":            json.Number("128"),
	})
	if c.Layers != 61 || c.KVHeads != 0 || c.KeyDim != 128 {
		t.Errorf("GeometryFromConfig = %+v, want layers 61, heads 0, key dim 128", c)
	}
}

// TestFN07CommitBoundary: the note says a 96 GB share needs a page file of at
// least 98,304 MB, or loads fail with free GPU memory. The commit limit is the
// RAM that Windows sees plus the page file. The load is row 1.
func TestFN07CommitBoundary(t *testing.T) {
	c := testCoefficients()
	const ram = 31222
	for _, tc := range []struct {
		name       string
		pageFile   int64
		label      Label
		commit     Status
		pageReason bool
	}{
		// The arithmetic passes here, and the page file is below the share, so
		// the commit limit is tight and the load is tight.
		{"page file 81,920 MiB, below the share (FN-07)", 81920, LabelTight, StatusTight, true},
		// The page file equals the share: no page-file reason, and the arithmetic decides.
		{"page file 98,304 MiB, equal to the share (FN-07 minimum)", 98304, LabelFits, StatusPass, false},
		{"page file 16,384 MiB, loads fail (FN-07)", 16384, LabelWillNotFit, StatusOver, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := split96()
			m.CommitLimitBytes = ptr((ram + tc.pageFile) * mib)
			in := Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(8), Machine: m}
			in.Settings.KType, in.Settings.VType = "int8", "int8"
			in.Settings.ContextTokens = 1048576
			v := evalChecked(t, in, c)
			if v.Label != tc.label {
				t.Errorf("label %q, want %q", v.Label, tc.label)
			}
			commit := limitOf(t, v, LimitCommit)
			if commit.Status != tc.commit {
				t.Errorf("commit_limit %q, want %q", commit.Status, tc.commit)
			}
			if got := hasReasonOf(v, ReasonPageFileBelowShare); got != tc.pageReason {
				t.Errorf("page_file_below_share present %v, want %v", got, tc.pageReason)
			}
		})
	}
}

// TestLargestContextWithContextSet: a context setting does not stop the search
// for llama.cpp or vLLM. The answer is found, and it is the edge.
func TestLargestContextWithContextSet(t *testing.T) {
	c := testCoefficients()
	ins := []Input{
		{Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{ContextTokens: 8192, GPULayers: intPtr(20)}, Machine: split96()},
		{Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8"}, Machine: split96()},
	}
	for _, in := range ins {
		cfs := LargestContext(in, c)
		if len(cfs) == 0 {
			t.Fatalf("%s: no cache types", in.Engine)
		}
		for _, cf := range cfs {
			if cf.Tokens == 0 {
				t.Errorf("%s/%s: no answer with a context set", in.Engine, cf.KType)
				continue
			}
			probe := in
			probe.Settings.KType, probe.Settings.VType = cf.KType, cf.KType
			probe.Settings.ContextTokens = cf.Tokens
			if got := Evaluate(probe, c).Label; got != cf.Label {
				t.Errorf("%s/%s: label %q at the answer, want %q", in.Engine, cf.KType, got, cf.Label)
			}
			if cf.BoundBy == LimitModelContext || cf.BoundBy == LimitSettingsContext {
				continue
			}
			probe.Settings.ContextTokens = cf.Tokens + contextStep
			if got := Evaluate(probe, c).Label; got != LabelWillNotFit {
				t.Errorf("%s/%s: label %q one step above the answer, want will_not_fit", in.Engine, cf.KType, got)
			}
		}
	}
}

// TestLargestContextSettingsStops: a model that states no context stops the
// search at the settings context, and the answer names that context.
func TestLargestContextSettingsStops(t *testing.T) {
	huge := Machine{
		GPUShareBytes:     int64(1) << 40,
		WindowsRAMBytes:   int64(1) << 40,
		AvailableRAMBytes: ptr(int64(1) << 40),
		CommitChargeBytes: ptr(int64(0)),
		CommitLimitBytes:  ptr(int64(1) << 42),
		DiskFreeBytes:     ptr(int64(1) << 42),
	}
	m := fp4Pack()
	m.ContextTokens = 0
	in := Input{Engine: EngineBasalt, Model: m, Settings: basaltCap(8), Machine: huge}
	in.Settings.ContextTokens = 65536
	cfs := LargestContext(in, testCoefficients())
	if len(cfs) == 0 {
		t.Fatal("no cache types")
	}
	for _, cf := range cfs {
		if cf.BoundBy != LimitSettingsContext || cf.Tokens != 65536 {
			t.Errorf("%s: %d tokens by %q, want 65536 by settings_context", cf.KType, cf.Tokens, cf.BoundBy)
		}
	}
}
