package fit

import "testing"

// basaltCap returns Basalt settings with a RAM cap in GiB. A zero cap is no cap.
func basaltCap(gib int64) Settings {
	s := Settings{ContextTokens: 1048576, KType: "int8", VType: "int8"}
	if gib > 0 {
		s.ResidentBudgetBytes = ptr(gib * 1024 * mib)
	}
	return s
}

// bigBasalt is the big pack with the defaults of the context and the cache,
// which are 8192 tokens and fp16.
func bigBasalt(gib int64) Settings {
	s := Settings{}
	if gib > 0 {
		s.ResidentBudgetBytes = ptr(gib * 1024 * mib)
	}
	return s
}

// allPass is the status of every limit of a load that fits.
var allPass = map[LimitCode]Status{
	LimitGPUMemory:  StatusPass,
	LimitWindowsRAM: StatusPass,
	LimitLockedRAM:  StatusPass,
	LimitCommit:     StatusPass,
	LimitDisk:       StatusPass,
}

// withStatus returns allPass with some statuses changed.
func withStatus(changes map[LimitCode]Status) map[LimitCode]Status {
	out := map[LimitCode]Status{}
	for k, v := range allPass {
		out[k] = v
	}
	for k, v := range changes {
		out[k] = v
	}
	return out
}

// recordedRow is one case of the field notes. The binding is "" when the
// fit model leaves it open. The statuses are the ones the case asserts.
type recordedRow struct {
	name     string
	note     string
	in       Input
	label    Label
	binding  LimitCode
	statuses map[LimitCode]Status
	// streamed is the streamed bytes to assert, or -1 when the case does not assert it.
	streamed int64
	reasons  []Reason
}

