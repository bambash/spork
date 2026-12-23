package fit

import (
	"reflect"
	"slices"
	"testing"
)

// The three packs of the rule (D1517-3). The sizes are the file sizes of the
// packs. The geometry is the pack's, with the context of 32,768 tokens.
const (
	exceedSmallSize  int64 = 34384266513
	exceedMiddleSize int64 = 59214119810
	exceedLargeSize  int64 = 131681979197
	exceedContext    int64 = 32768
	exceedGiB        int64 = 1 << 30
)

// exceedPack is a Basalt pack of the rule with the size and the geometry given.
func exceedPack(size int64, g Geometry) Model {
	return Model{
		Format:        "basalt_pack",
		SizeBytes:     size,
		OnDisk:        true,
		Quant:         "NVFP4",
		ContextTokens: 1048576,
		Geometry:      g,
	}
}

func exceedSmall() Model {
	return exceedPack(exceedSmallSize, Geometry{Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256})
}

func exceedMiddle() Model {
	return exceedPack(exceedMiddleSize, Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192})
}

func exceedLarge() Model {
	return exceedPack(exceedLargeSize, Geometry{Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256})
}

// exceedMachine is the 16 GiB card with 36 GiB of available RAM: 51.9 GiB together.
func exceedMachine() Machine {
	m := dedicated()
	m.WindowsRAMBytes = 51 * exceedGiB
	m.AvailableRAMBytes = ptr(36 * exceedGiB)
	return m
}

// exceedInput loads the pack m in Basalt on the machine mc at the context of 32,768.
func exceedInput(m Model, mc Machine) Input {
	return Input{
		Engine:   EngineBasalt,
		Model:    m,
		Settings: Settings{ContextTokens: exceedContext},
		Machine:  mc,
	}
}

func TestPackLargerThanTheMemoryHasItsReason(t *testing.T) {
	cases := []struct {
		name string
		m    Model
		want bool
	}{
		{"small", exceedSmall(), false},
		{"middle", exceedMiddle(), true},
		{"large", exceedLarge(), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := evalLinux(t, exceedInput(c.m, exceedMachine()))
			if got := hasReasonOf(v, ReasonWeightsExceedMemory); got != c.want {
				t.Errorf("reasons %v: has the reason %v, want %v", v.Reasons, got, c.want)
			}
			if v.Label != LabelTight {
				t.Errorf("label %q, want %q: the reason never changes the label", v.Label, LabelTight)
			}
		})
	}
}

func TestTheReasonChangesNothingElse(t *testing.T) {
	for _, c := range []struct {
		name string
		m    Model
	}{
		{"small", exceedSmall()},
		{"middle", exceedMiddle()},
		{"large", exceedLarge()},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := exceedInput(c.m, exceedMachine())
			with := Evaluate(in, testCoefficients())
			flat := in
			flat.Machine.DedicatedGPU = false
			without := Evaluate(flat, testCoefficients())
			stripped := with
			stripped.Reasons = nil
			for _, r := range with.Reasons {
				if r != ReasonWeightsExceedMemory {
					stripped.Reasons = append(stripped.Reasons, r)
				}
			}
			if !reflect.DeepEqual(stripped.Limits, without.Limits) || stripped.Label != without.Label ||
				stripped.Binding != without.Binding || stripped.StreamedBytes != without.StreamedBytes ||
				!slices.Equal(stripped.Reasons, without.Reasons) || stripped.Plan != without.Plan {
				t.Errorf("verdict with the reason %+v differs from the verdict without the rule %+v", stripped, without)
			}
		})
	}
}

func TestTheEdgeOfTheMemory(t *testing.T) {
	mc := exceedMachine()
	sum := mc.GPUShareBytes + *mc.AvailableRAMBytes

	equal := exceedPack(sum, exceedLarge().Geometry)
	if v := evalLinux(t, exceedInput(equal, mc)); hasReasonOf(v, ReasonWeightsExceedMemory) {
		t.Errorf("size equal to the memory: reasons %v hold the reason", v.Reasons)
	}
	over := exceedPack(sum+1, exceedLarge().Geometry)
	if v := evalLinux(t, exceedInput(over, mc)); !hasReasonOf(v, ReasonWeightsExceedMemory) {
		t.Errorf("one byte more than the memory: reasons %v lack the reason", v.Reasons)
	}
}

