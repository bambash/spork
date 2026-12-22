package fit

import (
	"math"
	"testing"
)

// TestUnknownTermsMakeTight checks that an unknown term never gives fits, and
// that the reason is set.
func TestUnknownTermsMakeTight(t *testing.T) {
	c := testCoefficients()
	t.Run("no gpu share read", func(t *testing.T) {
		m := split96()
		m.GPUShareBytes = 0
		v := evalChecked(t, Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: m}, c)
		if v.Label != LabelTight {
			t.Errorf("label %q, want tight", v.Label)
		}
		if got := limitOf(t, v, LimitGPUMemory).Status; got != StatusUnknown {
			t.Errorf("gpu_memory %q, want unknown", got)
		}
		if !hasReasonOf(v, ReasonReadingMissing) {
			t.Errorf("reasons %v lack reading_missing", v.Reasons)
		}
	})
	t.Run("no context anywhere", func(t *testing.T) {
		m := bigGGUF()
		m.ContextTokens = 0
		v := evalChecked(t, Input{Engine: EngineLlamaCpp, Model: m, Settings: Settings{}, Machine: split96()}, c)
		if v.Label != LabelTight {
			t.Errorf("label %q, want tight", v.Label)
		}
		if !hasReasonOf(v, ReasonContextUnknown) {
			t.Errorf("reasons %v lack context_unknown", v.Reasons)
		}
	})
	t.Run("unknown kv type", func(t *testing.T) {
		v := evalChecked(t, Input{Engine: EngineVLLM, Model: fp8Safetensors(),
			Settings: Settings{ContextTokens: 4096, KType: "no-such-type", VType: "fp8"}, Machine: split96()}, c)
		if v.Label != LabelTight {
			t.Errorf("label %q, want tight", v.Label)
		}
		if !hasReasonOf(v, ReasonCoefficientMissing) {
			t.Errorf("reasons %v lack coefficient_missing", v.Reasons)
		}
	})
	t.Run("no kv type and no default", func(t *testing.T) {
		cc := testCoefficients()
		for i := range cc.Engines {
			if cc.Engines[i].Engine == EngineVLLM {
				cc.Engines[i].DefaultKVType = ""
			}
		}
		v := evalChecked(t, Input{Engine: EngineVLLM, Model: fp8Safetensors(),
			Settings: Settings{ContextTokens: 4096}, Machine: split96()}, cc)
		if v.Label != LabelTight || !hasReasonOf(v, ReasonKVTypeUnknown) {
			t.Errorf("label %q reasons %v, want tight with kv_type_unknown", v.Label, v.Reasons)
		}
	})
}

// TestKnownTermsAboveCapacityAreOver checks that known terms above the capacity
// are over even when another term is unknown: an unknown term is never negative.
// The tier is unknown, and the other parts of the commit sum pass 1 MiB.
func TestKnownTermsAboveCapacityAreOver(t *testing.T) {
	c := testCoefficients()
	m := split96()
	m.CommitLimitBytes = ptr(int64(1 * mib))
	v := evalChecked(t, Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{}, Machine: m}, c)
	if v.Label != LabelWillNotFit {
		t.Errorf("label %q, want will_not_fit", v.Label)
	}
	commit := limitOf(t, v, LimitCommit)
	if commit.Status != StatusOver {
		t.Errorf("commit_limit %q, want over: its known terms are above the capacity", commit.Status)
	}
	if v.Binding != LimitCommit {
		t.Errorf("binding %q, want commit_limit", v.Binding)
	}
}

