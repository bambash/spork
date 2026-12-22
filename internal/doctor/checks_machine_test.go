package doctor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// fixtureFolder is an invented user folder. No finding may show it.
const fixtureFolder = `X:\Users\fixture-user`

// sparkProfile returns the profile of an invented RTX Spark that Spork is
// tested on: a 96 GB share, 30 GB that Windows sees, one fixed page file of
// 100 GB, and a driver that Spork is tested with.
func sparkProfile() machine.Profile {
	return machine.Profile{
		Device:  &machine.Device{Maker: "Example Maker", Model: "Example Laptop 16", FirmwareVersion: "1.0"},
		Windows: &machine.Windows{Version: "10.0", Build: 28000, Architecture: machine.ArchARM64},
		GPU:     &machine.GPU{Name: "Example GPU", DriverVersion: "620.05", MemoryShareBytes: 96 << 30},
		Memory:  &machine.Memory{VisibleBytes: 30 << 30},
		PageFiles: &machine.PageFiles{
			Settings: []machine.PageFileSetting{{Path: fixtureFolder + `\pagefile.sys`,
				Size: &machine.PageFileSize{InitialBytes: 100 << 30, MaximumBytes: 120 << 30}}},
			Existing: []string{fixtureFolder + `\pagefile.sys`},
		},
		Disks: []machine.Disk{{Name: "X:", FreeBytes: 1 << 40, TotalBytes: 2 << 40,
			Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: fixtureFolder + `\Spork`}}}},
		Verdict: machine.Verdict{Kind: machine.VerdictSpark, Reason: "Example reason."},
	}
}

// notSparkProfile returns the profile of a system that is not Windows, as
// Spork reads it there.
func notSparkProfile() machine.Profile {
	return machine.Profile{
		WindowsAbsent: &machine.Absent{Code: machine.AbsentNotSupported, Message: "Example: this system is not Windows."},
		GPUAbsent:     &machine.Absent{Code: machine.AbsentToolMissing, Message: "Example: no NVIDIA tool."},
		Verdict:       machine.Verdict{Kind: machine.VerdictNotSpark, Reason: "This system is not Windows."},
	}
}

// fixedProfile returns a profile source that gives p.
func fixedProfile(p machine.Profile) *profileSource {
	return newProfileSource(func(context.Context) (machine.Profile, error) { return p, nil },
		func() time.Time { return exampleTime })
}

// failingProfile returns a profile source whose read fails.
func failingProfile() *profileSource {
	return newProfileSource(func(context.Context) (machine.Profile, error) {
		return machine.Profile{}, errors.New("example: the read of the profile failed")
	}, nil)
}

// installedVC is a VCRuntime reader of an installed runtime.
func installedVC() (winsys.VCRuntime, error) {
	return winsys.VCRuntime{Installed: 1, Version: "v14.40.33810.00"}, nil
}

// resultText joins the texts of a result, for searches.
func resultText(r Result) string {
	parts := []string{r.Summary, r.Explanation}
	for _, e := range r.Evidence {
		parts = append(parts, e.Label, e.Value)
	}
	return strings.Join(parts, " ")
}

// linuxProfile returns the profile of an invented Linux system, as Spork reads
// it there: no Windows facts, and the verdict that it is not an RTX Spark.
func linuxProfile() machine.Profile {
	return machine.Profile{
		WindowsAbsent: &machine.Absent{Code: machine.AbsentNotSupported, Message: "Spork does not read this part of the profile on Linux."},
		GPUAbsent:     &machine.Absent{Code: machine.AbsentToolMissing, Message: "Example: no NVIDIA tool."},
		Disks: []machine.Disk{{Name: "/", FreeBytes: 1 << 40, TotalBytes: 2 << 40,
			Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: "/example/home/spork"}}}},
		Verdict: machine.Verdict{Kind: machine.VerdictNotSpark, Reason: "This system is Linux. Spork does not identify an RTX Spark on Linux."},
	}
}

