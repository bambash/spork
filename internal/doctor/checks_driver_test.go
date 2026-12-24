package doctor

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

func TestParseDriver(t *testing.T) {
	tests := []struct {
		text         string
		branch, minr int
		ok           bool
	}{
		{"621.12", 621, 12, true},
		{" 616.00 ", 616, 0, true},
		{"621", 0, 0, false},
		{"621.x", 0, 0, false},
		{"abc", 0, 0, false},
		{"", 0, 0, false},
		{"-1.5", 0, 0, false},
	}
	for _, tt := range tests {
		branch, minor, ok := parseDriver(tt.text)
		if branch != tt.branch || minor != tt.minr || ok != tt.ok {
			t.Errorf("parseDriver(%q) = %d, %d, %v; want %d, %d, %v", tt.text, branch, minor, ok, tt.branch, tt.minr, tt.ok)
		}
	}
}

func TestNewestKnownDriverParses(t *testing.T) {
	branch, _, ok := parseDriver(newestKnownDriver)
	if !ok || branch < minDriverBranch {
		t.Errorf("newestKnownDriver %q: branch %d, ok %v; want a parsed branch of at least %d", newestKnownDriver, branch, ok, minDriverBranch)
	}
}

func TestDriverVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		status  apitypes.DoctorStatus
	}{
		{"branch below the oldest", "615.99", apitypes.DoctorFail},
		{"oldest branch", "616.00", apitypes.DoctorOK},
		{"newest tested driver", "621.12", apitypes.DoctorOK},
		{"newer minor number", "621.13", apitypes.DoctorInfo},
		{"newer branch", "630.01", apitypes.DoctorInfo},
		{"no version", "", apitypes.DoctorWarn},
		{"unreadable version", "junk", apitypes.DoctorWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := sparkProfile()
			p.GPU.DriverVersion = tt.version
			r := driverVersion(fixedProfile(p)).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if r.FieldNote != "FN-32" {
				t.Errorf("field note = %q, want FN-32", r.FieldNote)
			}
		})
	}
	t.Run("not an RTX Spark", func(t *testing.T) {
		r := driverVersion(fixedProfile(notSparkProfile())).Run(context.Background())
		if r.Status != apitypes.DoctorInfo || !strings.Contains(r.Summary, "not one") {
			t.Errorf("result = %s %q, want info that says it is not one", r.Status, r.Summary)
		}
	})
}

// TestDriverVersionOnSparkWSL2 checks the driver of an RTX Spark under WSL2.
// The oldest branch is R616, because the driver is the one of Windows on Arm,
// and the words name Windows: Spork changes no driver inside Linux (D1573).
func TestDriverVersionOnSparkWSL2(t *testing.T) {
	tests := []struct {
		name    string
		version string
		status  apitypes.DoctorStatus
	}{
		{"branch below the oldest", "615.10", apitypes.DoctorFail},
		{"branch R580 would pass", "612.00", apitypes.DoctorFail},
		{"newest tested driver", "621.12", apitypes.DoctorOK},
		{"unreadable version", "junk", apitypes.DoctorWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := sparkWSL2Profile()
			p.GPU.DriverVersion = tt.version
			r := driverVersion(fixedProfile(p)).Run(context.Background())
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if r.FieldNote != "FN-32" {
				t.Errorf("field note = %q, want FN-32", r.FieldNote)
			}
			if tt.status == apitypes.DoctorFail && (!strings.Contains(r.Explanation, "On Windows") || !strings.Contains(r.Explanation, "inside WSL2")) {
				t.Errorf("explanation = %q, want the steps on Windows and no driver inside WSL2", r.Explanation)
			}
			if tt.status == apitypes.DoctorWarn && !strings.Contains(r.Explanation, "Under WSL2 the driver is the one of Windows") {
				t.Errorf("explanation = %q, want the steps under WSL2", r.Explanation)
			}
		})
	}
}

func TestParseLinuxDriver(t *testing.T) {
	tests := []struct {
		text string
		want linuxDriver
		ok   bool
	}{
		{"580.95.05", linuxDriver{580, 95, 5}, true},
		{"610.88", linuxDriver{610, 88, 0}, true},
		{" 615.71.09 ", linuxDriver{615, 71, 9}, true},
		{"580", linuxDriver{}, false},
		{"580.95.05.1", linuxDriver{}, false},
		{"580.x", linuxDriver{}, false},
		{"-1.5", linuxDriver{}, false},
		{"", linuxDriver{}, false},
	}
	for _, tt := range tests {
		got, ok := parseLinuxDriver(tt.text)
		if ok != tt.ok || got != tt.want {
			t.Errorf("parseLinuxDriver(%q) = %v, %t; want %v, %t", tt.text, got, ok, tt.want, tt.ok)
		}
	}
}

// rtxLinuxWith returns a profile of an RTX GPU on Linux with the driver version
// and the WSL2 mark. A profile without the Linux part is the one for wsl2 nil.
func rtxLinuxWith(version string, wsl2 *bool) machine.Profile {
	p := rtxLinuxProfile()
	p.GPU.DriverVersion = version
	if wsl2 != nil {
		p.Linux = &machine.Linux{Kernel: "6.6.0", WSL2: *wsl2}
	} else {
		p.Linux = nil
	}
	return p
}

