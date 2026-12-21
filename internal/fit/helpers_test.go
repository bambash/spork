package fit

import (
	"math"
	"math/big"
	"testing"
)

// testCoefficients returns the coefficient table that the tests use. The numbers
// are the reference numbers of the fit model. Each one names its field note, or says it is an
// estimate that a measurement has not yet backed.
func testCoefficients() Coefficients {
	return Coefficients{
		SchemaVersion: 1,
		Version:       1,
		// estimate, to be measured
		TightMargin: TightMargin{PerMille: 50, Provenance: Provenance{Estimate: true}},
		LockedRAMPoints: []LockedPoint{
			{WindowsRAMMiB: 31222, LockedMiB: 8192, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31222, LockedMiB: 12288, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31222, LockedMiB: 16384, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 10240, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 16384, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 20480, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31232, LockedMiB: 8499, Loaded: true, FieldNote: "FN-08"},
			{WindowsRAMMiB: 31232, LockedMiB: 13004, Loaded: false, FieldNote: "FN-08"},
		},
		Engines: []EngineCoefficients{basaltCoefficients(), llamaCoefficients(), vllmCoefficients()},
	}
}

func basaltCoefficients() EngineCoefficients {
	return EngineCoefficients{
		Engine: EngineBasalt,
		// FN-39 records 2048 MiB as the working value. The margin is an estimate.
		GPUOverheadMiB:   Coefficient{Value: 2048, Provenance: Provenance{FieldNote: "FN-39", Estimate: true}},
		EngineProcessMiB: Coefficient{Value: 2048, Provenance: Provenance{Estimate: true}},
		RAMFloorMiB:      Coefficient{Value: 2048, Provenance: Provenance{Source: "Basalt schema default of ram-reserve-mib"}},
		EngineCacheMiB:   Coefficient{Value: 0, Provenance: Provenance{Source: "No cache known"}},
		// The Basalt schema default of max-context.
		DefaultContextTokens: 8192,
		DefaultMaxRunning:    1,
		DefaultKVType:        "fp16",
		KVTypes: []CacheType{
			{Name: "fp16", Num: 2, Den: 1, Provenance: Provenance{Source: "Basalt schema help of kv"}},
			{Name: "int8", Num: 1, Den: 1, Provenance: Provenance{Source: "Basalt schema help of kv"}},
			{Name: "fp8", Num: 1, Den: 1, Provenance: Provenance{Estimate: true}},
			{Name: "nvfp4", Num: 9, Den: 16, Provenance: Provenance{Estimate: true}},
			{Name: "f32", Num: 4, Den: 1, Provenance: Provenance{Estimate: true}},
		},
	}
}

func llamaCoefficients() EngineCoefficients {
	return EngineCoefficients{
		Engine:           EngineLlamaCpp,
		GPUOverheadMiB:   Coefficient{Value: 2048, Provenance: Provenance{Estimate: true}},
		EngineProcessMiB: Coefficient{Value: 512, Provenance: Provenance{Estimate: true}},
		RAMFloorMiB:      Coefficient{Value: 0, Provenance: Provenance{Source: "llama.cpp keeps no floor"}},
		EngineCacheMiB:   Coefficient{Value: 0, Provenance: Provenance{Source: "No cache known"}},
		DefaultKVType:    "f16",
		KVTypes: []CacheType{
			{Name: "f16", Num: 2, Den: 1, Provenance: Provenance{Source: "GGML block size"}},
			{Name: "bf16", Num: 2, Den: 1, Provenance: Provenance{Source: "GGML block size"}},
			{Name: "f32", Num: 4, Den: 1, Provenance: Provenance{Source: "GGML block size"}},
			{Name: "q8_0", Num: 34, Den: 32, Provenance: Provenance{Source: "GGML block size"}},
			{Name: "q4_0", Num: 18, Den: 32, Provenance: Provenance{Source: "GGML block size"}},
		},
		ExpertCacheReserves: []ExpertReserve{
			{QuantPrefixes: []string{"IQ1", "TQ1"}, ReserveMiB: 15000, FieldNote: "FN-51"},
			{QuantPrefixes: []string{"IQ2", "Q2"}, ReserveMiB: 18000, FieldNote: "FN-51"},
		},
	}
}

func vllmCoefficients() EngineCoefficients {
	return EngineCoefficients{
		Engine: EngineVLLM,
		// estimate, to be measured
		GPUOverheadMiB:   Coefficient{Value: 4096, Provenance: Provenance{Estimate: true}},
		EngineProcessMiB: Coefficient{Value: 4096, Provenance: Provenance{Estimate: true}},
		RAMFloorMiB:      Coefficient{Value: 0, Provenance: Provenance{Source: "vLLM keeps no floor"}},
		// FN-64: about 29 GB per checkpoint, rounded up to whole GiB.
		EngineCacheMiB:               Coefficient{Value: 29696, Provenance: Provenance{FieldNote: "FN-64"}},
		DefaultKVType:                "auto",
		GPUMemoryUtilizationPerMille: 920,
		KVTypes: []CacheType{
			{Name: "bfloat16", Num: 2, Den: 1, Provenance: Provenance{Source: "vLLM cache dtype"}},
			{Name: "fp8", Num: 1, Den: 1, Provenance: Provenance{Source: "vLLM cache dtype"}},
			{Name: "auto", Num: 2, Den: 1, Provenance: Provenance{Estimate: true}},
		},
	}
}

