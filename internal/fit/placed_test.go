package fit

import "testing"

// The numbers of these tests come from a second read of the fit verdicts on the
// reference machine, after the soft terms. The packs are invented and carry the
// sizes of the read.

// keptMachine is the kept reading of the second read: a 96 GiB share, 10.4 GiB
// of available RAM, and 35.2 GiB committed of a 126.5 GiB commit limit.
func keptMachine() Machine {
	m := readMachine()
	m.AvailableRAMBytes = ptr(int64(10650 * mib))
	m.CommitChargeBytes = ptr(int64(36045 * mib))
	return m
}

// keptPack returns a pack of the second read with a cache that grows with the
// conversations, at the context that the pack states. Each KV layer of 4 heads
// of 128 dimensions in fp16 holds 2 GiB at 1,048,576 tokens. A cap of 0 GiB is
// no cap.
func keptPack(sizeMiB, contextTokens, kvLayers, capGiB int64) Input {
	m := readPack(sizeMiB, kvLayers)
	m.ContextTokens = contextTokens
	s := Settings{ContextTokens: contextTokens, KVGrows: true}
	if capGiB > 0 {
		s.ResidentBudgetBytes = ptr(capGiB * 1024 * mib)
	}
	return Input{Engine: EngineBasalt, Model: m, Settings: s, Machine: keptMachine()}
}

// TestPlacedTierLabelsOfTheRead checks the label and the binding limit of each
// pack of the second read. Packs 7 and 8 fit: their weights and their cache fit
// on the GPU, and the RAM holds only the part that FN-48 records. Pack 1 is
// larger than the share. Pack 3 and pack 2 are tight by the cache of the whole
// context. Packs 2, 4, 5 and 6 have no cap, so the engine sizes the tier.
func TestPlacedTierLabelsOfTheRead(t *testing.T) {
	cases := []struct {
		name    string
		in      Input
		label   Label
		binding LimitCode
	}{
		{"pack 1, 241.2 GiB, cap 8", keptPack(246989, 1048576, 40, 8), LabelTight, LimitGPUMemory},
		{"pack 2, 18.3 GiB, no cap", keptPack(18739, 1048576, 36, 0), LabelTight, LimitCommit},
		{"pack 3, 55.1 GiB, cap 8", keptPack(56422, 1048576, 63, 8), LabelTight, LimitGPUMemory},
		{"pack 4, 18.0 GiB, no cap", keptPack(18432, 1048576, 26, 0), LabelTight, LimitLockedRAM},
		{"pack 5, 19.7 GiB, no cap", keptPack(20173, 262144, 32, 0), LabelTight, LimitLockedRAM},
		{"pack 6, 20.1 GiB, no cap", keptPack(20582, 262144, 32, 0), LabelTight, LimitLockedRAM},
		{"pack 7, 32.0 GiB, cap 8", keptPack(32768, 1048576, 5, 8), LabelFits, LimitLockedRAM},
		{"pack 8, 57.1 GiB, cap 8", keptPack(58470, 1048576, 5, 8), LabelFits, LimitCommit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := evalChecked(t, tc.in, testCoefficients())
			if v.Label != tc.label {
				t.Errorf("label %q, want %q: reasons %v", v.Label, tc.label, v.Reasons)
			}
			if v.Binding != tc.binding {
				t.Errorf("binding %q, want %q", v.Binding, tc.binding)
			}
			for _, l := range v.Limits {
				if l.Status == StatusOver {
					t.Errorf("%s is over, want no limit over", l.Code)
				}
			}
		})
	}
}

// TestPlacedTierTerms checks the RAM tier of each limit. The locked-RAM limit
// counts the cap. The Windows RAM and the commit limits count the weights that
// the placement leaves off the GPU, at least the part of FN-48 and at most the
// cap.
func TestPlacedTierTerms(t *testing.T) {
	cases := []struct {
		name   string
		in     Input
		bytes  int64
		source Source
		note   string
	}{
		{"the weights fit on the GPU", keptPack(32768, 1048576, 5, 8), 1536 * mib, SourceEstimate, "FN-48"},
		{"4 GiB of weights stay off the GPU", func() Input {
			in := keptPack(32768, 1048576, 5, 8)
			in.Settings.VRAMReserveBytes = ptr(int64(69632 * mib))
			return in
		}(), 4096 * mib, SourceEngine, ""},
		{"the cap holds less than the weights off the GPU", keptPack(246989, 1048576, 40, 8), 8192 * mib, SourceSetting, ""},
		{"a cap below the part of FN-48", keptPack(32768, 1048576, 5, 1), 1024 * mib, SourceSetting, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := evalChecked(t, tc.in, testCoefficients())
			locked := termOf(t, limitOf(t, v, LimitLockedRAM), TermRAMTier)
			if want := *tc.in.Settings.ResidentBudgetBytes; !locked.Known || locked.Bytes != want || locked.Source != SourceSetting || locked.Soft {
				t.Errorf("locked_ram ram_tier %+v, want the cap of %d bytes, setting, not soft", locked, want)
			}
			for _, code := range []LimitCode{LimitWindowsRAM, LimitCommit} {
				got := termOf(t, limitOf(t, v, code), TermRAMTier)
				if !got.Known || got.Bytes != tc.bytes || got.Source != tc.source || got.Note != tc.note {
					t.Errorf("%s ram_tier %+v, want %d bytes, source %q, note %q", code, got, tc.bytes, tc.source, tc.note)
				}
				if soft := code == LimitWindowsRAM; got.Soft != soft {
					t.Errorf("%s ram_tier soft %v, want %v", code, got.Soft, soft)
				}
			}
		})
	}
}