// recordedRows are the cases of the fit model reference table. Each row names the note
// it comes from. A row that the fit model cannot match without the engine's plan
// asserts tight, and the comment says why.
func recordedRows() []recordedRow {
	fp8In := func(s Settings, m Machine) Input {
		return Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: s, Machine: m}
	}
	fp8In59005 := func(s Settings, m Machine) Input {
		pk := fp8Pack()
		pk.SizeBytes = 59005 * mib
		return Input{Engine: EngineBasalt, Model: pk, Settings: s, Machine: m}
	}
	bigIn := func(s Settings, m Machine) Input {
		return Input{Engine: EngineBasalt, Model: bigPack(), Settings: s, Machine: m}
	}
	// withCommit is split96 with a commit limit set by the page file.
	commit96 := split96()
	commit96.CommitLimitBytes = ptr(int64(47606 * mib))
	// availRAM is split96 with less available RAM.
	avail5 := split96()
	avail5.AvailableRAMBytes = ptr(int64(5120 * mib))
	// the GGUF loads with the expert cache of the GPU share minus the reserve.
	expertSettings := func(cache int64) Settings {
		return Settings{CPUMoE: true, ExpertCacheBytes: ptr(cache * mib), MMap: ptr(true)}
	}
	vllmSettings := Settings{ContextTokens: 65536, KType: "fp8", VType: "fp8"}
	vllmIn := func(m Machine) Input {
		return Input{Engine: EngineVLLM, Model: fp8Safetensors(), Settings: vllmSettings, Machine: m}
	}
	return []recordedRow{
		{
			name:  "01 fp8 pack, cap 8, kv int8, 1M context, split96",
			note:  "FN-39, FN-46",
			in:    fp8In(basaltCap(8), split96()),
			label: LabelFits, statuses: allPass, streamed: 0,
		},
		{
			// With no cap the engine sizes its tier itself. The fit model does not claim
			// either outcome without the engine's plan.
			name:     "02 fp8 pack, no cap, split96 (failed)",
			note:     "FN-46",
			in:       fp8In(basaltCap(0), split96()),
			label:    LabelTight,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusUnknown, LimitWindowsRAM: StatusUnknown, LimitCommit: StatusUnknown}),
			streamed: -1,
			reasons:  []Reason{ReasonRAMTierEngineDecides},
		},
		{
			// The pack of FN-46 is 61.9 GB, which is 59,005 MiB, not the 63,386 MiB
			// of fp8Pack. At the 80 GB split it loaded with no cap, so uncappedTier
			// gives it a known tier and the label fits.
			name:     "03 fp8 pack at 61.9 GB, no cap, split80 (loaded)",
			note:     "FN-46",
			in:       fp8In59005(basaltCap(0), split80()),
			label:    LabelFits,
			statuses: allPass,
			streamed: 0,
		},
		{
			// A pack above the recorded size has no measured tier, so the label stays tight.
			name:     "03b fp8 pack above the recorded size, no cap, split80",
			note:     "FN-46",
			in:       fp8In(basaltCap(0), split80()),
			label:    LabelTight,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusUnknown, LimitWindowsRAM: StatusUnknown, LimitCommit: StatusUnknown}),
			streamed: -1,
			reasons:  []Reason{ReasonRAMTierEngineDecides},
		},
		{
			name:     "04 big pack, cap 8, vram reserve 2048, split96",
			note:     "FN-39, FN-46",
			in:       bigIn(func() Settings { s := bigBasalt(8); s.VRAMReserveBytes = ptr(int64(2048 * mib)); return s }(), split96()),
			label:    LabelStreams,
			statuses: allPass,
			// The 5 % margin of the GPU share rounds up in bytes, so the
			// streamed bytes are not a whole number of MiB: 13,657 MiB less 0.8 MiB.
			streamed: 14319563572,
		},
		{
			name:     "05 big pack, cap 12, split96 (failed)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(12), split96()),
			label:    LabelWillNotFit,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusOver}),
			streamed: -1,
		},
		{
			name:     "06 big pack, cap 16, split96 (failed)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(16), split96()),
			label:    LabelWillNotFit,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusOver, LimitWindowsRAM: StatusTight}),
			streamed: -1,
		},
		{
			name:     "07 big pack, no cap, split96 (failed)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(0), split96()),
			label:    LabelTight,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusUnknown, LimitWindowsRAM: StatusUnknown, LimitCommit: StatusUnknown}),
			streamed: -1,
			reasons:  []Reason{ReasonRAMTierEngineDecides},
		},
		{
			name:     "08 big pack, cap 16, split80 (loaded)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(16), split80()),
			label:    LabelStreams,
			statuses: allPass,
			streamed: 21029 * mib,
		},
		{
			name:     "09 big pack, cap 20, split80 (failed)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(20), split80()),
			label:    LabelWillNotFit,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusOver}),
			streamed: -1,
		},
		{
			name:     "10 big pack, cap 10, split80 (loaded)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(10), split80()),
			label:    LabelStreams,
			statuses: allPass,
			streamed: 27173 * mib,
		},
		{
			name:     "11 big pack, no cap, split80 (failed)",
			note:     "FN-46",
			in:       bigIn(bigBasalt(0), split80()),
			label:    LabelTight,
			binding:  LimitLockedRAM,
			statuses: withStatus(map[LimitCode]Status{LimitLockedRAM: StatusUnknown, LimitWindowsRAM: StatusUnknown, LimitCommit: StatusUnknown}),
			streamed: -1,
			reasons:  []Reason{ReasonRAMTierEngineDecides},
		},
		{
			name:     "12 fp8 pack, cap 8, page file 16384 MiB (commit limit 47606), split96",
			note:     "FN-07",
			in:       fp8In(basaltCap(8), commit96),
			label:    LabelWillNotFit,
			binding:  LimitCommit,
			statuses: withStatus(map[LimitCode]Status{LimitCommit: StatusOver}),
			streamed: -1,
		},
		// At its RAM floor the engine runs slower and does not fail, so the
		// terms of the Windows RAM are soft and the limit is tight.
		{
			name:     "13 fp4 pack, cap 8, available 11264 MiB, split96 (slower)",
			note:     "FN-09",
			in:       Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: avail5},
			label:    LabelTight,
			binding:  LimitWindowsRAM,
			statuses: withStatus(map[LimitCode]Status{LimitWindowsRAM: StatusTight}),
			streamed: -1,
		},
		{
			name: "14 IQ1_M GGUF, cpu-moe, mmap, expert cache = share - 15000 MiB, split96",
			note: "FN-51",
			// The stated context of 8,192 tokens is the default context, so the
			// cache of the keys and the values lies in the reserve at the default.
			in: Input{Engine: EngineLlamaCpp, Model: withContext(bigGGUF(), 8192),
				Settings: expertSettings(98304 - 15000), Machine: split96()},
			label:    LabelStreams,
			statuses: allPass,
			streamed: 10392 * mib,
			reasons:  []Reason{ReasonKVInsideReserve},
		},
		{
			name: "15 IQ2_M GGUF, cpu-moe, mmap, expert cache = share - 18000 MiB, split96",
			note: "FN-51",
			in: Input{Engine: EngineLlamaCpp, Model: func() Model { m := withContext(bigGGUF(), 8192); m.Quant = "IQ2_M"; return m }(),
				Settings: expertSettings(98304 - 18000), Machine: split96()},
			label:    LabelStreams,
			statuses: allPass,
			streamed: 13392 * mib,
			reasons:  []Reason{ReasonKVInsideReserve},
		},
		{
			name:     "16 vLLM fp8 checkpoint, max-model-len 65536, kv fp8, split96",
			note:     "engine comparison",
			in:       vllmIn(split96()),
			label:    LabelFits,
			statuses: allPass,
			streamed: 0,
		},
		{
			name: "17 as row 16, disk free 20480 MiB",
			note: "FN-64",
			in: func() Input {
				in := vllmIn(split96())
				in.Machine.DiskFreeBytes = ptr(int64(20480 * mib))
				return in
			}(),
			label:    LabelWillNotFit,
			binding:  LimitDisk,
			statuses: withStatus(map[LimitCode]Status{LimitDisk: StatusOver}),
			streamed: -1,
		},
		{
			name:     "18 fp4 pack, cap 8, default context, split96",
			note:     "reference speeds",
			in:       Input{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: split96()},
			label:    LabelFits,
			statuses: allPass,
			streamed: 0,
		},
	}
}

