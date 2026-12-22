package fit

import (
	"reflect"
	"testing"
)

// linuxCard is a Linux machine with a 16 GiB card. The commit limit is not
// enforced, so it is nil. The numbers are invented.
func linuxCard() Machine {
	return Machine{
		GPUShareBytes:     16303 * mib,
		WindowsRAMBytes:   32000 * mib,
		AvailableRAMBytes: ptr(int64(24000 * mib)),
		DiskFreeBytes:     ptr(int64(512000 * mib)),
		System:            SystemLinux,
	}
}

// smallGGUF is an 8 GiB GGUF file on disk, with the MoE geometry.
func smallGGUF() Model {
	return Model{Format: "gguf", SizeBytes: 8192 * mib, OnDisk: true, Quant: "Q4_K_M", Geometry: moeGeometry()}
}

// llamaInput loads smallGGUF in llama.cpp on the machine m, with the context of
// the tests.
func llamaInput(m Machine) Input {
	return Input{
		Engine:   EngineLlamaCpp,
		Model:    smallGGUF(),
		Settings: Settings{ContextTokens: 8192},
		Machine:  m,
	}
}

// evalLinux evaluates the input and checks each limit that the verdict holds.
// It does not use checkTrail, which expects the five limits of Windows.
func evalLinux(t *testing.T, in Input) Verdict {
	t.Helper()
	v := Evaluate(in, testCoefficients())
	for _, l := range v.Limits {
		checkLimit(t, l)
	}
	return v
}

// codes returns the codes of the limits of a verdict, in order.
func codes(v Verdict) []LimitCode {
	out := make([]LimitCode, 0, len(v.Limits))
	for _, l := range v.Limits {
		out = append(out, l.Code)
	}
	return out
}

func TestLinuxModelFits(t *testing.T) {
	in := llamaInput(linuxCard())
	v := evalLinux(t, in)
	if v.Label != LabelFits {
		t.Fatalf("label %q, want %q", v.Label, LabelFits)
	}
	want := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitDisk}
	if got := codes(v); !reflect.DeepEqual(got, want) {
		t.Errorf("limits %v, want %v", got, want)
	}
	if len(v.Reasons) != 0 {
		t.Errorf("reasons %v, want none", v.Reasons)
	}

	// The same input on Windows has no commit reading and no locked RAM reading,
	// so the unknown limits make it tight.
	win := linuxCard()
	win.System = SystemWindows
	if got := evalLinux(t, llamaInput(win)).Label; got != LabelTight {
		t.Errorf("Windows label %q, want %q", got, LabelTight)
	}
}

func TestLinuxNeverRunsThePageFileRule(t *testing.T) {
	// A commit limit of 24192 MiB is below the RAM and the page file is smaller
	// than the GPU share. The rule would fire on Windows.
	m := linuxCard()
	m.CommitLimitBytes = ptr(int64(24192 * mib))
	m.CommitChargeBytes = ptr(int64(1024 * mib))
	v := evalLinux(t, llamaInput(m))
	if hasReasonOf(v, ReasonPageFileBelowShare) {
		t.Errorf("reasons %v hold %q", v.Reasons, ReasonPageFileBelowShare)
	}
	if limitOf(t, v, LimitCommit).PageFileBelowShare {
		t.Errorf("commit limit says the page file is below the share")
	}

	// With no commit limit the rule cannot run either.
	none := linuxCard()
	if hasReasonOf(evalLinux(t, llamaInput(none)), ReasonPageFileBelowShare) {
		t.Errorf("no commit limit: %q set", ReasonPageFileBelowShare)
	}
}