// TestPlacedTierNoCapStaysUnknown checks that a pack with no cap keeps an
// unknown tier with the reason ram_tier_engine_decides, even when its weights
// fit on the GPU. FN-46 records a pack that fits the share and failed with no
// cap.
func TestPlacedTierNoCapStaysUnknown(t *testing.T) {
	v := evalChecked(t, keptPack(18432, 1048576, 26, 0), testCoefficients())
	for _, code := range []LimitCode{LimitWindowsRAM, LimitLockedRAM, LimitCommit} {
		if tier := termOf(t, limitOf(t, v, code), TermRAMTier); tier.Known {
			t.Errorf("%s ram_tier %+v, want unknown", code, tier)
		}
	}
	if !hasReasonOf(v, ReasonRAMTierEngineDecides) {
		t.Errorf("reasons %v lack ram_tier_engine_decides", v.Reasons)
	}
}

// TestPlacedTierCapAboveTheLockRatio checks that a cap at or above the lock
// ratio still refuses the load when the weights fit on the GPU. The engine
// checks the cap at the start, and FN-46 records failures by the cap.
func TestPlacedTierCapAboveTheLockRatio(t *testing.T) {
	for _, capGiB := range []int64{13, 16} {
		v := evalChecked(t, keptPack(32768, 1048576, 5, capGiB), testCoefficients())
		if v.Label != LabelWillNotFit || v.Binding != LimitLockedRAM {
			t.Errorf("cap %d GiB: label %q binding %q, want will_not_fit and locked_ram", capGiB, v.Label, v.Binding)
		}
	}
}

// TestSoftCacheContext checks the context at which a cache that grows with the
// conversations fits beside the rest of each limit.
func TestSoftCacheContext(t *testing.T) {
	c := testCoefficients()
	t.Run("pack 3: the commit limit gives the context", func(t *testing.T) {
		in := keptPack(56422, 1048576, 63, 8)
		tokens, ok := SoftCacheContext(in, c)
		if !ok || tokens != 202752 {
			t.Fatalf("context %d %v, want 202752 true", tokens, ok)
		}
		in.Settings.ContextTokens = tokens
		if v := evalChecked(t, in, c); v.Label != LabelFits {
			t.Errorf("label at %d tokens %q, want fits", tokens, v.Label)
		}
		in.Settings.ContextTokens = tokens + contextStep
		if v := evalChecked(t, in, c); v.Label != LabelTight {
			t.Errorf("label at %d tokens %q, want tight", tokens+contextStep, v.Label)
		}
	})
	for _, tc := range []struct {
		name string
		in   Input
	}{
		{"pack 1: the weights fill the GPU", keptPack(246989, 1048576, 40, 8)},
		{"the cache is held from the start", func() Input {
			in := keptPack(56422, 1048576, 63, 8)
			in.Settings.KVGrows = false
			return in
		}()},
		{"the launch context is 256 tokens", func() Input {
			in := keptPack(56422, 1048576, 63, 8)
			in.Settings.ContextTokens = contextStep
			return in
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tokens, ok := SoftCacheContext(tc.in, c); ok {
				t.Errorf("context %d, want none", tokens)
			}
		})
	}
}

