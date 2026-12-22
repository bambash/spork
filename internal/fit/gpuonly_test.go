package fit

import (
	"reflect"
	"testing"
)

// museGlimmer is the 30B NVFP4 pack of Muse Glimmer 1.5, 19,307,681,408 bytes.
// Its least GPU weights with the drafter are 17,541,002,328 bytes. The size
// and the number are the catalog's. The geometry is the pack's.
const (
	museSize      int64 = 19307681408
	museGPUOnly   int64 = 17541002328
	museGPUCardMi int64 = 16303
)

// museModel is the pack with the least GPU weights set to gpuOnly.
func museModel(gpuOnly int64) Model {
	return Model{
		Format:        "basalt_pack",
		SizeBytes:     museSize,
		OnDisk:        true,
		Quant:         "NVFP4",
		ContextTokens: 1048576,
		Geometry:      Geometry{Layers: 52, KVLayers: 52, KVHeads: 2, KeyDim: 128, ValueDim: 128},
		GPUOnlyBytes:  gpuOnly,
	}
}

// dedicated is a Linux machine with a 16 GiB card that has memory of its own.
func dedicated() Machine {
	m := linuxCard()
	m.DedicatedGPU = true
	return m
}

// museInput loads Muse Glimmer in Basalt on the machine m at a context of
// tokens, with the least GPU weights gpuOnly.
func museInput(m Machine, tokens, gpuOnly int64) Input {
	return Input{
		Engine:   EngineBasalt,
		Model:    museModel(gpuOnly),
		Settings: Settings{ContextTokens: tokens},
		Machine:  m,
	}
}

// sameAsZero reports that the verdict of in is the verdict of the same input
// with the number set to 0, field by field.
func sameAsZero(t *testing.T, name string, in Input) {
	t.Helper()
	with := Evaluate(in, testCoefficients())
	without := in
	without.Model.GPUOnlyBytes = 0
	want := Evaluate(without, testCoefficients())
	if !reflect.DeepEqual(with, want) {
		t.Errorf("%s: verdict %+v differs from the verdict with no number %+v", name, with, want)
	}
	if hasReasonOf(with, ReasonWeightsGPUOnly) {
		t.Errorf("%s: reasons %v hold %q", name, with.Reasons, ReasonWeightsGPUOnly)
	}
}

func TestGPUOnlyWeightsOverTheGPUMemory(t *testing.T) {
	for _, tokens := range []int64{1024, 1048576} {
		in := museInput(dedicated(), tokens, museGPUOnly)
		v := evalLinux(t, in)
		if v.Label != LabelWillNotFit {
			t.Errorf("context %d: label %q, want %q", tokens, v.Label, LabelWillNotFit)
		}
		if got := limitOf(t, v, LimitGPUMemory).Status; got != StatusOver {
			t.Errorf("context %d: gpu_memory status %q, want %q", tokens, got, StatusOver)
		}
		if v.Binding != LimitGPUMemory {
			t.Errorf("context %d: binding %q, want %q", tokens, v.Binding, LimitGPUMemory)
		}
		if !hasReasonOf(v, ReasonWeightsGPUOnly) {
			t.Errorf("context %d: reasons %v lack %q", tokens, v.Reasons, ReasonWeightsGPUOnly)
		}
	}
}

// TestGPUOnlyWeightsKeepTheLabel checks that every case where the rule must not
// run gives the verdict of the same load with the number set to 0.
func TestGPUOnlyWeightsKeepTheLabel(t *testing.T) {
	cases := []struct {
		name string
		in   func() Input
	}{
		{"no dedicated GPU memory", func() Input {
			return museInput(linuxCard(), 1024, museGPUOnly)
		}},
		{"memory kind unknown or unified", func() Input {
			m := linuxCard()
			m.DedicatedGPU = false
			return museInput(m, 1024, museGPUOnly)
		}},
		{"GPU memory equal to the number", func() Input {
			m := dedicated()
			m.GPUShareBytes = museGPUOnly
			return museInput(m, 1024, museGPUOnly)
		}},
		{"GPU memory unknown", func() Input {
			m := dedicated()
			m.GPUShareBytes = 0
			return museInput(m, 1024, museGPUOnly)
		}},
		{"number above the file size", func() Input {
			return museInput(dedicated(), 1024, museSize+1)
		}},
		{"number not positive", func() Input {
			return museInput(dedicated(), 1024, -5)
		}},
		{"drafter changed by a setting", func() Input {
			in := museInput(dedicated(), 1024, museGPUOnly)
			in.Settings.DrafterChanged = true
			return in
		}},
		{"engine plan given", func() Input {
			in := museInput(dedicated(), 1024, museGPUOnly)
			in.Plan = &EnginePlan{GPUFree: true, WeightsGPUBytes: ptr(int64(1 << 20))}
			return in
		}},
		{"another engine, llama.cpp", func() Input {
			in := llamaInput(dedicated())
			in.Model.GPUOnlyBytes = museGPUOnly
			return in
		}},
		{"size unknown", func() Input {
			in := museInput(dedicated(), 1024, museGPUOnly)
			in.Model.SizeBytes = 0
			return in
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			sameAsZero(t, tt.name, tt.in())
		})
	}
}

// TestGPUOnlyWeightsAtTheLineOfTheGPUMemory checks the edge of the rule: the
// number equal to the GPU memory keeps the label, and one byte more fails it.
func TestGPUOnlyWeightsAtTheLineOfTheGPUMemory(t *testing.T) {
	equal := dedicated()
	equal.GPUShareBytes = museGPUOnly
	sameAsZero(t, "number equal to the GPU memory", museInput(equal, 1024, museGPUOnly))

	above := dedicated()
	above.GPUShareBytes = museGPUOnly - 1
	v := evalLinux(t, museInput(above, 1024, museGPUOnly))
	if v.Label != LabelWillNotFit || !hasReasonOf(v, ReasonWeightsGPUOnly) {
		t.Errorf("number one byte above the GPU memory: label %q, reasons %v", v.Label, v.Reasons)
	}
}

// TestGPUOnlyWeightsOfASharedMemoryMachine checks that a machine that shares its
// memory keeps every label, even with a share that the number would exceed.
func TestGPUOnlyWeightsOfASharedMemoryMachine(t *testing.T) {
	sameAsZero(t, "split of 96 GiB", Input{Engine: EngineBasalt, Model: museModel(museGPUOnly), Machine: split96()})

	small := linuxCard()
	small.GPUShareBytes = museGPUCardMi * mib
	sameAsZero(t, "shared memory with a 16 GiB share", museInput(small, 1024, museGPUOnly))
}

// TestGPUOnlyWeightsLargestContext checks that no context is answered when the
// weights alone exceed the GPU memory.
func TestGPUOnlyWeightsLargestContext(t *testing.T) {
	fits := LargestContext(museInput(dedicated(), 1024, museGPUOnly), testCoefficients())
	if len(fits) == 0 {
		t.Fatal("LargestContext gives no answer at all")
	}
	for _, c := range fits {
		if c.Tokens != 0 {
			t.Errorf("types %s/%s: tokens %d, want no answer", c.KType, c.VType, c.Tokens)
		}
		if c.Reason != ReasonNoContextFits && c.Reason != ReasonLimitIgnoresContext {
			t.Errorf("types %s/%s: reason %q, want %q or %q", c.KType, c.VType, c.Reason,
				ReasonNoContextFits, ReasonLimitIgnoresContext)
		}
	}
}
