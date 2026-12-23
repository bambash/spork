package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// evidenceOf returns the value of the evidence with the label, and whether
// the result has one.
func evidenceOf(r Result, label string) (string, bool) {
	for _, e := range r.Evidence {
		if e.Label == label {
			return e.Value, true
		}
	}
	return "", false
}

func TestMemoryShare(t *testing.T) {
	r := memoryShare(fixedProfile(sparkProfile())).Run(context.Background())
	if r.Status != apitypes.DoctorInfo || r.FieldNote != "FN-06" {
		t.Fatalf("status %s, field note %q; want info and FN-06", r.Status, r.FieldNote)
	}
	if v, _ := evidenceOf(r, "GPU share"); v != sizeText(96<<30) {
		t.Errorf("GPU share = %q, want %q", v, sizeText(96<<30))
	}
	if v, _ := evidenceOf(r, "Windows sees"); v != sizeText(30<<30) {
		t.Errorf("Windows sees = %q, want %q", v, sizeText(30<<30))
	}
	if !strings.Contains(r.Explanation, "NVIDIA app") || strings.Contains(r.Explanation, "MyASUS") {
		t.Errorf("explanation = %q, want the NVIDIA app and no MyASUS for this maker", r.Explanation)
	}

	asus := sparkProfile()
	asus.Device.Maker = "ASUS"
	r = memoryShare(fixedProfile(asus)).Run(context.Background())
	if !strings.Contains(r.Explanation, "MyASUS") {
		t.Errorf("explanation of an ASUS device = %q, want MyASUS", r.Explanation)
	}

	noMemory := sparkProfile()
	noMemory.Memory = nil
	r = memoryShare(fixedProfile(noMemory)).Run(context.Background())
	if _, ok := evidenceOf(r, "Windows sees"); ok {
		t.Errorf("evidence holds Windows sees without a memory reading: %+v", r.Evidence)
	}

	r = memoryShare(fixedProfile(notSparkProfile())).Run(context.Background())
	if r.Status != apitypes.DoctorInfo || !strings.Contains(r.Summary, "not one") {
		t.Errorf("not an RTX Spark: %s %q, want info that says it is not one", r.Status, r.Summary)
	}
}

// TestMemoryShareOnSparkWSL2 checks that the memory share under WSL2 names the
// RAM that Linux sees, and never the RAM that Windows sees (D1573).
func TestMemoryShareOnSparkWSL2(t *testing.T) {
	r := memoryShare(fixedProfile(sparkWSL2Profile())).Run(context.Background())
	if r.Status != apitypes.DoctorInfo || r.FieldNote != "FN-06" {
		t.Fatalf("status %s, field note %q; want info and FN-06", r.Status, r.FieldNote)
	}
	if v, _ := evidenceOf(r, "Linux sees"); v != sizeText(12<<30) {
		t.Errorf("Linux sees = %q, want %q", v, sizeText(12<<30))
	}
	if _, ok := evidenceOf(r, "Windows sees"); ok {
		t.Errorf("evidence holds Windows sees under WSL2: %+v", r.Evidence)
	}
	if strings.Contains(r.Summary, "Windows sees") || strings.Contains(r.Explanation, "MyASUS") {
		t.Errorf("summary %q or explanation %q names Windows sees or MyASUS", r.Summary, r.Explanation)
	}
	if !strings.Contains(r.Explanation, "Change it on Windows") {
		t.Errorf("explanation = %q, want the change on Windows", r.Explanation)
	}
}