// TestNoCheckNamesWindowsOnLinux runs the checks outside the Spork group on a
// Linux system, with four memory readers. No title, summary, explanation or
// evidence names Windows, a page file or a drive.
func TestNoCheckNamesWindowsOnLinux(t *testing.T) {
	healthy := func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 20 << 30,
			CommitChargeBytes: 5 << 30, CommitLimitBytes: 40 << 30,
			Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30, CommitEnforced: false}}, nil
	}
	atLimit := func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 1 << 30,
			CommitChargeBytes: 40 << 30, CommitLimitBytes: 40 << 30,
			Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 0, CommitEnforced: true, CommitStrict: true}}, nil
	}
	failing := func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{}, errors.New("example: the memory counters could not be read")
	}
	readers := map[string]func() (winsys.MemoryStatus, error){
		"healthy":             healthy,
		"failing":             failing,
		"nil":                 nil,
		"mode 2 at the limit": atLimit,
	}
	words := regexp.MustCompile(`(?i)windows|page file|\bdrive\b`)
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			deps := testDeps(t)
			deps.GOOS = "linux"
			deps.Profile = func(context.Context) (machine.Profile, error) { return linuxProfile(), nil }
			deps.Memory = read
			deps.Env = fakeEnv{}
			checks := machineChecks(deps)
			if len(checks) == 0 {
				t.Fatal("no checks outside the Spork group")
			}
			for _, c := range checks {
				r := c.Run(context.Background())
				for _, text := range []string{c.Title, r.Summary, r.Explanation} {
					if words.MatchString(text) {
						t.Errorf("the check %s names Windows on Linux: %q", c.ID, text)
					}
				}
				for _, e := range r.Evidence {
					if words.MatchString(e.Label) || words.MatchString(e.Value) {
						t.Errorf("the check %s names Windows on Linux in the evidence %q: %q", c.ID, e.Label, e.Value)
					}
				}
			}
		})
	}
}

// machineChecks returns the checks of the registry outside the Spork group.
// They read only the sources of deps.
func machineChecks(deps Deps) []Check {
	var out []Check
	for _, c := range Registry(deps) {
		if c.Group != GroupSpork {
			out = append(out, c)
		}
	}
	return out
}