// TestRecordedCases checks each row of the field notes: the label, the binding
// limit, the status of the limits that the row names, the streamed bytes and
// the trail.
func TestRecordedCases(t *testing.T) {
	c := testCoefficients()
	for _, row := range recordedRows() {
		t.Run(row.name, func(t *testing.T) {
			v := evalChecked(t, row.in, c)
			if v.Label != row.label {
				t.Errorf("label %q, want %q (note %s)", v.Label, row.label, row.note)
			}
			if row.binding != "" && v.Binding != row.binding {
				t.Errorf("binding %q, want %q", v.Binding, row.binding)
			}
			for code, want := range row.statuses {
				if got := limitOf(t, v, code).Status; got != want {
					t.Errorf("%s status %q, want %q", code, got, want)
				}
			}
			if row.streamed >= 0 && v.StreamedBytes != row.streamed {
				t.Errorf("streamed %d, want %d", v.StreamedBytes, row.streamed)
			}
			for _, r := range row.reasons {
				if !hasReasonOf(v, r) {
					t.Errorf("reasons %v lack %q", v.Reasons, r)
				}
			}
		})
	}
}

// TestCommitChargeOfAnIdleMachineDoesNotRefuseALoadThatWorked checks that the
// commit charge of a Basalt load stays soft. Row 04 records a load that worked,
// but not its commit charge. With the idle charge of the reference machine,
// 36,045 MiB, the commit sum of the fit model passes the limit. A hard charge
// would then give will_not_fit to that load, so the limit is only tight (FN-46).
func TestCommitChargeOfAnIdleMachineDoesNotRefuseALoadThatWorked(t *testing.T) {
	m := split96()
	m.CommitChargeBytes = ptr(int64(36045 * mib))
	s := bigBasalt(8)
	s.VRAMReserveBytes = ptr(int64(2048 * mib))
	v := evalChecked(t, Input{Engine: EngineBasalt, Model: bigPack(), Settings: s, Machine: m}, testCoefficients())
	commit := limitOf(t, v, LimitCommit)
	if commit.Status != StatusTight || commit.SumBytes <= commit.CapacityBytes {
		t.Errorf("commit limit %q with sum %d and capacity %d, want tight with the sum above the capacity",
			commit.Status, commit.SumBytes, commit.CapacityBytes)
	}
	if v.Label != LabelTight {
		t.Errorf("label %q, want %q: the soft commit charge must not refuse the load", v.Label, LabelTight)
	}
}