// TestUncappedTierHoldsOnlyWhereItWasMeasured checks the measured tier of a load
// with no cap. The tier holds only in the one case that FN-46 records: the pack
// is at most 61.9 GB, its weights fit on the GPU, Windows sees 45 to 48 GiB, and
// the GPU share is at least 78 GiB. One step outside any of these conditions
// gives an unknown tier and the label tight.
func TestUncappedTierHoldsOnlyWhereItWasMeasured(t *testing.T) {
	base := func() Input {
		pk := fp8Pack()
		pk.SizeBytes = 59005 * mib
		return Input{Engine: EngineBasalt, Model: pk, Settings: basaltCap(0), Machine: split80()}
	}

	t.Run("the recorded case", func(t *testing.T) {
		v := evalChecked(t, base(), testCoefficients())
		for _, code := range []LimitCode{LimitWindowsRAM, LimitLockedRAM, LimitCommit} {
			tier := termOf(t, limitOf(t, v, code), TermRAMTier)
			if !tier.Known || tier.Bytes != 16384*mib || tier.Source != SourceEstimate || tier.Note != "FN-46" {
				t.Errorf("%s ram_tier %+v, want 16384 MiB, estimate, FN-46", code, tier)
			}
		}
		if hasReasonOf(v, ReasonRAMTierEngineDecides) {
			t.Errorf("reasons %v hold ram_tier_engine_decides, want none", v.Reasons)
		}
		if v.Label != LabelFits {
			t.Errorf("label %q, want fits", v.Label)
		}
	})

	cases := []struct {
		name string
		in   func() Input
	}{
		{"pack one byte above the measured size", func() Input {
			in := base()
			in.Model.SizeBytes = basaltUncappedPackBytes + 1
			return in
		}},
		{"Windows RAM one byte under 45 GiB", func() Input {
			in := base()
			in.Machine.WindowsRAMBytes = 45<<30 - 1
			return in
		}},
		{"Windows RAM one byte over 48 GiB", func() Input {
			in := base()
			in.Machine.WindowsRAMBytes = 48<<30 + 1
			return in
		}},
		{"GPU share one byte under 78 GiB", func() Input {
			in := base()
			in.Machine.GPUShareBytes = 78<<30 - 1
			return in
		}},
		{"weights not all on the GPU", func() Input {
			in := base()
			in.Settings.VRAMReserveBytes = ptr(int64(30 << 30))
			return in
		}},
		{"80 GB split is not the machine: 96 GB split", func() Input {
			in := base()
			in.Machine = split96()
			return in
		}},
		{"a plan with no RAM tier", func() Input {
			in := base()
			in.Plan = &EnginePlan{GPUFree: true}
			return in
		}},
		{"a resident cache, which FN-46 does not record", func() Input {
			in := base()
			in.Settings.KVResidentTokens = 524288
			return in
		}},
		{"a Linux system, where the Windows driver does not apply", func() Input {
			in := base()
			in.Machine.System = SystemLinux
			return in
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := evalChecked(t, tc.in(), testCoefficients())
			if tier := termOf(t, limitOf(t, v, LimitLockedRAM), TermRAMTier); tier.Known {
				t.Errorf("locked_ram ram_tier %+v, want unknown", tier)
			}
			if v.Label != LabelTight {
				t.Errorf("label %q, want tight: reasons %v", v.Label, v.Reasons)
			}
		})
	}
}

// TestUncappedTierHoldsAtItsExactBounds checks that each bound of the measured
// case is inclusive: the pack of exactly the bound size, the Windows RAM at
// exactly the band, and the share at exactly 78 GiB each give a known tier.
func TestUncappedTierHoldsAtItsExactBounds(t *testing.T) {
	base := func() Input {
		pk := fp8Pack()
		pk.SizeBytes = 59005 * mib
		return Input{Engine: EngineBasalt, Model: pk, Settings: basaltCap(0), Machine: split80()}
	}
	cases := []struct {
		name string
		in   func() Input
	}{
		{"pack of exactly 61,871,688,510 bytes", func() Input {
			in := base()
			in.Model.SizeBytes = basaltUncappedPackBytes
			return in
		}},
		{"Windows RAM of exactly 45 GiB", func() Input {
			in := base()
			in.Machine.WindowsRAMBytes = 45 << 30
			return in
		}},
		{"Windows RAM of exactly 48 GiB", func() Input {
			in := base()
			in.Machine.WindowsRAMBytes = 48 << 30
			return in
		}},
		{"GPU share of exactly 78 GiB", func() Input {
			in := base()
			in.Machine.GPUShareBytes = 78 << 30
			return in
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := evalChecked(t, tc.in(), testCoefficients())
			if tier := termOf(t, limitOf(t, v, LimitLockedRAM), TermRAMTier); !tier.Known {
				t.Errorf("locked_ram ram_tier %+v, want a known tier", tier)
			}
		})
	}
}

// TestUncappedTierIsSoftInEveryLimit checks that the estimated tier cannot make a
// label will not fit. Qwen4 35B-A3B NVFP4 has 32 GiB of weights and no cap at the
// 80 GB split. Its hard commit sum is 36 GiB. With a commit limit of 44 GiB the
// estimate would make the sum 52 GiB, which passes the limit with the hard terms
// alone, so the commit limit is tight and not over.
func TestUncappedTierIsSoftInEveryLimit(t *testing.T) {
	m := split80()
	m.CommitLimitBytes = ptr(int64(44 * 1024 * mib))
	pk := Model{Format: "pack", SizeBytes: 32768 * mib, OnDisk: true, Quant: "NVFP4", Geometry: Geometry{
		Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256,
	}}
	// The cache pool grows with the conversations, as the default does, so the
	// cache of the whole context is soft and not in the hard commit sum.
	s := Settings{ContextTokens: 1048576, KVGrows: true}
	v := evalChecked(t, Input{Engine: EngineBasalt, Model: pk, Settings: s, Machine: m}, testCoefficients())
	commit := limitOf(t, v, LimitCommit)
	if commit.Status != StatusTight {
		t.Errorf("commit status %q, want tight: sum %d, capacity %d", commit.Status, commit.SumBytes, commit.CapacityBytes)
	}
	if v.Label == LabelWillNotFit {
		t.Errorf("label %q, want no will_not_fit from the estimate: reasons %v", v.Label, v.Reasons)
	}
	if tier := termOf(t, commit, TermRAMTier); !tier.Known || !tier.Soft {
		t.Errorf("commit ram_tier %+v, want a known soft term", tier)
	}
}