// TestEstimateMarginLowersThreshold checks that a limit with an estimate term
// has a threshold below its capacity, and that a limit without one has none.
func TestEstimateMarginLowersThreshold(t *testing.T) {
	c := testCoefficients()
	v := evalChecked(t, Input{Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8"}, Machine: split96()}, c)
	gpu := limitOf(t, v, LimitGPUMemory)
	if gpu.TightAboveBytes >= gpu.CapacityBytes {
		t.Errorf("gpu threshold %d is not below the capacity %d", gpu.TightAboveBytes, gpu.CapacityBytes)
	}
	disk := limitOf(t, v, LimitDisk)
	if disk.TightAboveBytes != disk.CapacityBytes {
		t.Errorf("disk threshold %d, want the capacity %d: no term is an estimate", disk.TightAboveBytes, disk.CapacityBytes)
	}
}

// TestBindingTieOrder checks the rules for the binding limit: the worst status
// first, then the smallest relative margin, then the order of the ties.
func TestBindingTieOrder(t *testing.T) {
	lim := func(code LimitCode, st Status, capB, sum int64) Limit {
		return Limit{Code: code, Status: st, CapacityKnown: true, CapacityBytes: capB, SumBytes: sum}
	}
	tests := []struct {
		name   string
		limits []Limit
		want   LimitCode
	}{
		{"over beats tight", []Limit{
			lim(LimitGPUMemory, StatusTight, 100, 95),
			lim(LimitWindowsRAM, StatusOver, 100, 120),
		}, LimitWindowsRAM},
		{"tight beats unknown", []Limit{
			{Code: LimitLockedRAM, Status: StatusUnknown},
			lim(LimitGPUMemory, StatusTight, 100, 95),
		}, LimitGPUMemory},
		{"unknown ties go to the order", []Limit{
			{Code: LimitGPUMemory, Status: StatusUnknown},
			{Code: LimitWindowsRAM, Status: StatusUnknown},
			{Code: LimitLockedRAM, Status: StatusUnknown},
		}, LimitLockedRAM},
		{"smaller relative margin wins among over", []Limit{
			lim(LimitWindowsRAM, StatusOver, 100, 150),
			lim(LimitCommit, StatusOver, 1000, 1100),
		}, LimitWindowsRAM},
		{"equal relative margin goes to the order", []Limit{
			lim(LimitDisk, StatusPass, 100, 50),
			lim(LimitCommit, StatusPass, 200, 100),
		}, LimitCommit},
		{"locked wins a pass tie with windows", []Limit{
			lim(LimitWindowsRAM, StatusPass, 100, 50),
			lim(LimitLockedRAM, StatusPass, 200, 100),
		}, LimitLockedRAM},
		{"zero capacity compares by margin", []Limit{
			lim(LimitGPUMemory, StatusOver, 0, 5),
			lim(LimitDisk, StatusOver, 0, 9),
		}, LimitDisk},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := bindingOf(tc.limits); got != tc.want {
				t.Errorf("binding %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSaturatingSum checks that sums saturate instead of wrapping.
func TestSaturatingSum(t *testing.T) {
	if got := satAdd(math.MaxInt64, 5); got != math.MaxInt64 {
		t.Errorf("satAdd = %d, want saturation", got)
	}
	if got := sumKnown([]Term{
		known(TermWeightsGPU, math.MaxInt64, SourceMeasured, ""),
		known(TermKVCache, math.MaxInt64, SourceEstimate, ""),
	}); got != math.MaxInt64 {
		t.Errorf("sumKnown = %d, want saturation", got)
	}
	if got := satMul(math.MaxInt64, 2); got != math.MaxInt64 {
		t.Errorf("satMul = %d, want saturation", got)
	}
	// A huge model and a huge context give a verdict, not a panic. The disk is
	// over: the download alone is larger than any disk.
	huge := fp4Pack()
	huge.SizeBytes = math.MaxInt64 / 2
	huge.OnDisk = false
	v := evalChecked(t, Input{Engine: EngineBasalt, Model: huge, Settings: Settings{ContextTokens: math.MaxInt64 / 4}, Machine: split96()}, testCoefficients())
	if v.Label != LabelWillNotFit || limitOf(t, v, LimitDisk).Status != StatusOver {
		t.Errorf("label %q with disk %q, want will_not_fit with disk over", v.Label, limitOf(t, v, LimitDisk).Status)
	}
}

// TestMulDivRounding checks the rounding of the integer ratios.
func TestMulDivRounding(t *testing.T) {
	if got := floorMulDiv(98304, 920, 1000); got != 90439 {
		t.Errorf("floorMulDiv = %d, want 90439", got)
	}
	if got := ceilMulDiv(98304, 50, 1000); got != 4916 {
		t.Errorf("ceilMulDiv = %d, want 4916", got)
	}
	if got := ceilMulDiv(20480, 50, 1000); got != 1024 {
		t.Errorf("ceilMulDiv exact = %d, want 1024", got)
	}
	if got, want := threshold(98304*mib, 50, true), int64(98304*mib-5153960756); got != want {
		// The margin is 4,915.2 MiB, rounded up in bytes to 5,153,960,756 bytes.
		t.Errorf("threshold = %d, want %d", got, want)
	}
	if got := threshold(98304*mib, 50, false); got != 98304*mib {
		t.Errorf("threshold without an estimate = %d, want the capacity", got)
	}
}

// TestNegativeInputsAreUnset checks that a negative setting reads as unset, and
// that the verdict names the input as invalid.
func TestNegativeInputsAreUnset(t *testing.T) {
	c := testCoefficients()
	base := Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{}, Machine: split96()}
	want := Evaluate(base, c)
	neg := base
	neg.Settings.ContextTokens = -5
	neg.Settings.MaxRunning = -1
	neg.Settings.ResidentBudgetBytes = ptr(int64(-1))
	v := evalChecked(t, neg, c)
	if v.Label != want.Label || v.Binding != want.Binding {
		t.Errorf("negative settings give %q/%q, want the unset result %q/%q", v.Label, v.Binding, want.Label, want.Binding)
	}
	if !hasReasonOf(v, ReasonInputInvalid) {
		t.Errorf("reasons %v lack input_invalid", v.Reasons)
	}
}

// TestPlanUnusedWithoutGPU checks that a nil plan gives plan none.
func TestPlanUnusedWithoutGPU(t *testing.T) {
	v := evalChecked(t, Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: split96()}, testCoefficients())
	if v.Plan != PlanNone {
		t.Errorf("plan %q, want none", v.Plan)
	}
}

// TestEvaluateNeverPanics feeds Evaluate and LargestContext the inputs that
// could break it: missing, negative, zero, huge and unknown values, nil pointers
// and an empty table. Each verdict must pass the trail check.
// weirdInputs returns the inputs that could break Evaluate: missing, negative,
// zero, huge and unknown values, nil pointers and non-finite numbers.
func weirdInputs() map[string]Input {
	nan := math.NaN()
	inf := math.Inf(1)
	huge := int64(math.MaxInt64)
	return map[string]Input{
		"zero input":            {},
		"unknown engine":        {Engine: "nope", Model: fp4Pack(), Machine: split96()},
		"negative model size":   {Engine: EngineBasalt, Model: Model{SizeBytes: -1, Geometry: moeGeometry()}, Machine: split96()},
		"zero model":            {Engine: EngineVLLM},
		"huge model":            {Engine: EngineLlamaCpp, Model: Model{SizeBytes: huge, Geometry: moeGeometry()}, Machine: split96()},
		"negative geometry":     {Engine: EngineBasalt, Model: Model{SizeBytes: 1 * mib, Geometry: Geometry{Layers: -1, KVLayers: -2, KVHeads: -3, KeyDim: -4, ValueDim: -5, LatentDim: -6}}, Machine: split96()},
		"huge geometry":         {Engine: EngineBasalt, Model: Model{SizeBytes: 1 * mib, ContextTokens: huge, Geometry: Geometry{Layers: huge, KVLayers: huge, KVHeads: huge, KeyDim: huge, ValueDim: huge, LatentDim: huge}}, Machine: split96()},
		"negative context":      {Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{ContextTokens: -1, MaxRunning: -1}, Machine: split96()},
		"huge context":          {Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{ContextTokens: huge, MaxRunning: huge}, Machine: split96()},
		"negative settings":     {Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{ResidentBudgetBytes: ptr(int64(-1)), VRAMReserveBytes: ptr(int64(-1)), RAMReserveBytes: ptr(int64(-1)), KVResidentTokens: -1}, Machine: split96()},
		"huge settings":         {Engine: EngineBasalt, Model: fp4Pack(), Settings: Settings{ResidentBudgetBytes: ptr(huge), VRAMReserveBytes: ptr(huge), RAMReserveBytes: ptr(huge), KVResidentTokens: huge}, Machine: split96()},
		"nil settings pointers": {Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{CPUMoE: true}, Machine: split96()},
		"negative expert cache": {Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{CPUMoE: true, ExpertCacheBytes: ptr(int64(-5))}, Machine: split96()},
		"nan utilization":       {Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{GPUMemoryUtilization: nan}, Machine: split96()},
		"inf utilization":       {Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{GPUMemoryUtilization: inf}, Machine: split96()},
		"utilization over one":  {Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{GPUMemoryUtilization: 2}, Machine: split96()},
		"negative layers":       {Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{GPULayers: intPtr(-3)}, Machine: split96()},
		"huge layers":           {Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{GPULayers: intPtr(int(huge))}, Machine: split96()},
		"vllm fixed kv":         {Engine: EngineVLLM, Model: fp8Safetensors(), Settings: Settings{KVCacheBytes: ptr(huge)}, Machine: split96()},
		"negative machine": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: Machine{
			GPUShareBytes: -1, WindowsRAMBytes: -1, AvailableRAMBytes: ptr(int64(-1)), CommitChargeBytes: ptr(int64(-1)),
			CommitLimitBytes: ptr(int64(-1)), DiskFreeBytes: ptr(int64(-1))}},
		"huge machine": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: Machine{
			GPUShareBytes: huge, WindowsRAMBytes: huge, AvailableRAMBytes: ptr(huge), CommitChargeBytes: ptr(huge),
			CommitLimitBytes: ptr(huge), DiskFreeBytes: ptr(huge)}},
		"negative linux machine": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: Machine{System: SystemLinux,
			GPUShareBytes: -1, WindowsRAMBytes: -1, AvailableRAMBytes: ptr(int64(-1)), CommitChargeBytes: ptr(int64(-1)),
			CommitLimitBytes: ptr(int64(-1)), DiskFreeBytes: ptr(int64(-1))}},
		"huge linux machine": {Engine: EngineLlamaCpp, Model: bigGGUF(), Settings: Settings{MMap: ptr(false), GPULayers: intPtr(0)}, Machine: Machine{System: SystemLinux,
			GPUShareBytes: huge, WindowsRAMBytes: huge, AvailableRAMBytes: ptr(huge), CommitChargeBytes: ptr(huge),
			CommitLimitBytes: ptr(huge), DiskFreeBytes: ptr(huge)}},
		"plan with nil fields": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: split96(), Plan: &EnginePlan{GPUFree: true}},
		"plan with negatives": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(0), Machine: split96(), Plan: &EnginePlan{
			GPUFree: true, WeightsGPUBytes: ptr(int64(-1)), KVCacheBytes: ptr(int64(-1)), GPUOverheadBytes: ptr(int64(-1)), RAMTierBytes: ptr(int64(-1)), LockedBytes: ptr(int64(-1))}},
		"plan with huge values": {Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(0), Machine: split96(), Plan: &EnginePlan{
			GPUFree: true, WeightsGPUBytes: ptr(huge), KVCacheBytes: ptr(huge), GPUOverheadBytes: ptr(huge), RAMTierBytes: ptr(huge), LockedBytes: ptr(huge)}},
	}
}