// TestRecordedCasesWithPlan checks row 2 with the engine's plan. The plan of a
// 13.7 GiB tier turns the tight case into a failure on locked_ram, when the GPU
// is free. When the GPU is busy, the plan is ignored and the row stays tight.
func TestRecordedCasesWithPlan(t *testing.T) {
	c := testCoefficients()
	// 13.7 GiB is 14,029 MiB, rounded to a whole MiB.
	tier := int64(14029 * mib)
	base := Input{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(0), Machine: split96()}

	t.Run("gpu free: the plan gives the tier", func(t *testing.T) {
		in := base
		in.Plan = &EnginePlan{GPUFree: true, RAMTierBytes: ptr(tier)}
		v := evalChecked(t, in, c)
		if v.Label != LabelWillNotFit || v.Binding != LimitLockedRAM {
			t.Fatalf("label %q binding %q, want will_not_fit and locked_ram", v.Label, v.Binding)
		}
		if v.Plan != PlanUsed {
			t.Errorf("plan %q, want %q", v.Plan, PlanUsed)
		}
		if got := limitOf(t, v, LimitLockedRAM).Status; got != StatusOver {
			t.Errorf("locked_ram %q, want over", got)
		}
	})

	t.Run("gpu busy: the plan is ignored", func(t *testing.T) {
		in := base
		in.Plan = &EnginePlan{GPUFree: false, RAMTierBytes: ptr(tier)}
		v := evalChecked(t, in, c)
		if v.Label != LabelTight || v.Binding != LimitLockedRAM {
			t.Fatalf("label %q binding %q, want tight and locked_ram", v.Label, v.Binding)
		}
		if v.Plan != PlanIgnoredGPUBusy {
			t.Errorf("plan %q, want %q", v.Plan, PlanIgnoredGPUBusy)
		}
		if !hasReasonOf(v, ReasonPlanGPUBusy) {
			t.Errorf("reasons %v lack plan_gpu_busy", v.Reasons)
		}
	})
}

// TestLockedRAMRecordedPoints checks row 19: the locked-RAM limit alone, on a
// machine with 31,232 MiB of Windows RAM. A 8,499 MiB tier passes, and a 13,004
// MiB tier is over.
func TestLockedRAMRecordedPoints(t *testing.T) {
	c := testCoefficients()
	m := Machine{WindowsRAMBytes: 31232 * mib}
	for _, tc := range []struct {
		name   string
		locked int64
		want   Status
	}{
		{"worked, 8499 MiB (FN-08)", 8499, StatusPass},
		{"failed, 13004 MiB (FN-08)", 13004, StatusOver},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newState(Input{Engine: EngineBasalt, Machine: m}, c)
			l := st.lockedLimit([]Term{known(TermRAMTier, tc.locked*mib, SourceSetting, "FN-08")})
			checkLimit(t, l)
			if l.Status != tc.want {
				t.Errorf("status %q, want %q", l.Status, tc.want)
			}
		})
	}
}