func TestProfileSourceSharesOneRead(t *testing.T) {
	now := exampleTime
	reads, fail := 0, false
	s := newProfileSource(func(context.Context) (machine.Profile, error) {
		reads++
		if fail {
			return machine.Profile{}, errors.New("example failure")
		}
		return sparkProfile(), nil
	}, func() time.Time { return now })
	ctx := context.Background()
	for range 3 {
		if _, err := s.get(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 {
		t.Fatalf("reads = %d after three gets, want 1", reads)
	}
	now = now.Add(profileMaxAge)
	fail = true
	if _, err := s.get(ctx); err == nil {
		t.Fatal("get with a failing read gave no error")
	}
	fail = false
	if _, err := s.get(ctx); err != nil {
		t.Fatal(err)
	}
	if reads != 3 {
		t.Errorf("reads = %d, want 3: an old profile and a failed read are read again", reads)
	}
}

func TestProfileSourceWithoutReader(t *testing.T) {
	if _, err := newProfileSource(nil, nil).get(context.Background()); !errors.Is(err, errNoProfile) {
		t.Errorf("error = %v, want errNoProfile", err)
	}
}

func TestMachineIdentity(t *testing.T) {
	untested := sparkProfile()
	untested.Verdict = machine.Verdict{Kind: machine.VerdictSparkUntested, Reason: "Example reason."}
	unknown := sparkProfile()
	unknown.GPU = nil
	unknown.GPUAbsent = &machine.Absent{Code: machine.AbsentToolFailed, Message: "Example: the tool failed."}
	unknown.Verdict = machine.Verdict{Kind: machine.VerdictUnknown, Reason: "Example reason."}
	tests := []struct {
		name   string
		source *profileSource
		status apitypes.DoctorStatus
	}{
		{"tested RTX Spark", fixedProfile(sparkProfile()), apitypes.DoctorOK},
		{"untested RTX Spark", fixedProfile(untested), apitypes.DoctorInfo},
		{"not an RTX Spark", fixedProfile(notSparkProfile()), apitypes.DoctorWarn},
		{"cannot tell", fixedProfile(unknown), apitypes.DoctorWarn},
		{"profile read fails", failingProfile(), apitypes.DoctorWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := machineIdentity(tt.source, false).Run(context.Background())
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if tt.name != "profile read fails" && (len(r.Evidence) != 3 || r.Evidence[0].Label != "device") {
				t.Errorf("evidence = %+v, want device, windows and gpu", r.Evidence)
			}
		})
	}
}

func TestOnlyOnSpark(t *testing.T) {
	noGPU := sparkProfile()
	noGPU.GPU = nil
	untested := sparkProfile()
	untested.Verdict.Kind = machine.VerdictSparkUntested
	unknown := sparkProfile()
	unknown.Verdict.Kind = machine.VerdictUnknown
	tests := []struct {
		name    string
		profile machine.Profile
		err     error
		skipped bool
	}{
		{"spark", sparkProfile(), nil, false},
		{"untested spark", untested, nil, false},
		{"not spark", notSparkProfile(), nil, true},
		{"unknown", unknown, nil, true},
		{"spark without a GPU", noGPU, nil, true},
		{"read error", machine.Profile{}, errors.New("example"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, skipped := onlyOnSpark(tt.profile, tt.err)
			if skipped != tt.skipped {
				t.Fatalf("skipped = %v, want %v", skipped, tt.skipped)
			}
			if skipped && r.Status != apitypes.DoctorInfo {
				t.Errorf("status of a skip = %s, want info", r.Status)
			}
		})
	}
}

func TestMachineChecksHoldNoPersonalData(t *testing.T) {
	small := sparkProfile()
	small.PageFiles.Settings[0].Size.InitialBytes = 1 << 30
	for _, p := range []machine.Profile{sparkProfile(), small, notSparkProfile()} {
		src := fixedProfile(p)
		checks := []Check{machineIdentity(src, false), driverVersion(src), memoryShare(src), memoryPagefile(src), runtimeVCRedist(src, installedVC)}
		for _, c := range checks {
			text := resultText(c.Run(context.Background()))
			if strings.Contains(text, "fixture-user") || strings.Contains(text, `X:\`) {
				t.Errorf("the finding of %s shows a path: %q", c.ID, text)
			}
		}
	}
}

func TestNotSparkGetsOneDeduction(t *testing.T) {
	deps := testDeps(t)
	deps.Profile = func(context.Context) (machine.Profile, error) { return notSparkProfile(), nil }
	deps.Memory = func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{}, winsys.ErrUnsupported }
	deps.VCRuntime = func() (winsys.VCRuntime, error) { return winsys.VCRuntime{}, winsys.ErrUnsupported }
	deps.WebView2 = func() (winsys.WebView2Runtime, error) { return winsys.WebView2Runtime{}, winsys.ErrUnsupported }
	d, err := NewWith(deps, machineChecks(deps)...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Grade != apitypes.DoctorGradeB || !slices.Equal(report.Deductions, []string{"machine.identity"}) {
		t.Errorf("grade %s with deductions %v, want B with machine.identity only", report.Grade, report.Deductions)
	}
}

func TestSparkWithGoodFactsGetsGradeA(t *testing.T) {
	deps := testDeps(t)
	deps.Profile = func(context.Context) (machine.Profile, error) { return sparkProfile(), nil }
	deps.Memory = func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: 30 << 30, PhysicalAvailableBytes: 12 << 30,
			CommitChargeBytes: 40 << 30, CommitLimitBytes: 130 << 30}, nil
	}
	deps.VCRuntime = installedVC
	deps.WebView2 = func() (winsys.WebView2Runtime, error) { return winsys.WebView2Runtime{Machine: "120.0.2210.91"}, nil }
	d, err := NewWith(deps, machineChecks(deps)...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Grade != apitypes.DoctorGradeA || len(report.Deductions) != 0 {
		t.Errorf("grade %s with deductions %v, want A with none", report.Grade, report.Deductions)
	}
	var ids []string
	for _, g := range report.Groups {
		ids = append(ids, g.ID)
	}
	if !slices.Equal(ids, []string{GroupMachine, GroupMemory, GroupRuntimes, GroupStorage, GroupEnv}) {
		t.Errorf("groups = %v, want machine, memory, runtimes, storage, environment", ids)
	}
}