func TestEvaluateNeverPanics(t *testing.T) {
	fullCoef := testCoefficients()
	emptyCoef := Coefficients{}
	noEngines := Coefficients{SchemaVersion: 1, Version: 1}
	noKinds := testCoefficients()
	noKinds.Engines[0].KVTypes = nil
	inputs := weirdInputs()
	coefs := map[string]Coefficients{
		"full": fullCoef, "empty": emptyCoef, "no engines": noEngines, "no kv types": noKinds,
	}
	for cname, c := range coefs {
		for name, in := range inputs {
			t.Run(cname+"/"+name, func(t *testing.T) {
				v := Evaluate(in, c)
				if in.Machine.System == SystemLinux {
					// A Linux verdict holds only the limits that apply, so checkTrail
					// does not hold for it.
					for _, l := range v.Limits {
						checkLimit(t, l)
					}
				} else {
					checkTrail(t, v)
				}
				_ = LargestContext(in, c)
			})
		}
	}
}

func intPtr(v int) *int {
	return &v
}

// unmodeledCases are one input for each label, from the recorded rows. The
// fits and streams rows are checked against their labels before a test uses them.
func unmodeledCases() []struct {
	name  string
	in    Input
	label Label
} {
	return []struct {
		name  string
		in    Input
		label Label
	}{
		{"fits", Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(8), Machine: split96()}, LabelFits},
		{"streams", Input{Engine: EngineBasalt, Model: bigPack(),
			Settings: Settings{ResidentBudgetBytes: ptr(int64(8 * 1024 * mib)), VRAMReserveBytes: ptr(int64(2048 * mib))},
			Machine:  split96()}, LabelStreams},
		{"will not fit", Input{Engine: EngineBasalt, Model: bigPack(), Settings: bigBasalt(12), Machine: split96()}, LabelWillNotFit},
	}
}