// TestLinuxDriver checks the driver of Linux with an RTX GPU, with and
// without WSL2. Each row is one rule, or the row that the rule must leave
// alone.
func TestLinuxDriver(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name    string
		version string
		wsl2    *bool
		status  apitypes.DoctorStatus
		summary string
		wsl2Ev  string
	}{
		{"branch below R580", "575.64.03", &no, apitypes.DoctorFail, "older than the branch R580", "no"},
		{"580 before 580.95.05", "580.65.06", &no, apitypes.DoctorWarn, "older than 580.95.05", "no"},
		{"580.95.05 is the minimum", "580.95.05", &no, apitypes.DoctorOK, "new enough for Basalt", "no"},
		{"a later branch with two fields", "590.10", &no, apitypes.DoctorOK, "new enough for Basalt", "no"},
		{"a driver of branch 610 with two fields", "610.88", &no, apitypes.DoctorOK, "new enough for Basalt", "no"},
		{"615 before 615.71.09", "615.71.08", &no, apitypes.DoctorWarn, "makes the replies of Basalt loop", "no"},
		{"615.71.09 is fixed", "615.71.09", &no, apitypes.DoctorOK, "new enough for Basalt", "no"},
		{"616 is not in the faulty range", "616.10", &no, apitypes.DoctorOK, "new enough for Basalt", "no"},
		{"a version that cannot be read", "junk", &no, apitypes.DoctorWarn, "cannot read the version", "no"},
		{"WSL2: branch below R580", "579.99", &yes, apitypes.DoctorFail, "older than the branch R580", "yes"},
		{"WSL2: 580 with two fields is not compared", "580.88", &yes, apitypes.DoctorOK, "new enough for Basalt", "yes"},
		{"WSL2: 615 is not compared", "615.10", &yes, apitypes.DoctorOK, "new enough for Basalt", "yes"},
		{"no Linux part: WSL2 is not read", "615.71.08", nil, apitypes.DoctorWarn, "makes the replies of Basalt loop", "not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := driverVersion(fixedProfile(rtxLinuxWith(tt.version, tt.wsl2))).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if !strings.Contains(r.Summary, tt.summary) {
				t.Errorf("summary = %q, want it to hold %q", r.Summary, tt.summary)
			}
			if r.FieldNote != "FN-49" {
				t.Errorf("field note = %q, want FN-49", r.FieldNote)
			}
			if v, _ := evidenceOf(r, "WSL2"); v != tt.wsl2Ev {
				t.Errorf("WSL2 = %q, want %q", v, tt.wsl2Ev)
			}
			if v, _ := evidenceOf(r, "oldest branch for Basalt"); v != "R580" {
				t.Errorf("oldest branch = %q, want R580", v)
			}
		})
	}
	t.Run("WSL2 tells the host to be updated", func(t *testing.T) {
		r := driverVersion(fixedProfile(rtxLinuxWith("579.99", &yes))).Run(context.Background())
		if !strings.Contains(r.Explanation, "on the host") || strings.Contains(r.Explanation, "from your distribution") {
			t.Errorf("explanation = %q, want the steps for the host under WSL2", r.Explanation)
		}
	})
}

// TestTheDriverShowsTheAgeOfKeptFacts checks that driver.version shows the age
// of the kept GPU facts on an RTX Spark and on Linux, and keeps its status.
func TestTheDriverShowsTheAgeOfKeptFacts(t *testing.T) {
	want := apitypes.DoctorEvidence{Label: "GPU facts",
		Value: "3 minutes old, because the NVIDIA tool did not answer in time"}

	spark := keptProfile()
	r := driverVersion(fixedProfile(spark)).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("Spark status = %s, want ok", r.Status)
	}
	if len(r.Evidence) != 4 || r.Evidence[3] != want {
		t.Errorf("Spark evidence = %+v, want the three rows and then %+v", r.Evidence, want)
	}

	linux := rtxLinuxProfile()
	linux.DevicesReadAt = keptProfile().DevicesReadAt
	linux.ReadAt = exampleTime
	r = driverVersion(fixedProfile(linux)).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("Linux status = %s, want ok", r.Status)
	}
	if n := len(r.Evidence); n == 0 || r.Evidence[n-1] != want {
		t.Errorf("Linux evidence = %+v, want the kept row last", r.Evidence)
	}
}

// TestTheDriverWithoutKeptFactsHasTodaysRows checks that a profile whose devices
// come from its own read gets exactly the evidence rows of before, with no row
// about kept GPU facts, on an RTX Spark and on Linux (D1560).
func TestTheDriverWithoutKeptFactsHasTodaysRows(t *testing.T) {
	spark := sparkProfile()
	if spark.DevicesReadAt != nil {
		t.Fatal("the fixture must have no kept facts")
	}
	r := driverVersion(fixedProfile(spark)).Run(context.Background())
	wantSpark := []apitypes.DoctorEvidence{
		{Label: "driver", Value: "620.05"},
		{Label: "oldest branch for CUDA", Value: "R616"},
		{Label: "newest tested", Value: "621.12"},
	}
	if !slices.Equal(r.Evidence, wantSpark) {
		t.Errorf("Spark evidence = %+v, want %+v", r.Evidence, wantSpark)
	}

	linux := rtxLinuxProfile()
	if linux.DevicesReadAt != nil {
		t.Fatal("the fixture must have no kept facts")
	}
	r = driverVersion(fixedProfile(linux)).Run(context.Background())
	wantLinux := []apitypes.DoctorEvidence{
		{Label: "driver", Value: "590.10"},
		{Label: "oldest branch for Basalt", Value: "R580"},
		{Label: "WSL2", Value: "no"},
	}
	if !slices.Equal(r.Evidence, wantLinux) {
		t.Errorf("Linux evidence = %+v, want %+v", r.Evidence, wantLinux)
	}
}
