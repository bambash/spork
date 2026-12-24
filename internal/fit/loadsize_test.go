package fit

import (
	"reflect"
	"testing"
)

// bigSharedPack is a pack of 122.6 GiB with a context of 262,144 tokens and 12
// cache layers, on a machine whose GPU shares its memory. Its file is larger
// than the GPU share, and the engine loads a smaller part of it.
func bigSharedPack(loadBytes int64) Input {
	in := keptPack(125570, 262144, 12, 8)
	in.Machine.SharedGPU = true
	in.Model.LoadBytes = loadBytes
	return in
}

// TestLoadBytesRatesThePackThatLoadsWell checks that the size the engine loads
// decides the label of a pack larger than the GPU share. The number is the
// higher of two loads on an RTX Spark with Basalt 0.11.0. Without it the file
// size counts, and the pack reads tight.
func TestLoadBytesRatesThePackThatLoadsWell(t *testing.T) {
	const loadBytes = 75967234048
	with := evalChecked(t, bigSharedPack(loadBytes), testCoefficients())
	if with.Label != LabelFits {
		t.Fatalf("with the loaded size: label %q, want fits: reasons %v", with.Label, with.Reasons)
	}
	if with.StreamedBytes != 0 {
		t.Errorf("with the loaded size: %d bytes stream from the disk, want 0", with.StreamedBytes)
	}
	without := evalChecked(t, bigSharedPack(0), testCoefficients())
	if without.Label == LabelFits {
		t.Errorf("without the loaded size: label %q, want a label that is not fits", without.Label)
	}
}

// TestLoadBytesHoldsOnlyOnAGPUThatShares checks that the number changes no
// verdict on a machine that the rule does not cover: a GPU with memory of its
// own, Linux, and a machine whose kind of memory is not known.
func TestLoadBytesHoldsOnlyOnAGPUThatShares(t *testing.T) {
	const loadBytes = 75967234048
	cases := map[string]func(*Input){
		"a GPU with memory of its own": func(in *Input) { in.Machine.SharedGPU, in.Machine.DedicatedGPU = false, true },
		"Linux":                        func(in *Input) { in.Machine.System = SystemLinux },
		"the kind of memory not known": func(in *Input) { in.Machine.SharedGPU = false },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			with := bigSharedPack(loadBytes)
			change(&with)
			without := bigSharedPack(0)
			change(&without)
			a := Evaluate(with, testCoefficients())
			b := Evaluate(without, testCoefficients())
			if !reflect.DeepEqual(a, b) {
				t.Errorf("the verdict changes with the loaded size:\nwith    %+v\nwithout %+v", a, b)
			}
		})
	}
}

// TestLoadBytesHoldsForOtherEngines checks that llama.cpp and vLLM give the same
// verdict with and without the number on a shared GPU. Only Basalt reads it.
func TestLoadBytesHoldsForOtherEngines(t *testing.T) {
	const loadBytes = 75967234048
	cases := map[string]Engine{
		"llama.cpp": EngineLlamaCpp,
		"vLLM":      EngineVLLM,
	}
	for name, engine := range cases {
		t.Run(name, func(t *testing.T) {
			withEngine := func(n int64) Input {
				in := bigSharedPack(n)
				in.Engine = engine
				in.Model.Format = "gguf"
				in.Settings = Settings{ContextTokens: 262144}
				return in
			}
			a := Evaluate(withEngine(loadBytes), testCoefficients())
			b := Evaluate(withEngine(0), testCoefficients())
			if !reflect.DeepEqual(a, b) {
				t.Errorf("the verdict changes with the loaded size:\nwith    %+v\nwithout %+v", a, b)
			}
		})
	}
}

// TestLoadBytesAtOrAboveTheFileChangesNothing checks that a number that is not
// smaller than the file is ignored.
func TestLoadBytesAtOrAboveTheFileChangesNothing(t *testing.T) {
	base := evalChecked(t, bigSharedPack(0), testCoefficients())
	size := bigSharedPack(0).Model.SizeBytes
	for name, n := range map[string]int64{"equal to the file": size, "above the file": size + 1<<30} {
		t.Run(name, func(t *testing.T) {
			got := Evaluate(bigSharedPack(n), testCoefficients())
			if !reflect.DeepEqual(got, base) {
				t.Errorf("the verdict changes:\nwith    %+v\nwithout %+v", got, base)
			}
		})
	}
}
