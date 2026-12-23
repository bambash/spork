package doctor

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// TestHardwareLinuxDoctor runs the checks that read the hardware and the
// system of a machine that Basalt runs on: Linux x86-64 with an NVIDIA RTX GPU,
// or an RTX Spark under WSL2. It checks that each
// check could read its facts, not that the machine is ready for an engine: a
// machine without cuBLAS passes. It only reads. tools/preflight.sh runs it
// with SPORK_TEST_HARDWARE=1.
//
// The test leaves out ports-free, which binds the ports of the settings, and
// env.hf, which looks for a token. People paste the output, so the log holds
// the status of each check and the evidence rows of a fixed list.
func TestHardwareLinuxDoctor(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1")
	}
	home := t.TempDir()
	reader := machine.New(machine.SystemDeps(func() machine.Folders { return machine.Folders{Home: home} }))
	profile, err := reader.Read(t.Context())
	if err != nil {
		t.Fatalf("read the machine profile: %v", err)
	}
	if _, ok := basaltArch(profile); !ok || profile.Linux == nil {
		t.Fatalf("Spork found no system that Basalt runs on: the verdict is %q. The test of package machine says why.", profile.Verdict.Kind)
	}
	// The log shows the driver version, so its form is checked first.
	driver, ok := parseLinuxDriver(profile.GPU.DriverVersion)
	if !ok {
		t.Fatal("Doctor cannot read the driver version as two or three numbers")
	}
	// Each RTX GPU needs a driver above this branch.
	if driver[0] < 400 || driver[0] > 9999 {
		t.Errorf("the driver branch is %d, want 400 to 9999", driver[0])
	}

	// network.wsl2 is in the registry only when another device may reach
	// Spork. The settings here open no port: no check of this test binds one.
	cfg := config.Default()
	cfg.Gateway.Host, cfg.Gateway.LAN = "0.0.0.0", true
	deps := Deps{Layout: config.Layout{Home: home}, Config: cfg,
		Profile: func(context.Context) (machine.Profile, error) { return profile, nil },
		Memory:  winsys.Memory, Env: SystemEnv()}
	ids := []string{"machine.identity", "driver.version", "memory.headroom", "runtime.basalt", "storage.space", "network.wsl2"}
	var checks []Check
	for _, c := range Registry(deps) {
		if slices.Contains(ids, c.ID) {
			checks = append(checks, c)
		}
	}
	if len(checks) != len(ids) {
		t.Fatalf("the registry has %d of the %d checks of this test", len(checks), len(ids))
	}
	d, err := NewWith(deps, checks...)
	if err != nil {
		t.Fatalf("build the doctor: %v", err)
	}
	report, err := d.Run(t.Context())
	if err != nil {
		t.Fatalf("run the doctor: %v", err)
	}

	labels := []string{"driver", "WSL2", "glibc", "libstdc++", cublasLibrary, cublasLtLibrary,
		"available RAM", "total RAM", "swap free", "swap size", "the home disk"}
	findings := map[string]apitypes.DoctorFinding{}
	for _, id := range ids {
		f, _, found := findingOf(report, id)
		if !found {
			t.Fatalf("the report has no finding of %s", id)
		}
		findings[id] = f
		t.Logf("%s: %s", id, f.Status)
		for _, e := range f.Evidence {
			if slices.Contains(labels, e.Label) {
				t.Logf("    %s: %s", e.Label, e.Value)
			}
		}
	}

	if f := findings["machine.identity"]; f.Status != apitypes.DoctorInfo {
		t.Errorf("machine.identity is %s, want info on Linux with an RTX GPU", f.Status)
	}
	// Information means that the check skipped the driver.
	if f := findings["driver.version"]; f.Status == apitypes.DoctorInfo {
		t.Error("driver.version skipped the driver of this machine")
	}
	wsl2 := yesNo(profile.Linux.WSL2)
	for _, id := range []string{"driver.version", "runtime.basalt"} {
		if got := findingRow(findings[id], "WSL2"); got != wsl2 {
			t.Errorf("%s says WSL2 %q, and the profile says %q", id, got, wsl2)
		}
	}
	checkLibraryRows(t, findings["runtime.basalt"])
	for _, label := range []string{"available RAM", "total RAM", "swap free", "swap size"} {
		if findingRow(findings["memory.headroom"], label) == "" {
			t.Errorf("memory.headroom has no row %q", label)
		}
	}
	if f := findings["storage.space"]; f.Status == apitypes.DoctorInfo || findingRow(f, "the home disk") == "" {
		t.Error("storage.space did not read the disk of the test folder")
	}
	// The check gives information under WSL2 and also when it could not read
	// the system. Only the first has an explanation.
	network := findings["network.wsl2"]
	switch {
	case profile.Linux.WSL2 && (network.Status != apitypes.DoctorInfo || network.Explanation == ""):
		t.Error("network.wsl2 did not say what WSL2 needs")
	case !profile.Linux.WSL2 && network.Status != apitypes.DoctorOK:
		t.Errorf("network.wsl2 is %s, want ok without WSL2", network.Status)
	}
}

// checkLibraryRows checks that Doctor could read each library of Basalt. A
// missing library is a fact of the machine and no failure. glibc is the one
// library that every system with a loader cache has.
func checkLibraryRows(t *testing.T, f apitypes.DoctorFinding) {
	t.Helper()
	if _, err := os.Stat("/etc/ld.so.cache"); err != nil {
		t.Log("the system has no loader cache, so Doctor cannot read the libraries")
		return
	}
	for _, label := range []string{cublasLibrary, cublasLtLibrary, "glibc", "libstdc++"} {
		if value := findingRow(f, label); value == "" || value == "not read" {
			t.Errorf("runtime.basalt could not read %s", label)
		}
	}
	if value := findingRow(f, "glibc"); !strings.HasPrefix(value, "GLIBC_") {
		t.Errorf("runtime.basalt gives the glibc version %q", value)
	}
}

// findingRow returns the value of an evidence row, or "" without one.
func findingRow(f apitypes.DoctorFinding, label string) string {
	for _, e := range f.Evidence {
		if e.Label == label {
			return e.Value
		}
	}
	return ""
}