// TestEvaluateUnmodeledSettingIsTight checks that a setting the fit model does
// not count makes fits and streams_from_disk tight, and leaves will_not_fit.
// The sums and the binding limit do not change.
func TestEvaluateUnmodeledSettingIsTight(t *testing.T) {
	c := testCoefficients()
	for _, tc := range unmodeledCases() {
		t.Run(tc.name, func(t *testing.T) {
			base := evalChecked(t, tc.in, c)
			if base.Label != tc.label {
				t.Fatalf("baseline label %q, want %q", base.Label, tc.label)
			}
			if hasReasonOf(base, ReasonSettingNotModeled) {
				t.Fatalf("baseline reasons %v hold setting_not_modeled", base.Reasons)
			}
			in := tc.in
			in.Settings.Unmodeled = []string{"checkpoint-pool-mib"}
			// The label is set by the unmodeled rule, not by the statuses, so
			// checkTrail, which compares the label with the statuses, does not apply.
			v := Evaluate(in, c)

			want := tc.label
			if want == LabelFits || want == LabelStreams {
				want = LabelTight
			}
			if v.Label != want {
				t.Errorf("label %q, want %q", v.Label, want)
			}
			if !hasReasonOf(v, ReasonSettingNotModeled) {
				t.Errorf("reasons %v lack setting_not_modeled", v.Reasons)
			}
			if v.Binding != base.Binding {
				t.Errorf("binding %q, want %q", v.Binding, base.Binding)
			}
			if v.StreamedBytes != base.StreamedBytes {
				t.Errorf("streamed %d, want %d", v.StreamedBytes, base.StreamedBytes)
			}
			for i, l := range base.Limits {
				if v.Limits[i].SumBytes != l.SumBytes {
					t.Errorf("%s sum %d, want %d", l.Code, v.Limits[i].SumBytes, l.SumBytes)
				}
			}
		})
	}
}

// TestLargestContextWithUnmodeled checks that an unmodeled setting does not move
// the largest context, and that no label of the search is fits.
func TestLargestContextWithUnmodeled(t *testing.T) {
	c := testCoefficients()
	in := Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(8), Machine: split96()}
	without := LargestContext(in, c)

	in.Settings.Unmodeled = []string{"conversation-cache-mib"}
	with := LargestContext(in, c)

	if len(with) != len(without) {
		t.Fatalf("%d entries, want %d", len(with), len(without))
	}
	for i := range without {
		if with[i].Tokens != without[i].Tokens || with[i].Reason != without[i].Reason {
			t.Errorf("%s/%s: tokens %d reason %q, want %d reason %q",
				with[i].KType, with[i].VType, with[i].Tokens, with[i].Reason, without[i].Tokens, without[i].Reason)
		}
		if with[i].Label == LabelFits || with[i].Label == LabelStreams {
			t.Errorf("%s/%s: label %q, want tight or will_not_fit", with[i].KType, with[i].VType, with[i].Label)
		}
	}
}
