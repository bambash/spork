package fit

import (
	"reflect"
	"testing"
)

// measuredPack is the Mistral 5 Nano pack of the measured reads (D1749): the
// shared pack with the cache shape of its metadata and the three measured
// sizes of the catalog.
func measuredPack() Input {
	in := sharedPack()
	in.Model.Geometry = Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192}
	in.CacheReads = []CacheRead{
		{Tokens: 199883, Slots: 4, Bytes: 3640655872},
		{Tokens: 364761, Slots: 4, Bytes: 6282018816},
		{Tokens: 999311, Slots: 1, Bytes: 8901320704},
	}
	return in
}

// withoutReads returns the input with no measured sizes.
func withoutReads(in Input) Input {
	in.CacheReads = nil
	return in
}

// TestCacheReadIsNeverUnderTheMeasurement checks that the cache term of the GPU
// limit is the measured size of the conversation, at its length, and that it is
// never below the measurement. The term stays soft and keeps the estimate source.
func TestCacheReadIsNeverUnderTheMeasurement(t *testing.T) {
	cases := []struct {
		tokens, slots int64
		want          int64
	}{
		{199883, 1, 3640655872},
		{199883, 4, 3640655872},
		{364761, 1, 6282018816},
		{364761, 4, 6282018816},
	}
	for _, tc := range cases {
		in := measuredPack()
		in.Settings.ContextTokens = tc.tokens
		in.Settings.MaxRunning = tc.slots
		v := evaluate(in, testCoefficients(), true)
		kv := termOf(t, limitOf(t, v, LimitGPUMemory), TermKVCache)
		if !kv.Known || kv.Bytes != tc.want {
			t.Errorf("%d tokens, %d slots: kv_cache %+v, want %d bytes", tc.tokens, tc.slots, kv, tc.want)
		}
		if !kv.Soft || kv.Source != SourceEstimate {
			t.Errorf("%d tokens, %d slots: kv_cache %+v, want soft and an estimate", tc.tokens, tc.slots, kv)
		}
		if kv.Bytes < tc.want || float64(kv.Bytes) > 1.25*float64(tc.want) {
			t.Errorf("%d tokens, %d slots: %d bytes is not within 25 %% above the measurement", tc.tokens, tc.slots, kv.Bytes)
		}
	}
}

// TestCacheReadChoosesThePointBySlots checks which measured size a load uses.
// A load with at most the slots of a point compares one conversation with it.
// A load with more slots than a point does not use it, because no such load
// was measured.
func TestCacheReadChoosesThePointBySlots(t *testing.T) {
	cases := []struct {
		name          string
		tokens, slots int64
		// want is the measured size, or 0 for the estimate of the cache shape.
		want int64
	}{
		{"1 slot at 999,311 tokens uses the third point", 999311, 1, 8901320704},
		{"4 slots at 999,311 tokens keeps the estimate", 999311, 4, 0},
		{"1 slot at 364,761 tokens uses the second point", 364761, 1, 6282018816},
		{"2 slots at 199,883 tokens use the first point", 199883, 2, 3640655872},
		{"2 slots at 364,761 tokens use the second point", 364761, 2, 6282018816},
		{"2 slots at 999,311 tokens keep the estimate", 999311, 2, 0},
		{"8 slots at 199,883 tokens keep the estimate", 199883, 8, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := measuredPack()
			in.Settings.ContextTokens = tc.tokens
			in.Settings.MaxRunning = tc.slots
			v := evaluate(in, testCoefficients(), true)
			kv := termOf(t, limitOf(t, v, LimitGPUMemory), TermKVCache)
			if tc.want == 0 {
				want := termOf(t, limitOf(t, evaluate(withoutReads(in), testCoefficients(), true), LimitGPUMemory), TermKVCache)
				if kv != want {
					t.Errorf("kv_cache %+v, want the estimate %+v", kv, want)
				}
				return
			}
			if kv.Bytes != tc.want {
				t.Errorf("kv_cache %d bytes, want %d", kv.Bytes, tc.want)
			}
		})
	}
}

// TestCacheReadHoldsOnlyUpToTheMeasuredLength checks that a conversation longer
// than every point keeps the estimate, and that a short one keeps it too when
// the estimate is smaller. Four slots are used, so that no point of one slot
// applies to the longer conversation.
func TestCacheReadHoldsOnlyUpToTheMeasuredLength(t *testing.T) {
	for _, tokens := range []int64{1024, 365056} {
		in := measuredPack()
		in.Settings.ContextTokens = tokens
		in.Settings.MaxRunning = 4
		got := evaluate(in, testCoefficients(), true)
		want := evaluate(withoutReads(in), testCoefficients(), true)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%d tokens with 4 slots: the verdict differs from the verdict with no measured sizes", tokens)
		}
	}
}