// machines. Sizes are in MiB, and they are the reference values of the tests.

// split96 is a machine with a 96 GB GPU share. Windows sees 30.49 GiB.
func split96() Machine {
	return Machine{
		GPUShareBytes:     98304 * mib,
		WindowsRAMBytes:   31222 * mib,
		AvailableRAMBytes: ptr(int64(20480 * mib)),
		CommitChargeBytes: ptr(int64(10240 * mib)),
		CommitLimitBytes:  ptr(int64(129526 * mib)),
		DiskFreeBytes:     ptr(int64(512000 * mib)),
	}
}

// split80 is a machine with an 80 GB GPU share. Windows sees 46.49 GiB.
func split80() Machine {
	return Machine{
		GPUShareBytes:     81920 * mib,
		WindowsRAMBytes:   47606 * mib,
		AvailableRAMBytes: ptr(int64(34816 * mib)),
		CommitChargeBytes: ptr(int64(10240 * mib)),
		CommitLimitBytes:  ptr(int64(145910 * mib)),
		DiskFreeBytes:     ptr(int64(512000 * mib)),
	}
}

// Models. The names are invented. The sizes come from the field notes where
// they record one.

// fp4Pack is a 20,070 MiB pack, 19.6 GiB, from the reference speeds.
func fp4Pack() Model {
	return Model{Format: "pack", SizeBytes: 20070 * mib, OnDisk: true, Quant: "NVFP4", Geometry: moeGeometry()}
}

// fp8Pack is a 63,386 MiB pack, 61.9 GB, from FN-46.
func fp8Pack() Model {
	return Model{Format: "pack", SizeBytes: 63386 * mib, OnDisk: true, Quant: "MXFP8", Geometry: moeGeometry()}
}

// bigPack is a 112,640 MiB pack that is larger than the GPU share. The size is
// invented, and the geometry is MLA.
func bigPack() Model {
	return Model{Format: "pack", SizeBytes: 112640 * mib, OnDisk: true, Quant: "IQ1_M", Geometry: mlaGeometry()}
}

// fp8Safetensors is a 36,864 MiB checkpoint. The size is invented.
func fp8Safetensors() Model {
	return Model{Format: "safetensors", SizeBytes: 36864 * mib, OnDisk: true, Quant: "FP8", Geometry: moeGeometry()}
}

// bigGGUF is the big model as a GGUF file, with the IQ1_M quantization.
func bigGGUF() Model {
	m := bigPack()
	m.Format = "gguf"
	return m
}

func moeGeometry() Geometry {
	return Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256}
}

func mlaGeometry() Geometry {
	return Geometry{Layers: 61, KVLayers: 61, LatentDim: 576}
}

// withContext returns a copy of a model that states a context length.
func withContext(m Model, tokens int64) Model {
	m.ContextTokens = tokens
	return m
}

// ptr returns a pointer to a copy of v.
func ptr[T any](v T) *T {
	return &v
}

// checkTrail asserts the arithmetic of a verdict. For every limit, the sum is the
// sum of the known terms. The status follows from the sum, the capacity, the
// threshold and the unknown terms, by the rule of the fit model. The label follows
// from the statuses and the streamed bytes. The threshold follows the margin
// rule, except for locked_ram, whose threshold comes from the points.
func checkTrail(t testing.TB, v Verdict) {
	t.Helper()
	if len(v.Limits) != 5 {
		t.Fatalf("verdict has %d limits, want 5", len(v.Limits))
	}
	order := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitLockedRAM, LimitCommit, LimitDisk}
	for i, l := range v.Limits {
		if l.Code != order[i] {
			t.Fatalf("limit %d is %q, want %q", i, l.Code, order[i])
		}
		sum, unk := knownSum(l.Terms)
		if l.SumBytes != sum {
			t.Errorf("%s: SumBytes %d, sum of known terms %d", l.Code, l.SumBytes, sum)
		}
		if want := expectStatus(l, unk); l.Status != want {
			t.Errorf("%s: status %q, want %q (sum %d, capacity %d known %v, tight above %d, unknown term %v)",
				l.Code, l.Status, want, l.SumBytes, l.CapacityBytes, l.CapacityKnown, l.TightAboveBytes, unk)
		}
		if l.Code != LimitLockedRAM && l.CapacityKnown {
			est := false
			for _, term := range l.Terms {
				if term.Known && term.Source == SourceEstimate {
					est = true
				}
			}
			want := l.CapacityBytes
			if est {
				want = l.CapacityBytes - ceilMulDiv(l.CapacityBytes, 50, 1000)
			}
			if l.TightAboveBytes != want {
				t.Errorf("%s: tight above %d, want %d", l.Code, l.TightAboveBytes, want)
			}
		}
	}
	if want := labelFromStatuses(v.Limits, v.StreamedBytes); v.Label != want {
		t.Errorf("label %q, want %q from the statuses", v.Label, want)
	}
	if v.Binding != "" {
		found := false
		for _, l := range v.Limits {
			if l.Code == v.Binding {
				found = true
			}
		}
		if !found {
			t.Errorf("binding %q is not one of the limits", v.Binding)
		}
	}
}

