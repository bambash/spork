package fit

import (
	"math"
	"testing"
)

// expertInput is llama.cpp with cpu-moe and the expert cache of the GPU share
// minus the 15,000 MiB reserve of the IQ1 quantization, on the 96 GB split.
func expertInput(set func(*Settings), m Model) Input {
	s := Settings{CPUMoE: true, ExpertCacheBytes: ptr(int64(83304 * mib)), MMap: ptr(true)}
	if set != nil {
		set(&s)
	}
	return Input{Engine: EngineLlamaCpp, Model: m, Settings: s, Machine: split96()}
}

// mlaCache returns the bytes of the cache of the keys and the values of the big
// model, for the tokens and the element types given.
func mlaCache(t testing.TB, tokens int64, k, v cacheType) int64 {
	t.Helper()
	b, ok := kvBytes(tokens, mlaGeometry(), k, v)
	if !ok {
		t.Fatalf("no cache bytes for %d tokens", tokens)
	}
	return b
}

// TestExpertHugeContextOffloadOn: with kv-offload on, a cache far above the
// reserve cannot lie inside it. The excess is added to the GPU sum, and the
// GPU limit is over. The load is not streams_from_disk.
func TestExpertHugeContextOffloadOn(t *testing.T) {
	const ctx = 100000000
	in := expertInput(func(s *Settings) {
		s.ContextTokens = ctx
		s.KType, s.VType = "f32", "f32"
	}, withContext(bigGGUF(), 8192))
	v := evalChecked(t, in, testCoefficients())
	if v.Label != LabelWillNotFit {
		t.Errorf("label %q, want will_not_fit", v.Label)
	}
	gpu := limitOf(t, v, LimitGPUMemory)
	if gpu.Status != StatusOver {
		t.Errorf("gpu_memory %q, want over", gpu.Status)
	}
	cache := mlaCache(t, ctx, cacheType{4, 1}, cacheType{4, 1})
	want := cache - 15000*mib
	if sf := termOf(t, gpu, TermKVCacheShortfall); !sf.Known || sf.Bytes != want {
		t.Errorf("kv_cache_shortfall %+v, want %d (the cache less the reserve)", sf, want)
	}
	if !hasReasonOf(v, ReasonKVCacheTooSmall) {
		t.Errorf("reasons %v lack kv_cache_too_small", v.Reasons)
	}
}

// TestExpertFitsReserveAboveDefault: a cache inside the reserve is at least
// tight when the launch context is above the default. At the default it passes.
func TestExpertFitsReserveAboveDefault(t *testing.T) {
	c := testCoefficients()
	m := withContext(bigGGUF(), 8192)

	above := evalChecked(t, expertInput(func(s *Settings) { s.ContextTokens = 16384 }, m), c)
	if above.Label != LabelTight {
		t.Errorf("above the default: label %q, want tight", above.Label)
	}
	if got := limitOf(t, above, LimitGPUMemory).Status; got != StatusTight {
		t.Errorf("above the default: gpu_memory %q, want tight", got)
	}
	if !hasReasonOf(above, ReasonKVInsideReserve) {
		t.Errorf("above the default: reasons %v lack kv_inside_reserve", above.Reasons)
	}

	atDefault := evalChecked(t, expertInput(func(s *Settings) { s.ContextTokens = 8192 }, m), c)
	if got := limitOf(t, atDefault, LimitGPUMemory).Status; got != StatusPass {
		t.Errorf("at the default: gpu_memory %q, want pass", got)
	}
	if atDefault.Label != LabelStreams {
		t.Errorf("at the default: label %q, want streams_from_disk", atDefault.Label)
	}
}