// TestCacheReadHoldsOnlyWhereItWasMeasured changes one condition at a time. The
// load of 199,883 tokens uses a point, so each change must remove that use: the
// verdict then equals the verdict with no measured sizes.
func TestCacheReadHoldsOnlyWhereItWasMeasured(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Input)
	}{
		{"the GPU has memory of its own", func(in *Input) { in.Machine.SharedGPU, in.Machine.DedicatedGPU = false, true }},
		{"the kind of memory is not known", func(in *Input) { in.Machine.SharedGPU = false }},
		{"Linux", func(in *Input) { in.Machine.System = SystemLinux }},
		{"the pool is held from the start", func(in *Input) { in.Settings.KVGrows = false }},
		{"a resident cache", func(in *Input) { in.Settings.KVResidentTokens = 131072 }},
		{"a plan of the engine", func(in *Input) { in.Plan = &EnginePlan{GPUFree: true} }},
		{"a key type that a person set", func(in *Input) { in.Settings.KType = "fp16" }},
		{"a value type that a person set", func(in *Input) { in.Settings.VType = "fp16" }},
		{"a drafter that a setting changes", func(in *Input) { in.Settings.DrafterChanged = true }},
		{"8 slots", func(in *Input) { in.Settings.MaxRunning = 8 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := measuredPack()
			in.Settings.ContextTokens = 199883
			if reflect.DeepEqual(evaluate(in, testCoefficients(), true), evaluate(withoutReads(in), testCoefficients(), true)) {
				t.Fatal("the load does not use a point before the change, so the case proves nothing")
			}
			tc.change(&in)
			got := evaluate(in, testCoefficients(), true)
			want := evaluate(withoutReads(in), testCoefficients(), true)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the verdict differs from the verdict with no measured sizes")
			}
		})
	}
}

// TestCacheReadNeverChangesAVerdict checks that no label and no longest context
// of the grid of TestStartPoolNeverMakesALabelWorse changes with the measured
// sizes: the search for the conversation that fits is the only reader (D1294,
// D1508). It runs the grid also with a point below the 3 GiB pool, which would
// change a verdict if a label read it.
func TestCacheReadNeverChangesAVerdict(t *testing.T) {
	c := testCoefficients()
	readSets := [][]CacheRead{
		measuredPack().CacheReads,
		{{Tokens: 1 << 20, Slots: 64, Bytes: 1 << 30}},
	}
	for _, sizeGiB := range []int64{1, 18, 32, 55, 86, 90, 123, 241} {
		for _, kvLayers := range []int64{1, 5, 40, 63} {
			for _, capGiB := range []int64{0, 8, 12, 16} {
				for _, limitGiB := range []int64{40, 64, 96, 100, 104, 127, 200} {
					for _, tokens := range []int64{256, 8192, 262144, 1048576} {
						in := keptPack(sizeGiB*1024, 1048576, kvLayers, capGiB)
						in.Settings.ContextTokens = tokens
						in.Machine.CommitLimitBytes = ptr(limitGiB * 1024 * mib)
						in.Machine.SharedGPU = true
						for _, reads := range readSets {
							with := in
							with.CacheReads = reads
							if got, want := Evaluate(with, c), Evaluate(in, c); !reflect.DeepEqual(got, want) {
								t.Fatalf("%d GiB, %d KV layers, cap %d, limit %d GiB, %d tokens: the verdict changed", sizeGiB, kvLayers, capGiB, limitGiB, tokens)
							}
							if got, want := LargestContext(with, c), LargestContext(in, c); !reflect.DeepEqual(got, want) {
								t.Fatalf("%d GiB, %d KV layers, cap %d, limit %d GiB, %d tokens: the longest contexts changed", sizeGiB, kvLayers, capGiB, limitGiB, tokens)
							}
						}
					}
				}
			}
		}
	}
}

// TestCacheReadNeverShortensTheRoom checks that the room of a conversation with
// the measured sizes is never shorter than without them, and that at least one
// commit limit gives a longer room. No answer counts as the launch context,
// because then the whole context fits.
func TestCacheReadNeverShortensTheRoom(t *testing.T) {
	c := testCoefficients()
	room := func(in Input) int64 {
		if got, ok := ConversationRoom(in, c); ok {
			return got
		}
		return 1048576
	}
	longer := false
	for limitGiB := int64(90); limitGiB <= 200; limitGiB += 2 {
		in := measuredPack()
		in.Machine.CommitLimitBytes = ptr(limitGiB * 1024 * mib)
		with, without := room(in), room(withoutReads(in))
		if with < without {
			t.Errorf("limit %d GiB: the room is %d tokens with the measured sizes and %d without", limitGiB, with, without)
		}
		if with > without {
			longer = true
		}
	}
	if !longer {
		t.Error("no commit limit gives a longer room with the measured sizes")
	}
}

// TestCacheReadIgnoresABadPoint checks that a point with a value that is not
// positive is not read: the verdict is the one with no measured sizes.
func TestCacheReadIgnoresABadPoint(t *testing.T) {
	bad := map[string]CacheRead{
		"zero tokens":     {Tokens: 0, Slots: 4, Bytes: 3640655872},
		"negative tokens": {Tokens: -199883, Slots: 4, Bytes: 3640655872},
		"zero slots":      {Tokens: 199883, Slots: 0, Bytes: 3640655872},
		"negative slots":  {Tokens: 199883, Slots: -4, Bytes: 3640655872},
		"zero bytes":      {Tokens: 199883, Slots: 4, Bytes: 0},
		"negative bytes":  {Tokens: 199883, Slots: 4, Bytes: -3640655872},
	}
	for name, r := range bad {
		t.Run(name, func(t *testing.T) {
			in := measuredPack()
			in.CacheReads = []CacheRead{r}
			in.Settings.ContextTokens = 199883
			in.Settings.MaxRunning = 4
			got := evaluate(in, testCoefficients(), true)
			want := evaluate(withoutReads(in), testCoefficients(), true)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the verdict differs from the verdict with no measured sizes")
			}
		})
	}
}