func TestMemoryPagefile(t *testing.T) {
	const share = 96 << 30
	fixedSetting := func(initial int64) machine.PageFileSetting {
		return machine.PageFileSetting{Path: fixtureFolder + `\pagefile.sys`,
			Size: &machine.PageFileSize{InitialBytes: initial, MaximumBytes: initial}}
	}
	managed := machine.PageFileSetting{Path: `?:\pagefile.sys`, AnyDrive: true, SystemManaged: true}
	tests := []struct {
		name   string
		pf     *machine.PageFiles
		absent *machine.Absent
		status apitypes.DoctorStatus
		// text is a part of the explanation that the finding must hold, or empty.
		text string
	}{
		{"one fixed file at the share", &machine.PageFiles{Settings: []machine.PageFileSetting{fixedSetting(share)}},
			nil, apitypes.DoctorOK, ""},
		{"one fixed file above the share", &machine.PageFiles{Settings: []machine.PageFileSetting{fixedSetting(100 << 30)}},
			nil, apitypes.DoctorOK, ""},
		{"two fixed files that add up to the share", &machine.PageFiles{Settings: []machine.PageFileSetting{fixedSetting(48 << 30), fixedSetting(48 << 30)}},
			nil, apitypes.DoctorOK, ""},
		{"one fixed file below the share", &machine.PageFiles{Settings: []machine.PageFileSetting{fixedSetting(16 << 30)}},
			nil, apitypes.DoctorFail, "98304 MB"},
		{"fail explains the steps", &machine.PageFiles{Settings: []machine.PageFileSetting{fixedSetting(16 << 30)}},
			nil, apitypes.DoctorFail, "sysdm.cpl"},
		{"Windows-managed only", &machine.PageFiles{Settings: []machine.PageFileSetting{managed}},
			nil, apitypes.DoctorWarn, ""},
		{"Windows-managed plus a fixed file at the share", &machine.PageFiles{Settings: []machine.PageFileSetting{managed, fixedSetting(share)}},
			nil, apitypes.DoctorOK, ""},
		{"no page file", &machine.PageFiles{Settings: []machine.PageFileSetting{}},
			nil, apitypes.DoctorFail, ""},
		{"settings unreadable", nil,
			&machine.Absent{Code: machine.AbsentReadFailed, Message: "Example: read failed."},
			apitypes.DoctorWarn, "Example: read failed."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := sparkProfile()
			p.PageFiles = tt.pf
			p.PageFilesAbsent = tt.absent
			r := memoryPagefile(fixedProfile(p)).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if r.FieldNote != "FN-07" {
				t.Errorf("field note = %q, want FN-07", r.FieldNote)
			}
			if tt.text != "" && !strings.Contains(r.Explanation, tt.text) {
				t.Errorf("explanation = %q, want it to contain %q", r.Explanation, tt.text)
			}
		})
	}
	t.Run("not an RTX Spark", func(t *testing.T) {
		r := memoryPagefile(fixedProfile(notSparkProfile())).Run(context.Background())
		if r.Status != apitypes.DoctorInfo {
			t.Errorf("status = %s, want info", r.Status)
		}
	})
}

func TestMemoryHeadroomOnLinux(t *testing.T) {
	linux := func(enforced bool, charge, limit uint64) func() (winsys.MemoryStatus, error) {
		return func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 24 << 30,
				CommitChargeBytes: charge, CommitLimitBytes: limit,
				Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30, CommitEnforced: enforced}}, nil
		}
	}
	tests := []struct {
		name    string
		read    func() (winsys.MemoryStatus, error)
		commits bool
	}{
		{"a charge above a limit that is not enforced", linux(false, 40<<30, 30<<30), false},
		{"commit numbers of zero, not enforced", linux(false, 0, 0), false},
		{"the limit is enforced", linux(true, 40<<30, 130<<30), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := memoryHeadroom(fixedProfile(linuxProfile()), tt.read, true).Run(context.Background())
			if r.Status != apitypes.DoctorInfo {
				t.Errorf("status = %s, want info (%s)", r.Status, r.Summary)
			}
			for _, text := range []string{r.Summary, r.Explanation} {
				if strings.Contains(text, "Windows cannot commit") || strings.Contains(text, "Windows has") {
					t.Errorf("text %q names Windows", text)
				}
			}
			if r.FieldNote != "FN-78" {
				t.Errorf("field note = %q, want FN-78", r.FieldNote)
			}
			_, hasCharge := evidenceOf(r, "commit charge")
			_, hasLimit := evidenceOf(r, "commit limit")
			if hasCharge != tt.commits || hasLimit != tt.commits {
				t.Errorf("commit rows = %t and %t, want %t", hasCharge, hasLimit, tt.commits)
			}
			if _, ok := evidenceOf(r, "swap free"); !ok {
				t.Errorf("evidence = %+v, want the swap free", r.Evidence)
			}
		})
	}
}