// TestExpertOffloadOffCountsRAM: with kv-offload off, the cache is a RAM term in
// the Windows RAM sum and in the commit sum, as in the plain path. The GPU sum
// is the expert cache and the reserve only.
func TestExpertOffloadOffCountsRAM(t *testing.T) {
	c := testCoefficients()
	off := func(s *Settings) { s.KVOffload = ptr(false) }
	m := withContext(bigGGUF(), 8192)

	v := evalChecked(t, expertInput(off, m), c)
	want := mlaCache(t, 8192, cacheType{2, 1}, cacheType{2, 1})
	if got := termOf(t, limitOf(t, v, LimitWindowsRAM), TermKVRAM); !got.Known || got.Bytes != want {
		t.Errorf("windows_ram kv_ram %+v, want %d", got, want)
	}
	commit := limitOf(t, v, LimitCommit)
	found := false
	for _, term := range commit.Terms {
		if term.Code == TermKVRAM && term.Bytes == want {
			found = true
		}
	}
	if !found {
		t.Errorf("commit_limit has no kv_ram of %d bytes: %+v", want, commit.Terms)
	}
	if got := limitOf(t, v, LimitGPUMemory).Status; got != StatusPass {
		t.Errorf("gpu_memory %q, want pass: the cache is in RAM", got)
	}

	// A huge context in RAM is over the Windows RAM, and the GPU is not the cause.
	huge := evalChecked(t, expertInput(func(s *Settings) {
		off(s)
		s.ContextTokens = 100000000
		s.KType, s.VType = "f32", "f32"
	}, m), c)
	if huge.Label != LabelWillNotFit {
		t.Errorf("huge context in RAM: label %q, want will_not_fit", huge.Label)
	}
	if got := limitOf(t, huge, LimitWindowsRAM).Status; got != StatusOver {
		t.Errorf("huge context in RAM: windows_ram %q, want over", got)
	}
}

// TestExpertUnknownGeometryIsUnknownGPU: with the geometry unknown, the cache is
// unknown, so the GPU limit is unknown and the label is not fits.
func TestExpertUnknownGeometryIsUnknownGPU(t *testing.T) {
	m := withContext(bigGGUF(), 8192)
	m.Geometry = Geometry{}
	v := evalChecked(t, expertInput(nil, m), testCoefficients())
	if got := limitOf(t, v, LimitGPUMemory).Status; got != StatusUnknown {
		t.Errorf("gpu_memory %q, want unknown", got)
	}
	if v.Label == LabelFits || v.Label == LabelStreams {
		t.Errorf("label %q with an unknown cache", v.Label)
	}
	if !hasReasonOf(v, ReasonKVGeometryUnknown) {
		t.Errorf("reasons %v lack kv_geometry_unknown", v.Reasons)
	}
}

// TestPartialSplitIsEstimate: the even split of the weights across layers is a
// rule of the fit model. A partial split marks the GPU and RAM weights as
// estimates. The full split keeps the setting source.
func TestPartialSplitIsEstimate(t *testing.T) {
	c := testCoefficients()
	split := func(n int) Verdict {
		return evalChecked(t, Input{Engine: EngineLlamaCpp, Model: withContext(bigGGUF(), 8192),
			Settings: Settings{GPULayers: intPtr(n)}, Machine: split96()}, c)
	}
	partial := split(20)
	if w := termOf(t, limitOf(t, partial, LimitGPUMemory), TermWeightsGPU); w.Source != SourceEstimate {
		t.Errorf("partial split: weights_gpu source %q, want estimate", w.Source)
	}
	if wr := termOf(t, limitOf(t, partial, LimitWindowsRAM), TermWeightsRAM); wr.Source != SourceEstimate {
		t.Errorf("partial split: weights_ram source %q, want estimate", wr.Source)
	}
	full := split(62)
	if w := termOf(t, limitOf(t, full, LimitGPUMemory), TermWeightsGPU); w.Source != SourceSetting {
		t.Errorf("full split: weights_gpu source %q, want setting", w.Source)
	}
}

