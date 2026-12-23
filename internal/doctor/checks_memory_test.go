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
			r := memoryHeadroom(tt.read, true).Run(context.Background())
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
			r := memoryHeadroom(tt.read, false).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
		})
	}

	t.Run("values of the healthy case", func(t *testing.T) {
		r := memoryHeadroom(func() (winsys.MemoryStatus, error) { return healthy, nil }, false).Run(context.Background())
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
		r := memoryHeadroom(func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{CommitChargeBytes: 140 << 30, CommitLimitBytes: 130 << 30}, nil
		}, false).Run(context.Background())
		if v, _ := evidenceOf(r, "commit free"); v != sizeText(0) {
			t.Errorf("commit free = %q, want %q", v, sizeText(0))
		}
	})
	t.Run("a failed read gives the error as evidence", func(t *testing.T) {
		r := memoryHeadroom(func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, errors.New("example") }, false).Run(context.Background())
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
			r := memoryHeadroom(tt.read, true).Run(context.Background())
			if r.Status != tt.want {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.want, r.Summary)
			}
		})
	}
	t.Run("the warning names Linux and the overcommit mode", func(t *testing.T) {
		r := memoryHeadroom(linux(limit, limit, true, true), true).Run(context.Background())
		if r.Summary != "Linux cannot commit more memory now, so a load fails." {
			t.Errorf("summary = %q", r.Summary)
		}
		if !strings.HasPrefix(r.Explanation, "The system refuses memory above its commit limit, because vm.overcommit_memory is 2.") {
			t.Errorf("explanation = %q, want it to start with the overcommit mode", r.Explanation)
		}
	})
	t.Run("a failed read names Linux", func(t *testing.T) {
		failing := func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, errors.New("example") }
		r := memoryHeadroom(failing, true).Run(context.Background())
		if r.Summary != "Spork could not read the memory of Linux." {
			t.Errorf("summary = %q", r.Summary)
		}
		if _, ok := evidenceOf(r, "error"); !ok {
			t.Errorf("evidence = %+v, want an error entry", r.Evidence)
		}
	})
	t.Run("a nil reader names Linux", func(t *testing.T) {
		r := memoryHeadroom(nil, true).Run(context.Background())
		if !strings.Contains(r.Summary, "Linux") || strings.Contains(r.Summary, "Windows") {
			t.Errorf("summary = %q, want the word Linux and no word Windows", r.Summary)
		}
	})
}
