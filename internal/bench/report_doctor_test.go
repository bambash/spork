package bench

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/doctor"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/machine"
)

// oldDriverProfile is a machine profile of an invented RTX Spark whose driver
// is too old. kept says that the NVIDIA tool did not answer in time, so the GPU
// facts come from a read three minutes earlier.
func oldDriverProfile(kept bool) machine.Profile {
	p := machine.Profile{
		Device:  &machine.Device{Maker: "Example Maker", Model: "Example Laptop 16", FirmwareVersion: "1.0"},
		Windows: &machine.Windows{Version: "10.0", Build: 28000, Architecture: machine.ArchARM64},
		GPU:     &machine.GPU{Name: "Example GPU", DriverVersion: "610.10", MemoryShareBytes: 96 << 30},
		Memory:  &machine.Memory{VisibleBytes: 30 << 30},
		Verdict: machine.Verdict{Kind: apitypes.MachineVerdictSparkUntested, Reason: "Example reason."},
		ReadAt:  reportNow,
	}
	if kept {
		earlier := reportNow.Add(-3 * time.Minute)
		p.DevicesReadAt = &earlier
	}
	return p
}

// oldDriverReport runs the checks that read the GPU facts, on the profile of
// oldDriverProfile. Only the checks of the list run, so no port, no process
// table and no real folder is read.
func oldDriverReport(t *testing.T, kept bool) *apitypes.DoctorReport {
	t.Helper()
	profile := oldDriverProfile(kept)
	d, err := doctor.New(doctor.Deps{
		Layout:  config.Layout{Home: t.TempDir()},
		GOOS:    "windows",
		Profile: func(context.Context) (machine.Profile, error) { return profile, nil },
		Engines: &doctor.EngineSource{
			Engines: []doctor.EngineRef{{ID: engine.Basalt, Name: "Basalt"}},
			Copies: func(context.Context, engine.ID) ([]enginemgr.Record, string, error) {
				return []enginemgr.Record{{ID: "example", Engine: engine.Basalt, Version: "0.10.0", Health: engine.HealthOK}}, "", nil
			},
		},
	})
	if err != nil {
		t.Fatalf("build the doctor: %v", err)
	}
	report, err := d.Run(context.Background(), "machine.identity", "driver.version", "engine.basalt")
	if err != nil {
		t.Fatalf("run the checks: %v", err)
	}
	return &report
}

// TestDoctorPartGivesTheAgeOfKeptGPUFacts checks the Doctor part of a report
// whose driver check and engine check come from real checks. With kept facts,
// each line that states the driver version also gives the age of the facts.
func TestDoctorPartGivesTheAgeOfKeptGPUFacts(t *testing.T) {
	tests := []struct {
		name string
		kept bool
		age  string
	}{
		{name: "fresh", kept: false, age: ""},
		{name: "kept", kept: true, age: " When Doctor ran, the GPU facts were 3 minutes old, because the NVIDIA tool did not answer in time."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := "Grade C. 1 check failed.\n\n" +
				"- info `machine.identity`: This is an RTX Spark, on a device that Spork is not tested on yet." + tt.age + "\n" +
				"- fail `driver.version`: The NVIDIA driver 610.10 is older than the branch R616." + tt.age + "\n" +
				"- info `engine.basalt`: Basalt 0.10.0 is installed, and the NVIDIA driver 610.10 is older than R616." + tt.age
			got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Doctor: oldDriverReport(t, tt.kept), Private: privateTest})
			if !got.FormComplete {
				t.Errorf("the form is not complete")
			}
			if !strings.HasSuffix(got.Markdown, "### Doctor\n\n"+want+"\n") {
				t.Errorf("the Doctor part of the Markdown is not as wanted:\n%s\nwant:\n%s", got.Markdown, want)
			}
			if q := formQuery(t, got.FormURL).Get("doctor"); q != want {
				t.Errorf("the form field doctor = %q, want %q", q, want)
			}
		})
	}
}

// TestFindingTextWithKeptGPUFacts checks that a finding with the GPU facts of
// an earlier read gives their age after the summary, through the cleaner.
func TestFindingTextWithKeptGPUFacts(t *testing.T) {
	const version = "The NVIDIA driver 610.10 is older than the branch R616."
	const age = "2 days old, because the NVIDIA tool did not answer in time"
	driver := apitypes.DoctorEvidence{Label: "driver", Value: "610.10"}
	facts := apitypes.DoctorEvidence{Label: keptFactsLabel, Value: age}
	tests := []struct {
		name    string
		finding apitypes.DoctorFinding
		private []string
		want    string
	}{
		{
			name:    "age after the summary",
			finding: apitypes.DoctorFinding{Check: "driver.version", Summary: version, Evidence: []apitypes.DoctorEvidence{driver, facts}},
			private: privateTest,
			want:    version + " When Doctor ran, the GPU facts were " + age + ".",
		},
		{
			name: "other evidence stays out",
			finding: apitypes.DoctorFinding{Check: "driver.version", Summary: version, Evidence: []apitypes.DoctorEvidence{
				driver, {Label: "update", Value: "example value"}}},
			private: privateTest,
			want:    version,
		},
		{
			name:    "the age is withheld with its version",
			finding: apitypes.DoctorFinding{Check: "driver.version", Summary: version, Evidence: []apitypes.DoctorEvidence{driver, facts}},
			private: []string{"tool"},
			want:    withheld,
		},
		{
			name: "a withheld summary stays withheld",
			finding: apitypes.DoctorFinding{Check: "engine.basalt",
				Summary:  "Example engine cannot run: /usr/lib/example/libexample.so.1 is missing.",
				Evidence: []apitypes.DoctorEvidence{facts}},
			private: privateTest,
			want:    withheld,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findingText(tt.finding, newCleaner(tt.private)); got != tt.want {
				t.Errorf("findingText = %q, want %q", got, tt.want)
			}
		})
	}
}