// TestNegativeLayersUnknown: a negative n-gpu-layers is not unset. The placement
// of the weights is unknown, the reason is input_invalid, and the label is not fits.
func TestNegativeLayersUnknown(t *testing.T) {
	in := Input{Engine: EngineLlamaCpp, Model: withContext(bigGGUF(), 8192),
		Settings: Settings{GPULayers: intPtr(-1)}, Machine: split96()}
	v := evalChecked(t, in, testCoefficients())
	if termOf(t, limitOf(t, v, LimitGPUMemory), TermWeightsGPU).Known {
		t.Errorf("weights_gpu is known for a negative layer count")
	}
	if termOf(t, limitOf(t, v, LimitWindowsRAM), TermWeightsRAM).Known {
		t.Errorf("weights_ram is known for a negative layer count")
	}
	if !hasReasonOf(v, ReasonInputInvalid) {
		t.Errorf("reasons %v lack input_invalid", v.Reasons)
	}
	if v.Label == LabelFits || v.Label == LabelStreams {
		t.Errorf("label %q for a negative layer count", v.Label)
	}
}

// TestInvalidUtilizationUnknown: a vLLM utilization that is out of range makes
// the GPU capacity unknown. It does not fall back to the default.
func TestInvalidUtilizationUnknown(t *testing.T) {
	for _, u := range []float64{1.5, -0.5, math.NaN()} {
		in := Input{Engine: EngineVLLM, Model: fp8Safetensors(), Machine: split96(),
			Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8", GPUMemoryUtilization: u}}
		v := evalChecked(t, in, testCoefficients())
		if got := limitOf(t, v, LimitGPUMemory).Status; got != StatusUnknown {
			t.Errorf("utilization %v: gpu_memory %q, want unknown", u, got)
		}
		if !hasReasonOf(v, ReasonInputInvalid) {
			t.Errorf("utilization %v: reasons %v lack input_invalid", u, v.Reasons)
		}
		if v.Label == LabelFits || v.Label == LabelStreams {
			t.Errorf("utilization %v: label %q", u, v.Label)
		}
	}
}

// TestLargestContextExpertModeNoAnswer: the expert-cache mode keeps its no answer,
// with kv_inside_reserve, at any cache type.
func TestLargestContextExpertModeNoAnswer(t *testing.T) {
	in := expertInput(nil, withContext(bigGGUF(), 8192))
	for _, cf := range LargestContext(in, testCoefficients()) {
		if cf.Tokens != 0 || cf.Reason != ReasonKVInsideReserve {
			t.Errorf("%s: %d tokens, reason %q; want no answer with kv_inside_reserve", cf.KType, cf.Tokens, cf.Reason)
		}
	}
}

// TestExpertCacheAboveReserveSmallerCacheTight: the expert cache is the share less
// 30,000 MiB, so the GPU sum of 5,000 MiB of excess stays below the share. The
// reserve of 15,000 MiB is measured to hold the cache, not the other contents, so
// a cache above it is at least tight even when the sum passes the share.
func TestExpertCacheAboveReserveSmallerCacheTight(t *testing.T) {
	const share = 98304
	// 1,024,000 tokens of 10 layers, 2 heads and 256 dims at 2 bytes: 20,000 MiB.
	m := withContext(bigGGUF(), 8192)
	m.Geometry = moeGeometry()
	in := Input{Engine: EngineLlamaCpp, Model: m, Machine: split96(), Settings: Settings{
		CPUMoE: true, ExpertCacheBytes: ptr(int64((share - 30000) * mib)), MMap: ptr(true),
		ContextTokens: 1024000,
	}}
	v := evalChecked(t, in, testCoefficients())
	if v.Label != LabelTight {
		t.Errorf("label %q, want tight", v.Label)
	}
	gpu := limitOf(t, v, LimitGPUMemory)
	if gpu.Status != StatusTight {
		t.Errorf("gpu_memory %q, want tight", gpu.Status)
	}
	if sf := termOf(t, gpu, TermKVCacheShortfall); !sf.Known || sf.Bytes != 5000*mib {
		t.Errorf("kv_cache_shortfall %+v, want 5,000 MiB", sf)
	}
	if !hasReasonOf(v, ReasonKVCacheTooSmall) {
		t.Errorf("reasons %v lack kv_cache_too_small", v.Reasons)
	}
}