func TestLinuxStrictCommit(t *testing.T) {
	t.Run("unknown term", func(t *testing.T) {
		// Mode 2 is enforced. The GPU allocations are not measured, so the limit
		// is unknown, and the label is tight.
		m := linuxCard()
		m.CommitLimitBytes = ptr(int64(40000 * mib))
		m.CommitChargeBytes = ptr(int64(5000 * mib))
		v := evalLinux(t, llamaInput(m))
		commit := limitOf(t, v, LimitCommit)
		if commit.Status != StatusUnknown {
			t.Errorf("commit status %q, want %q", commit.Status, StatusUnknown)
		}
		if v.Label != LabelTight {
			t.Errorf("label %q, want %q", v.Label, LabelTight)
		}
	})

	t.Run("hard RAM terms over the limit", func(t *testing.T) {
		// The weights and the process are in RAM, so the hard terms alone pass the
		// limit of 8000 MiB: 5000 + 8192 + 512 MiB.
		m := linuxCard()
		m.CommitLimitBytes = ptr(int64(8000 * mib))
		m.CommitChargeBytes = ptr(int64(5000 * mib))
		in := llamaInput(m)
		in.Settings.MMap = ptr(false)
		in.Settings.GPULayers = ptr(0)
		v := evalLinux(t, in)
		commit := limitOf(t, v, LimitCommit)
		if commit.Status != StatusOver {
			t.Errorf("commit status %q, want %q", commit.Status, StatusOver)
		}
		if v.Label != LabelWillNotFit {
			t.Errorf("label %q, want %q", v.Label, LabelWillNotFit)
		}
		for _, term := range commit.Terms {
			if term.Code == TermWeightsGPU {
				t.Errorf("commit sum holds GPU term %q", term.Code)
			}
		}
	})
}

func TestLinuxLockedRAMIsNotMeasured(t *testing.T) {
	for _, capGiB := range []int64{8, 24} {
		in := Input{
			Engine:   EngineBasalt,
			Model:    fp4Pack(),
			Settings: Settings{ResidentBudgetBytes: ptr(capGiB * 1024 * mib)},
			Machine:  linuxCard(),
		}
		v := evalLinux(t, in)
		locked := limitOf(t, v, LimitLockedRAM)
		if locked.Status != StatusUnknown {
			t.Errorf("cap %d GiB: locked status %q, want %q", capGiB, locked.Status, StatusUnknown)
		}
		if locked.CapacityKnown {
			t.Errorf("cap %d GiB: locked capacity is known", capGiB)
		}
		if !hasReasonOf(v, ReasonSplitUntested) {
			t.Errorf("cap %d GiB: reasons %v lack %q", capGiB, v.Reasons, ReasonSplitUntested)
		}
		if v.Label != LabelTight {
			t.Errorf("cap %d GiB: label %q, want %q", capGiB, v.Label, LabelTight)
		}
	}

	// The same 24 GiB cap on Windows is over the measured ratio.
	win := Input{
		Engine:   EngineBasalt,
		Model:    fp4Pack(),
		Settings: Settings{ResidentBudgetBytes: ptr(int64(24 * 1024 * mib))},
		Machine:  split96(),
	}
	win.Machine.System = SystemWindows
	if got := limitOf(t, evalLinux(t, win), LimitLockedRAM).Status; got != StatusOver {
		t.Errorf("Windows 24 GiB cap: locked status %q, want %q", got, StatusOver)
	}
}

func TestLinuxLockedRAMLeftOutWithoutALock(t *testing.T) {
	// A llama.cpp load locks no RAM, so the locked-RAM limit is not in the list.
	v := evalLinux(t, llamaInput(linuxCard()))
	for _, l := range v.Limits {
		if l.Code == LimitLockedRAM {
			t.Errorf("locked_ram listed for a load that locks nothing")
		}
	}
}

func TestLinuxBasaltWithoutACapIsTight(t *testing.T) {
	in := Input{Engine: EngineBasalt, Model: fp4Pack(), Machine: linuxCard()}
	v := evalLinux(t, in)
	if !hasReasonOf(v, ReasonRAMTierEngineDecides) {
		t.Errorf("reasons %v lack %q", v.Reasons, ReasonRAMTierEngineDecides)
	}
	if v.Label != LabelTight {
		t.Errorf("label %q, want %q", v.Label, LabelTight)
	}
}

