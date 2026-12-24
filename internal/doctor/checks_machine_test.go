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
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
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
		Verdict: machine.Verdict{Kind: machine.VerdictNotSpark, Reason: "This system is Linux. Spork found no NVIDIA RTX GPU. Example: no NVIDIA tool."},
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
	words := regexp.MustCompile(`(?i)windows|page file|\bdrive\b|laptop`)
	// A healthy copy of Basalt makes the engine check run, and it names no Windows either.
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	rec.Managed = &enginemgr.Managed{Check: "passed", CheckAt: exampleTime}
	profiles := map[string]machine.Profile{"no RTX GPU": linuxProfile(), "RTX GPU": rtxLinuxProfile()}
	for profileName, profile := range profiles {
		for name, read := range readers {
			t.Run(profileName+", memory "+name, func(t *testing.T) {
				deps := testDeps(t)
				deps.GOOS = "linux"
				deps.Profile = func(context.Context) (machine.Profile, error) { return profile, nil }
				deps.Memory = read
				deps.Env = healthyEnv()
				deps.Engines = engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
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
		{"spark under WSL2", sparkWSL2Profile(), nil, false},
		{"not spark", notSparkProfile(), nil, true},
		{"Linux with an RTX GPU", rtxLinuxProfile(), nil, true},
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

// rtxLinuxProfile returns the profile of an invented Linux system with an RTX
// GPU, as Spork reads it there: no Windows facts, and the verdict that the
// machine is Linux on x86-64 with an RTX GPU.
func rtxLinuxProfile() machine.Profile {
	p := linuxProfile()
	p.GPUAbsent = nil
	p.GPU = &machine.GPU{Name: "NVIDIA GeForce RTX 5080", DriverVersion: "590.10", MemoryShareBytes: 16 << 30}
	p.Linux = &machine.Linux{Distribution: "Example", Version: "1", Kernel: "6.6.0"}
	p.Verdict = machine.Verdict{Kind: machine.VerdictRTXLinux,
		Reason: "This system is Linux x86-64 with an NVIDIA RTX GPU: NVIDIA GeForce RTX 5080, the device number 0."}
	return p
}

// sparkWSL2Profile returns the profile of an invented RTX Spark under WSL2, as
// Spork reads it there: the RAM of the virtual machine, and no device.
func sparkWSL2Profile() machine.Profile {
	p := linuxProfile()
	p.Architecture, p.OS = machine.ArchARM64, machine.OSLinux
	p.GPUAbsent = nil
	p.GPU = &machine.GPU{Name: "RTX Spark N1X", DriverVersion: "621.12", MemoryShareBytes: 96 << 30}
	p.Memory = &machine.Memory{VisibleBytes: 12 << 30}
	p.Linux = &machine.Linux{Distribution: "Example", Version: "1", Kernel: "6.6.0", WSL2: true}
	p.Verdict = machine.Verdict{Kind: machine.VerdictSparkWSL2, Reason: "Example reason."}
	return p
}

// TestMachineIdentityOnSparkWSL2 checks the finding for an RTX Spark under
// WSL2: information, the words of WSL2, and no row about Windows.
func TestMachineIdentityOnSparkWSL2(t *testing.T) {
	r := machineIdentity(fixedProfile(sparkWSL2Profile()), true).Run(context.Background())
	if r.Status != apitypes.DoctorInfo || r.Summary != "This is an RTX Spark under WSL2." {
		t.Errorf("result = %s %q, want info that says it is an RTX Spark under WSL2", r.Status, r.Summary)
	}
	if !strings.Contains(r.Explanation, "WSL2 does not show Linux the model of the device") {
		t.Errorf("explanation = %q, want the reason why Spork cannot tell the tests", r.Explanation)
	}
	if len(r.Evidence) != 2 || r.Evidence[0].Label != "device" || r.Evidence[1].Label != "gpu" {
		t.Errorf("evidence = %+v, want device and gpu only", r.Evidence)
	}
	if strings.Contains(r.Summary+r.Explanation, "Windows") {
		t.Errorf("result = %q, want no word about Windows", r.Summary+" "+r.Explanation)
	}
}

// TestMachineIdentityOnRTXLinux checks the finding for Linux with an RTX GPU:
// information, the title of Linux, and no row about Windows.
func TestMachineIdentityOnRTXLinux(t *testing.T) {
	r := machineIdentity(fixedProfile(rtxLinuxProfile()), true).Run(context.Background())
	if r.Status != apitypes.DoctorInfo || r.Summary != "This is a Linux machine with an NVIDIA RTX GPU." {
		t.Errorf("result = %s %q, want info about a Linux machine with an RTX GPU", r.Status, r.Summary)
	}
	if len(r.Evidence) != 2 || r.Evidence[0].Label != "device" || r.Evidence[1].Label != "gpu" {
		t.Errorf("evidence = %+v, want device and gpu only", r.Evidence)
	}
	if got := machineIdentity(fixedProfile(rtxLinuxProfile()), true).Title; got != "The kind of machine" {
		t.Errorf("title = %q, want %q", got, "The kind of machine")
	}
	if got := machineIdentity(fixedProfile(notSparkProfile()), true).Title; got != "The kind of machine" {
		t.Errorf("title on Linux = %q, want %q", got, "The kind of machine")
	}
}

// TestRTXLinuxGetsGradeA checks that a Linux machine with an RTX GPU and a
// healthy Basalt copy gets grade A, with and without WSL2. The finding of the
// kind of machine is information, and no deduction follows from it.
func TestRTXLinuxGetsGradeA(t *testing.T) {
	for _, wsl2 := range []bool{false, true} {
		t.Run("WSL2 "+yesNo(wsl2), func(t *testing.T) {
			report := runRTXLinuxGrade(t, rtxLinuxWSL2(wsl2), healthyEnv())
			if report.Grade != apitypes.DoctorGradeA || len(report.Deductions) != 0 {
				t.Errorf("grade %s with deductions %v, want A with none", report.Grade, report.Deductions)
			}
		})
	}
}

// TestSparkWSL2GetsGradeA checks that an RTX Spark under WSL2 with a healthy
// Basalt copy for Arm64 gets grade A, with 12 GiB of RAM in the virtual
// machine. No deduction follows from its checks.
func TestSparkWSL2GetsGradeA(t *testing.T) {
	report := runLinuxGradeWithRAM(t, sparkWSL2Profile(), healthyEnvFor(0x0a03), 12)
	if report.Grade != apitypes.DoctorGradeA || len(report.Deductions) != 0 {
		t.Errorf("grade %s with deductions %v, want A with none", report.Grade, report.Deductions)
	}
}

// TestRTXLinuxMissingNeedGetsItsDeduction checks that a missing need of Basalt
// lowers the grade, and that the deduction names runtime.basalt.
func TestRTXLinuxMissingNeedGetsItsDeduction(t *testing.T) {
	env := healthyEnv()
	env.cache = loaderCache()
	report := runRTXLinuxGrade(t, rtxLinuxWSL2(false), env)
	if report.Grade != apitypes.DoctorGradeC || !slices.Equal(report.Deductions, []string{"runtime.basalt"}) {
		t.Errorf("grade %s with deductions %v, want C with runtime.basalt only", report.Grade, report.Deductions)
	}
}

// rtxLinuxWSL2 returns the profile of an RTX Linux system with the WSL2 mark.
func rtxLinuxWSL2(wsl2 bool) machine.Profile {
	profile := rtxLinuxProfile()
	profile.Linux.WSL2 = wsl2
	return profile
}

// runRTXLinuxGrade runs the checks outside the Spork group for an RTX Linux
// system, with a healthy Basalt copy and the environment. The Spork group reads
// the real folders of the home, which the runner sets (their modes and owners),
// so this helper leaves it out. It reads only the fakes.
func runRTXLinuxGrade(t *testing.T, profile machine.Profile, env EnvFacts) apitypes.DoctorReport {
	t.Helper()
	return runLinuxGradeWithRAM(t, profile, env, 32)
}

// runLinuxGradeWithRAM is runRTXLinuxGrade with the RAM of the system in GiB.
// The RAM of an RTX Spark under WSL2 is the RAM of the virtual machine.
func runLinuxGradeWithRAM(t *testing.T, profile machine.Profile, env EnvFacts, ramGiB uint64) apitypes.DoctorReport {
	t.Helper()
	deps := testDeps(t)
	deps.GOOS = "linux"
	deps.Env = env
	deps.Profile = func(context.Context) (machine.Profile, error) { return profile, nil }
	deps.Memory = func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: ramGiB << 30, PhysicalAvailableBytes: 20 << 30,
			CommitChargeBytes: 5 << 30, CommitLimitBytes: 40 << 30,
			Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30}}, nil
	}
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	rec.Managed = &enginemgr.Managed{Check: "passed", CheckAt: exampleTime}
	deps.Engines = engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
	d, err := NewWith(deps, machineChecks(deps)...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// TestOnlyOnSparkSkipsRTXLinuxAsNotAnSpark checks the text of the skip on Linux
// with an RTX GPU. Without the verdict in the case, the text says that Spork
// cannot tell, which is not true of this machine.
func TestOnlyOnSparkSkipsRTXLinuxAsNotAnSpark(t *testing.T) {
	r, skipped := onlyOnSpark(rtxLinuxProfile(), nil)
	if !skipped || r.Summary != "This check is for an RTX Spark, and this machine is not one." {
		t.Errorf("skipped = %t, summary = %q; want the skip for a machine that is not an RTX Spark", skipped, r.Summary)
	}
}

// keptProfile returns the profile of an RTX Spark whose NVIDIA tool did not
// answer in time: the GPU comes from a read that began three minutes before
// this one (D1560).
func keptProfile() machine.Profile {
	p := sparkProfile()
	p.ReadAt = exampleTime
	kept := exampleTime.Add(-3 * time.Minute)
	p.DevicesReadAt = &kept
	return p
}

// TestTheIdentityShowsTheAgeOfKeptFacts checks that machine.identity shows the
// age of the kept GPU facts as one more row, and keeps its status. A profile
// whose devices come from this read has the three rows of before.
func TestTheIdentityShowsTheAgeOfKeptFacts(t *testing.T) {
	r := machineIdentity(fixedProfile(keptProfile()), false).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("status = %s, want ok: the kept facts do not change the grade", r.Status)
	}
	want := apitypes.DoctorEvidence{Label: "GPU facts",
		Value: "3 minutes old, because the NVIDIA tool did not answer in time"}
	if len(r.Evidence) != 4 || r.Evidence[3] != want {
		t.Errorf("evidence = %+v, want the three rows and then %+v", r.Evidence, want)
	}

	fresh := sparkProfile()
	r = machineIdentity(fixedProfile(fresh), false).Run(context.Background())
	if len(r.Evidence) != 3 {
		t.Errorf("evidence of a read with its own devices = %+v, want three rows", r.Evidence)
	}
	for _, e := range r.Evidence {
		if e.Label == "GPU facts" {
			t.Errorf("evidence = %+v, want no row about kept facts", r.Evidence)
		}
	}
}

// TestAgeText checks each boundary of the age, and that no age shows a minus
// sign: an overlapping read can give a negative age (D1560).
func TestAgeText(t *testing.T) {
	tests := []struct {
		age  time.Duration
		want string
	}{
		{-5 * time.Second, "less than a minute"},
		{0, "less than a minute"},
		{59 * time.Second, "less than a minute"},
		{time.Minute, "1 minute"},
		{119 * time.Second, "1 minute"},
		{2 * time.Minute, "2 minutes"},
		{59 * time.Minute, "59 minutes"},
		{time.Hour, "1 hour"},
		{47 * time.Hour, "47 hours"},
		{48 * time.Hour, "2 days"},
		{72 * time.Hour, "3 days"},
	}
	for _, tt := range tests {
		if got := ageText(tt.age); got != tt.want {
			t.Errorf("ageText(%v) = %q, want %q", tt.age, got, tt.want)
		}
	}
}

// TestKeptEvidenceOfAnOverlappingRead checks that a devices time several minutes
// after the read time, which overlapping reads can give, shows the exact text
// with no minus sign (D1560).
func TestKeptEvidenceOfAnOverlappingRead(t *testing.T) {
	p := keptProfile()
	later := exampleTime.Add(5 * time.Minute)
	p.DevicesReadAt = &later
	rows := keptGPUEvidence(p)
	want := []apitypes.DoctorEvidence{{Label: "GPU facts",
		Value: "less than a minute old, because the NVIDIA tool did not answer in time"}}
	if !slices.Equal(rows, want) {
		t.Errorf("evidence = %+v, want %+v", rows, want)
	}
}

// TestAMachineReadFitsInOneCheck checks that the limit of the NVIDIA tool and
// the limit of the disks together stay below the time limit of one Doctor
// check. A longer read would end the check before the read ends, and the kept
// facts would not show (D1560-3).
func TestAMachineReadFitsInOneCheck(t *testing.T) {
	if sum := machine.ToolTimeout + machine.DiskTimeout; sum >= DefaultTimeout {
		t.Errorf("ToolTimeout + DiskTimeout = %v, want less than DefaultTimeout %v", sum, DefaultTimeout)
	}
}
