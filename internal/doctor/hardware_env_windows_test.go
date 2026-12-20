package doctor

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// hardwareEnv reads the process table and the table of listening ports of
// the real machine, and nothing in the user's folder: no WSL settings file,
// no Hugging Face cache and no token.
type hardwareEnv struct {
	EnvFacts
	hubCache string
}

func (hardwareEnv) WSLConfig() ([]byte, error) { return nil, fs.ErrNotExist }

func (h hardwareEnv) Getenv(name string) string {
	if name == "HF_HUB_CACHE" {
		return h.hubCache
	}
	return ""
}

func (hardwareEnv) HubToken() bool { return false }

// This test reads the real machine and changes nothing. tools/preflight.ps1
// runs it on an RTX Spark with SPORK_TEST_HARDWARE=1. It reads the disks,
// the RAM, the process table and the table of listening ports. It binds and
// connects to no port.
func TestStorageAndEnvChecksOnTheRealMachine(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	home := t.TempDir()
	reader := machine.New(machine.SystemDeps(func() machine.Folders { return machine.Folders{Home: home} }))
	deps := Deps{Layout: config.Layout{Home: home}, Config: config.Default(), Profile: reader.Read,
		Memory: winsys.Memory, Env: hardwareEnv{EnvFacts: SystemEnv(), hubCache: t.TempDir()}}
	var checks []Check
	for _, c := range Registry(deps) {
		if c.Group == GroupStorage || c.Group == GroupEnv {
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
			if f.Status == apitypes.DoctorFail {
				t.Errorf("%s fails, and no storage or environment check may fail", f.Check)
			}
			if f.Check == "env.ports" && f.Status == apitypes.DoctorInfo && strings.HasPrefix(f.Summary, "Not checked") {
				t.Errorf("env.ports did not read the table of ports on Windows")
			}
			text := f.Summary + " " + f.Explanation
			for _, e := range f.Evidence {
				if e.Label == "cache folder" {
					continue
				}
				t.Logf("       %s: %s", e.Label, e.Value)
				text += " " + e.Value
			}
			for _, word := range private {
				if len(word) >= 3 && strings.Contains(strings.ToLower(text), word) {
					t.Errorf("the finding of %s holds the user name or the host name", f.Check)
				}
			}
		}
	}
}