// checkLimit asserts the sum and the status of one limit, as checkTrail does for
// each limit of a verdict.
func checkLimit(t testing.TB, l Limit) {
	t.Helper()
	sum, unk := knownSum(l.Terms)
	if l.SumBytes != sum {
		t.Errorf("%s: SumBytes %d, sum of known terms %d", l.Code, l.SumBytes, sum)
	}
	if want := expectStatus(l, unk); l.Status != want {
		t.Errorf("%s: status %q, want %q", l.Code, l.Status, want)
	}
}

// knownSum returns the sum of the known terms, clamped at math.MaxInt64 as the
// rule of the fit model says, and whether a term is unknown. It uses big integers, so the test
// does not share the overflow handling of the code it checks.
func knownSum(ts []Term) (int64, bool) {
	total := new(big.Int)
	unk := false
	for _, term := range ts {
		if term.Known {
			total.Add(total, big.NewInt(term.Bytes))
		} else {
			unk = true
		}
	}
	if !total.IsInt64() {
		return math.MaxInt64, unk
	}
	return total.Int64(), unk
}

// hardSum returns the sum of the known terms that are not soft, with the clamp
// of knownSum.
func hardSum(ts []Term) int64 {
	var hard []Term
	for _, term := range ts {
		if !term.Soft {
			hard = append(hard, term)
		}
	}
	s, _ := knownSum(hard)
	return s
}

// expectStatus is the rule of the fit model, written out for the test. A known
// refusing term makes the limit over. The locked_ram limit reaches its capacity
// at a sum equal to it, and the other limits exceed it. Outside the measured
// band, a locked_ram limit with a term that passes is tight. A sum that passes
// the capacity only with soft terms is tight.
func expectStatus(l Limit, unk bool) Status {
	if !l.CapacityKnown {
		return StatusUnknown
	}
	refuse := false
	for _, t := range l.Terms {
		if t.Known && t.Refuses {
			refuse = true
		}
	}
	over := l.SumBytes > l.CapacityBytes
	if l.Code == LimitLockedRAM {
		over = l.SumBytes >= l.CapacityBytes
	}
	var st Status
	switch {
	case refuse:
		return StatusOver
	case over && l.Code != LimitLockedRAM && hardSum(l.Terms) <= l.CapacityBytes:
		// Only soft terms pass the capacity.
		return StatusTight
	case over:
		return StatusOver
	case unk:
		return StatusUnknown
	case l.SumBytes > l.TightAboveBytes:
		st = StatusTight
	default:
		st = StatusPass
	}
	if st == StatusPass && l.Code == LimitLockedRAM && l.CapacitySource == SourceEstimate && len(l.Terms) > 0 {
		st = StatusTight
	}
	if st == StatusPass && l.Code == LimitGPUMemory && l.ReserveTight {
		st = StatusTight
	}
	if st == StatusPass && l.Code == LimitCommit && l.PageFileBelowShare {
		st = StatusTight
	}
	return st
}

func labelFromStatuses(ls []Limit, streamed int64) Label {
	var over, tight bool
	for _, l := range ls {
		switch l.Status {
		case StatusOver:
			over = true
		case StatusTight, StatusUnknown:
			tight = true
		}
	}
	switch {
	case over:
		return LabelWillNotFit
	case tight:
		return LabelTight
	case streamed > 0:
		return LabelStreams
	}
	return LabelFits
}

// evalChecked evaluates a load and checks its trail.
func evalChecked(t testing.TB, in Input, c Coefficients) Verdict {
	t.Helper()
	v := Evaluate(in, c)
	checkTrail(t, v)
	return v
}

// limitOf returns the limit with the code, and fails the test when it is missing.
func limitOf(t testing.TB, v Verdict, code LimitCode) Limit {
	t.Helper()
	for _, l := range v.Limits {
		if l.Code == code {
			return l
		}
	}
	t.Fatalf("no limit %q", code)
	return Limit{}
}

func hasReasonOf(v Verdict, r Reason) bool {
	return hasReason(v.Reasons, r)
}