func TestMemoryHeadroom(t *testing.T) {
	healthy := winsys.MemoryStatus{PhysicalTotalBytes: 30 << 30, PhysicalAvailableBytes: 12 << 30,
		CommitChargeBytes: 40 << 30, CommitLimitBytes: 130 << 30}
	tests := []struct {
		name   string
		read   func() (winsys.MemoryStatus, error)
		status apitypes.DoctorStatus
	}{
		{"values with commit free", func() (winsys.MemoryStatus, error) { return healthy, nil }, apitypes.DoctorInfo},
		{"commit at the limit", func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{CommitChargeBytes: 130 << 30, CommitLimitBytes: 130 << 30}, nil
		}, apitypes.DoctorWarn},
		{"commit above the limit", func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{CommitChargeBytes: 140 << 30, CommitLimitBytes: 130 << 30}, nil
		}, apitypes.DoctorWarn},
		{"not Windows", func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, winsys.ErrUnsupported }, apitypes.DoctorInfo},
		{"read fails", func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, errors.New("example") }, apitypes.DoctorWarn},
		{"no reader", nil, apitypes.DoctorWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := memoryHeadroom(fixedProfile(notSparkProfile()), tt.read, false).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
		})
	}

	t.Run("values of the healthy case", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(notSparkProfile()), func() (winsys.MemoryStatus, error) { return healthy, nil }, false).Run(context.Background())
		if !strings.Contains(r.Summary, sizeText(12<<30)) || !strings.Contains(r.Summary, sizeText(90<<30)) {
			t.Errorf("summary = %q, want the available RAM and the commit free", r.Summary)
		}
		if r.FieldNote != "FN-09" {
			t.Errorf("field note = %q, want FN-09", r.FieldNote)
		}
		if len(r.Evidence) != 5 || r.Evidence[0].Label != "available RAM" {
			t.Errorf("evidence = %+v, want five values, the first available RAM", r.Evidence)
		}
	})
	t.Run("commit above the limit shows no free commit", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(notSparkProfile()), func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{CommitChargeBytes: 140 << 30, CommitLimitBytes: 130 << 30}, nil
		}, false).Run(context.Background())
		if v, _ := evidenceOf(r, "commit free"); v != sizeText(0) {
			t.Errorf("commit free = %q, want %q", v, sizeText(0))
		}
	})
	t.Run("a failed read gives the error as evidence", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(notSparkProfile()), func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, errors.New("example") }, false).Run(context.Background())
		if _, ok := evidenceOf(r, "error"); !ok {
			t.Errorf("evidence = %+v, want an error entry", r.Evidence)
		}
	})
}

// TestMemoryHeadroomWarnsOnStrictCommit checks when the headroom check warns on
// Linux: only when the overcommit mode was read as 2 and the charge is at the
// commit limit.
func TestMemoryHeadroomWarnsOnStrictCommit(t *testing.T) {
	linux := func(charge, limit uint64, enforced, strict bool) func() (winsys.MemoryStatus, error) {
		return func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 20 << 30,
				CommitChargeBytes: charge, CommitLimitBytes: limit,
				Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30, CommitEnforced: enforced, CommitStrict: strict}}, nil
		}
	}
	const limit = 40 << 30
	tests := []struct {
		name string
		read func() (winsys.MemoryStatus, error)
		want apitypes.DoctorStatus
	}{
		{"strict and the charge at the limit", linux(limit, limit, true, true), apitypes.DoctorWarn},
		{"strict and the charge above the limit", linux(limit+1, limit, true, true), apitypes.DoctorWarn},
		{"strict and the charge below the limit", linux(limit-1, limit, true, true), apitypes.DoctorInfo},
		{"enforced, not strict, the charge above the limit", linux(limit+1, limit, true, false), apitypes.DoctorInfo},
		{"not enforced, the charge above the limit", linux(limit+1, limit, false, false), apitypes.DoctorInfo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := memoryHeadroom(fixedProfile(linuxProfile()), tt.read, true).Run(context.Background())
			if r.Status != tt.want {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.want, r.Summary)
			}
		})
	}
	t.Run("the warning names Linux and the overcommit mode", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(linuxProfile()), linux(limit, limit, true, true), true).Run(context.Background())
		if r.Summary != "Linux cannot commit more memory now, so a load fails." {
			t.Errorf("summary = %q", r.Summary)
		}
		if !strings.HasPrefix(r.Explanation, "The system refuses memory above its commit limit, because vm.overcommit_memory is 2.") {
			t.Errorf("explanation = %q, want it to start with the overcommit mode", r.Explanation)
		}
	})
	t.Run("a failed read names Linux", func(t *testing.T) {
		failing := func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, errors.New("example") }
		r := memoryHeadroom(fixedProfile(linuxProfile()), failing, true).Run(context.Background())
		if r.Summary != "Spork could not read the memory of Linux." {
			t.Errorf("summary = %q", r.Summary)
		}
		if _, ok := evidenceOf(r, "error"); !ok {
			t.Errorf("evidence = %+v, want an error entry", r.Evidence)
		}
	})
	t.Run("a nil reader names Linux", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(linuxProfile()), nil, true).Run(context.Background())
		if !strings.Contains(r.Summary, "Linux") || strings.Contains(r.Summary, "Windows") {
			t.Errorf("summary = %q, want the word Linux and no word Windows", r.Summary)
		}
	})
}