// TestLinuxBasaltIsNeverWillNotFitFromTheLockRatio pins the decision on the
// locked RAM of Basalt. The resident budget is an upper bound. What the engine
// locks under it is not measured on Linux, and a pack smaller than the budget
// may load. So a budget above the total RAM is tight, not will_not_fit, and the
// locked-RAM limit is unknown with split_untested for every budget.
func TestLinuxBasaltIsNeverWillNotFitFromTheLockRatio(t *testing.T) {
	for _, budget := range []*int64{nil, ptr(int64(8 * 1024 * mib)), ptr(int64(32000 * mib)), ptr(int64(40 * 1024 * mib)), ptr(int64(60 * 1024 * mib))} {
		in := Input{
			Engine:   EngineBasalt,
			Model:    fp8Pack(),
			Settings: Settings{ResidentBudgetBytes: budget},
			Machine:  linuxCard(),
		}
		v := evalLinux(t, in)
		if v.Label != LabelTight {
			t.Errorf("budget %v: label %q, want %q", budget, v.Label, LabelTight)
		}
		if budget == nil {
			continue
		}
		if got := limitOf(t, v, LimitLockedRAM).Status; got != StatusUnknown {
			t.Errorf("budget %d: locked status %q, want %q", *budget, got, StatusUnknown)
		}
		if !hasReasonOf(v, ReasonSplitUntested) {
			t.Errorf("budget %d: reasons %v lack %q", *budget, v.Reasons, ReasonSplitUntested)
		}
	}
}

func TestLinuxLowRAM(t *testing.T) {
	m := linuxCard()
	m.AvailableRAMBytes = ptr(int64(1000 * mib))

	basalt := Input{
		Engine:   EngineBasalt,
		Model:    fp4Pack(),
		Settings: Settings{ResidentBudgetBytes: ptr(int64(8 * 1024 * mib))},
		Machine:  m,
	}
	v := evalLinux(t, basalt)
	if got := limitOf(t, v, LimitWindowsRAM).Status; got != StatusTight {
		t.Errorf("Basalt windows_ram %q, want %q", got, StatusTight)
	}
	if v.Label != LabelTight {
		t.Errorf("Basalt label %q, want %q", v.Label, LabelTight)
	}

	llama := llamaInput(m)
	llama.Settings.MMap = ptr(false)
	llama.Settings.GPULayers = ptr(0)
	if got := evalLinux(t, llama).Label; got != LabelWillNotFit {
		t.Errorf("llama.cpp label %q, want %q", got, LabelWillNotFit)
	}
}

func TestLinuxCardIsNotSystemMemory(t *testing.T) {
	// Two Linux machines that differ only in the card.
	smallCard := linuxCard()
	bigCard := linuxCard()
	bigCard.GPUShareBytes = 24576 * mib
	small := evalLinux(t, llamaInput(smallCard))
	big := evalLinux(t, llamaInput(bigCard))

	// The same limits apply to both, in the same order.
	if a, b := codes(small), codes(big); !reflect.DeepEqual(a, b) {
		t.Fatalf("limits differ with the card: %v and %v", a, b)
	}
	// Every limit other than gpu_memory is identical.
	for _, code := range []LimitCode{LimitWindowsRAM, LimitDisk} {
		a, b := limitOf(t, small, code), limitOf(t, big, code)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s differs with the card: %+v and %+v", code, a, b)
		}
	}
	// gpu_memory follows the card.
	a, b := limitOf(t, small, LimitGPUMemory), limitOf(t, big, LimitGPUMemory)
	if a.CapacityBytes == b.CapacityBytes {
		t.Errorf("gpu_memory capacity does not follow the card: %d", a.CapacityBytes)
	}
	// The label can differ only through gpu_memory: when the labels differ, the
	// gpu_memory status differs too.
	if small.Label != big.Label && a.Status == b.Status {
		t.Errorf("label %q and %q differ, but gpu_memory is %q in both", small.Label, big.Label, a.Status)
	}

	// The commit limit is the same for both cards on Linux. A commit limit of
	// 52000 MiB with 32000 MiB of RAM is a page file of 20000 MiB: above the
	// share of the small card and below the share of the big one. The page-file
	// rule of Windows would tell the two cards apart, and Linux does not run it.
	withCommit := func(m Machine) Machine {
		m.CommitLimitBytes = ptr(int64(52000 * mib))
		m.CommitChargeBytes = ptr(int64(5000 * mib))
		return m
	}
	smallCommit := limitOf(t, evalLinux(t, llamaInput(withCommit(smallCard))), LimitCommit)
	bigCommit := limitOf(t, evalLinux(t, llamaInput(withCommit(bigCard))), LimitCommit)
	if smallCommit.Status != bigCommit.Status || smallCommit.CapacityBytes != bigCommit.CapacityBytes ||
		smallCommit.PageFileBelowShare != bigCommit.PageFileBelowShare {
		t.Errorf("commit_limit differs with the card on Linux: %+v and %+v", smallCommit, bigCommit)
	}
	if smallCommit.PageFileBelowShare || bigCommit.PageFileBelowShare {
		t.Errorf("commit_limit on Linux says the page file is below the share: %+v and %+v", smallCommit, bigCommit)
	}

	// The same numbers on Windows tell the two cards apart. That proves the
	// test above can fail.
	windowsSmall, windowsBig := withCommit(smallCard), withCommit(bigCard)
	windowsSmall.System, windowsBig.System = SystemWindows, SystemWindows
	onWindowsSmall := limitOf(t, Evaluate(llamaInput(windowsSmall), testCoefficients()), LimitCommit)
	onWindowsBig := limitOf(t, Evaluate(llamaInput(windowsBig), testCoefficients()), LimitCommit)
	if onWindowsSmall.PageFileBelowShare == onWindowsBig.PageFileBelowShare {
		t.Errorf("on Windows the page file rule does not tell the cards apart: %v and %v",
			onWindowsSmall.PageFileBelowShare, onWindowsBig.PageFileBelowShare)
	}
}

