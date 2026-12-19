package doctor

import (
	"context"
	"os"
	"strings"
	"testing"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/machine"
	"spork/internal/winsys"
)

// This test reads the real machine. tools/preflight.ps1 runs it on an RTX
// Spark with SPORK_TEST_HARDWARE=1. It runs the machine, network adapter,
// memory, driver and runtime checks with the real readers and logs each
// finding. It only reads: the profile runs nvidia-smi with its one query, and
// the other reads are Win32 calls and registry reads.
func TestMachineChecksOnTheRealMachine(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	home := t.TempDir()
	reader := machine.New(machine.SystemDeps(func() machine.Folders { return machine.Folders{Home: home} }))
	deps := Deps{Layout: config.Layout{Home: home}, Profile: reader.Read, Memory: winsys.Memory,
		VCRuntime: winsys.VCRuntimeARM64, WebView2: winsys.WebView2, NetAdapters: winsys.NetAdapters}
	d, err := NewWith(deps, machineChecks(deps)...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	private := []string{strings.ToLower(host), strings.ToLower(os.Getenv("USERNAME"))}
	t.Logf("grade %s: %s", report.Grade, report.GradeReason)
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			t.Logf("%-4s %s: %s", f.Status, f.Check, f.Summary)
			text := f.Summary + " " + f.Explanation
			for _, e := range f.Evidence {
				t.Logf("       %s: %s", e.Label, e.Value)
				text += " " + e.Value
			}
			for _, word := range private {
				if len(word) >= 3 && strings.Contains(strings.ToLower(text), word) {
					t.Errorf("the finding of %s holds the user name or the host name", f.Check)
				}
			}
			if f.Check == "device.wifi" && f.Status == apitypes.DoctorInfo {
				t.Errorf("device.wifi could not list the network adapters on Windows: %s", f.Summary)
			}
			if f.Check == "machine.identity" && f.Status != apitypes.DoctorOK && f.Status != apitypes.DoctorInfo {
				t.Errorf("machine.identity = %s on an RTX Spark, want ok or info", f.Status)
			}
		}
	}
}

// This test only reads. It never previews, applies or undoes a power fix.
// It runs the power checks with the real power store and logs each finding.
func TestPowerChecksOnTheRealMachine(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	home := t.TempDir()
	deps := Deps{Layout: config.Layout{Home: home}, Config: config.Default(), Power: SystemPower()}
	var checks []Check
	for _, c := range Registry(deps) {
		if c.Group == GroupPower {
			checks = append(checks, c)
		}
	}
	d, err := NewWith(deps, checks...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	private := []string{strings.ToLower(host), strings.ToLower(os.Getenv("USERNAME"))}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			t.Logf("%-4s %s: %s", f.Status, f.Check, f.Summary)
			text := f.Summary + " " + f.Explanation
			for _, e := range f.Evidence {
				t.Logf("       %s: %s", e.Label, e.Value)
				text += " " + e.Value
			}
			if f.Status == apitypes.DoctorFail {
				t.Errorf("the power check %s fails, and no power check may fail", f.Check)
			}
			for _, word := range private {
				if len(word) >= 3 && strings.Contains(strings.ToLower(text), word) {
					t.Errorf("the finding of %s holds the user name or the host name", f.Check)
				}
			}
		}
	}
}