// wsl2Memory returns the counters of Linux for a total RAM, with the memory
// limit of the control group that the reader gives. Nothing else of the group
// is in use, so the memory that the limit leaves is the limit.
func wsl2Memory(total uint64, limitRead bool, limit uint64) func() (winsys.MemoryStatus, error) {
	return func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: total, PhysicalAvailableBytes: 10 << 30,
			Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30,
				LimitRead: limitRead, LimitBytes: limit, LimitAvailableBytes: limit}}, nil
	}
}

// rtx5080WSL2Profile is a machine under WSL2 with an NVIDIA GPU that is not an
// RTX Spark. Its verdict is not spark_wsl2.
func rtx5080WSL2Profile() machine.Profile {
	p := sparkWSL2Profile()
	p.GPU = &machine.GPU{Name: "Example RTX 5080", DriverVersion: "570.00", MemoryShareBytes: 16 << 30}
	p.Verdict = machine.Verdict{Kind: machine.VerdictRTXLinux, Reason: "Example reason."}
	return p
}

// TestMemoryHeadroomUnderWSL2 checks the warning about the buffer of Basalt
// under WSL2. It warns only on an RTX Spark with no memory limit on Spork and
// a buffer of at least 8 GiB (D1573-5, FN-88).
func TestMemoryHeadroomUnderWSL2(t *testing.T) {
	const noLimit = 0
	tests := []struct {
		name      string
		profile   machine.Profile
		total     uint64
		limitRead bool
		limit     uint64
		status    apitypes.DoctorStatus
	}{
		{"20 GiB and no limit warns", sparkWSL2Profile(), 20 << 30, true, noLimit, apitypes.DoctorWarn},
		{"20 GiB with a limit of 9 GiB does not warn", sparkWSL2Profile(), 20 << 30, true, 9 << 30, apitypes.DoctorInfo},
		{"12 GiB and no limit does not warn", sparkWSL2Profile(), 12 << 30, true, noLimit, apitypes.DoctorInfo},
		{"15.2 GiB and no limit does not warn until the next measurement", sparkWSL2Profile(), 15<<30 + 200<<20, true, noLimit, apitypes.DoctorInfo},
		{"the limit is not read, so no warning", sparkWSL2Profile(), 20 << 30, false, noLimit, apitypes.DoctorInfo},
		{"an RTX 5080 under WSL2 with 32 GiB does not warn", rtx5080WSL2Profile(), 32 << 30, true, noLimit, apitypes.DoctorInfo},
		{"Linux without WSL2 with 20 GiB does not warn", linuxProfile(), 20 << 30, true, noLimit, apitypes.DoctorInfo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := wsl2Memory(tt.total, tt.limitRead, tt.limit)
			r := memoryHeadroom(fixedProfile(tt.profile), read, true).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if v, ok := evidenceOf(r, "memory limit of Spork"); !ok {
				t.Errorf("evidence has no memory limit row: %+v", r.Evidence)
			} else if tt.limitRead && tt.limit == noLimit && v != "none" {
				t.Errorf("memory limit row = %q, want none", v)
			}
			if _, ok := evidenceOf(r, "most that Basalt locks by itself"); ok != (tt.profile.Verdict.Kind == machine.VerdictSparkWSL2) {
				t.Errorf("buffer row present = %t, want it only on an RTX Spark under WSL2", ok)
			}
			// The warning gives its own explanation, so the words of WSL2 are for the other rows.
			if tt.status == apitypes.DoctorInfo && tt.profile.Linux != nil && tt.profile.Linux.WSL2 &&
				!strings.Contains(r.Explanation, "Linux takes this RAM from Windows") {
				t.Errorf("explanation = %q, want the words of WSL2", r.Explanation)
			}
			if tt.profile.Linux == nil && strings.Contains(r.Explanation, "Windows") {
				t.Errorf("explanation = %q, want no word about Windows without WSL2", r.Explanation)
			}
		})
	}

	t.Run("the warning names the three ways in order of ease", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(sparkWSL2Profile()), wsl2Memory(20<<30, true, noLimit), true).Run(context.Background())
		if r.Summary != "Basalt can take more RAM than Windows can spare." || r.FieldNote != "FN-88" {
			t.Fatalf("summary %q, field note %q; want the warning and FN-88", r.Summary, r.FieldNote)
		}
		if !strings.Contains(r.Explanation, "a trial stopped a load with an 8.77 GiB buffer while the free RAM of Windows fell. 4,079 MiB was left.") {
			t.Errorf("explanation = %q, want the trial fact with its numbers", r.Explanation)
		}
		if !strings.Contains(r.Explanation, "Doctor does not read the launch settings, so this warning stays after you set resident-budget-gib.") {
			t.Errorf("explanation = %q, want the sentence on the launch settings", r.Explanation)
		}
		a := strings.Index(r.Explanation, "resident-budget-gib in the launch settings")
		b := strings.Index(r.Explanation, ".wslconfig")
		c := strings.Index(r.Explanation, "MemoryMax")
		if a < 0 || b <= a || c <= b {
			t.Errorf("explanation = %q, want resident-budget-gib, .wslconfig and MemoryMax in that order", r.Explanation)
		}
		if !strings.Contains(r.Explanation, "Spork sets none of these.") {
			t.Errorf("explanation = %q, want the note that Spork sets none of them", r.Explanation)
		}
	})

	t.Run("the buffer row never shows more than the limit of the unit", func(t *testing.T) {
		r := memoryHeadroom(fixedProfile(sparkWSL2Profile()), wsl2Memory(20<<30, true, 4<<30), true).Run(context.Background())
		v, ok := evidenceOf(r, "most that Basalt locks by itself")
		if !ok || v != "up to "+sizeText(4<<30) {
			t.Errorf("buffer row = %q, want at most the limit of 4 GiB, %q", v, "up to "+sizeText(4<<30))
		}
		r = memoryHeadroom(fixedProfile(sparkWSL2Profile()), wsl2Memory(20<<30, true, noLimit), true).Run(context.Background())
		if v, _ := evidenceOf(r, "most that Basalt locks by itself"); v != "up to "+sizeText(9<<30) {
			t.Errorf("buffer row with no limit = %q, want 45%% of 20 GiB, %q", v, "up to "+sizeText(9<<30))
		}
	})

	t.Run("the strict commit warning comes first and hides this one", func(t *testing.T) {
		const limit = 40 << 30
		read := func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{PhysicalTotalBytes: 20 << 30, PhysicalAvailableBytes: 10 << 30,
				CommitChargeBytes: limit, CommitLimitBytes: limit,
				Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30,
					CommitEnforced: true, CommitStrict: true, LimitRead: true}}, nil
		}
		r := memoryHeadroom(fixedProfile(sparkWSL2Profile()), read, true).Run(context.Background())
		if r.Status != apitypes.DoctorWarn || r.Summary != "Linux cannot commit more memory now, so a load fails." {
			t.Errorf("status %s, summary %q; want the strict commit warning", r.Status, r.Summary)
		}
		if r.FieldNote != "FN-78" {
			t.Errorf("field note = %q, want FN-78", r.FieldNote)
		}
	})

	t.Run("a profile that cannot be read gives the words of before", func(t *testing.T) {
		r := memoryHeadroom(failingProfile(), wsl2Memory(20<<30, true, noLimit), true).Run(context.Background())
		if r.Status != apitypes.DoctorInfo || strings.Contains(r.Explanation, "Linux takes this RAM") {
			t.Errorf("status %s, explanation %q; want info and the words of before", r.Status, r.Explanation)
		}
	})
}