// TestLinuxMissingCoefficients checks the limits of a verdict without
// coefficients. On Linux the locked-RAM limit is left out, and the commit limit
// comes only when the system enforces it. Windows keeps its five limits.
func TestLinuxMissingCoefficients(t *testing.T) {
	missing := func(in Input) Verdict { return Evaluate(in, Coefficients{}) }

	got := missing(llamaInput(linuxCard()))
	if want := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitDisk}; !reflect.DeepEqual(codes(got), want) {
		t.Errorf("limits = %v, want %v", codes(got), want)
	}
	if got.Label != LabelTight {
		t.Errorf("label = %q, want %q", got.Label, LabelTight)
	}

	withLimit := linuxCard()
	withLimit.CommitLimitBytes = ptr(int64(52000 * mib))
	got = missing(llamaInput(withLimit))
	if want := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitCommit, LimitDisk}; !reflect.DeepEqual(codes(got), want) {
		t.Errorf("limits with a commit limit = %v, want %v", codes(got), want)
	}

	windows := llamaInput(linuxCard())
	windows.Machine.System = SystemWindows
	want := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitLockedRAM, LimitCommit, LimitDisk}
	if got := codes(missing(windows)); !reflect.DeepEqual(got, want) {
		t.Errorf("Windows limits = %v, want %v", got, want)
	}
}

// TestLinuxCommitReadingIsNotMissing checks the reason of an enforced commit
// limit. Every value of the reading is present, so no reading is missing. A nil
// charge is the only case that gives the reason.
func TestLinuxCommitReadingIsNotMissing(t *testing.T) {
	t.Run("large limit, every value read", func(t *testing.T) {
		m := linuxCard()
		m.CommitLimitBytes = ptr(int64(40000 * mib))
		m.CommitChargeBytes = ptr(int64(5000 * mib))
		v := evalLinux(t, llamaInput(m))
		if got := limitOf(t, v, LimitCommit).Status; got != StatusUnknown {
			t.Errorf("commit status %q, want %q", got, StatusUnknown)
		}
		if v.Label != LabelTight {
			t.Errorf("label %q, want %q", v.Label, LabelTight)
		}
		if hasReasonOf(v, ReasonReadingMissing) {
			t.Errorf("reasons %v hold %q, but every value was read", v.Reasons, ReasonReadingMissing)
		}
	})

	t.Run("nil charge gives the reason", func(t *testing.T) {
		m := linuxCard()
		m.CommitLimitBytes = ptr(int64(40000 * mib))
		v := evalLinux(t, llamaInput(m))
		if !hasReasonOf(v, ReasonReadingMissing) {
			t.Errorf("reasons %v lack %q for a nil charge", v.Reasons, ReasonReadingMissing)
		}
	})
}