// TestACapDoesNotChangeTheReason checks that a setting that caps the experts in
// RAM does not change the reason. The rule compares the file with the GPU memory
// and the available RAM only, so the same pack gets the same answer with a cap
// of 8 GiB, with a cap of 200 GiB and with no cap, on both sides of the line.
func TestACapDoesNotChangeTheReason(t *testing.T) {
	mc := exceedMachine()
	sum := mc.GPUShareBytes + *mc.AvailableRAMBytes
	caps := []struct {
		name string
		cap  *int64
	}{
		{"no cap", nil},
		{"cap of 8 GiB", ptr(8 * exceedGiB)},
		{"cap of 200 GiB", ptr(200 * exceedGiB)},
	}
	cases := []struct {
		name string
		m    Model
		want bool
	}{
		{"small, 32.0 GiB, below the line", exceedSmall(), false},
		{"edge, equal to the memory", exceedPack(sum, exceedLarge().Geometry), false},
		{"edge, one byte over the memory", exceedPack(sum+1, exceedLarge().Geometry), true},
		{"middle, 55.1 GiB, over the line", exceedMiddle(), true},
		{"large, 122.6 GiB, over the line", exceedLarge(), true},
	}
	for _, c := range cases {
		for _, k := range caps {
			t.Run(c.name+", "+k.name, func(t *testing.T) {
				in := exceedInput(c.m, mc)
				in.Settings.ResidentBudgetBytes = k.cap
				v := evalLinux(t, in)
				if got := hasReasonOf(v, ReasonWeightsExceedMemory); got != c.want {
					t.Errorf("reasons %v: has the reason %v, want %v", v.Reasons, got, c.want)
				}
			})
		}
	}
}

func TestNoReasonWhenAFactIsMissing(t *testing.T) {
	mc := exceedMachine()
	large := exceedLarge()

	flat := mc
	flat.DedicatedGPU = false

	noSize := exceedPack(0, large.Geometry)

	noGPU := mc
	noGPU.GPUShareBytes = 0

	noRAM := mc
	noRAM.AvailableRAMBytes = nil

	withPlan := exceedInput(large, mc)
	withPlan.Plan = &EnginePlan{GPUFree: true}

	cases := []struct {
		name string
		in   Input
	}{
		{"shared memory", exceedInput(large, flat)},
		{"a plan", withPlan},
		{"size of 0", exceedInput(noSize, mc)},
		{"GPU memory of 0", exceedInput(large, noGPU)},
		{"available RAM nil", exceedInput(large, noRAM)},
		{"llama.cpp", Input{Engine: EngineLlamaCpp, Model: large, Settings: Settings{ContextTokens: exceedContext}, Machine: mc}},
		{"vLLM", Input{Engine: EngineVLLM, Model: large, Settings: Settings{ContextTokens: exceedContext}, Machine: mc}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Evaluate(c.in, testCoefficients())
			if hasReasonOf(v, ReasonWeightsExceedMemory) {
				t.Errorf("reasons %v hold the reason", v.Reasons)
			}
		})
	}
}

func TestSharedMemoryNeverHasTheReason(t *testing.T) {
	for _, mc := range []Machine{split96(), split80()} {
		for _, m := range []Model{exceedSmall(), exceedMiddle(), exceedLarge()} {
			v := Evaluate(exceedInput(m, mc), testCoefficients())
			if hasReasonOf(v, ReasonWeightsExceedMemory) {
				t.Errorf("shared memory of %d bytes: reasons %v hold the reason", mc.GPUShareBytes, v.Reasons)
			}
		}
	}
}

func TestTheGPUOnlyReasonStandsAlone(t *testing.T) {
	m := dedicated()
	m.AvailableRAMBytes = ptr(1 * exceedGiB)
	v := evalLinux(t, museInput(m, 1024, museGPUOnly))
	if !hasReasonOf(v, ReasonWeightsGPUOnly) || v.Label != LabelWillNotFit {
		t.Errorf("label %q with reasons %v: want %q with %q", v.Label, v.Reasons, LabelWillNotFit, ReasonWeightsGPUOnly)
	}
	if hasReasonOf(v, ReasonWeightsExceedMemory) {
		t.Errorf("reasons %v hold %q beside %q", v.Reasons, ReasonWeightsExceedMemory, ReasonWeightsGPUOnly)
	}
}
