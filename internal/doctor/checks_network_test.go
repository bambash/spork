package doctor

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// TestNetworkWSL2 checks the three rows of the check: under WSL2, not under
// WSL2, and a profile that cannot be read.
func TestNetworkWSL2(t *testing.T) {
	underWSL := rtxLinuxProfile()
	underWSL.Linux.WSL2 = true
	notUnderWSL := rtxLinuxProfile()
	notUnderWSL.Linux.WSL2 = false
	failing := newProfileSource(func(context.Context) (machine.Profile, error) {
		return machine.Profile{}, errors.New("example: the read of the profile failed")
	}, nil)

	cases := []struct {
		name    string
		profile *profileSource
		status  apitypes.DoctorStatus
		summary string
	}{
		{"WSL2", fixedProfile(underWSL), apitypes.DoctorInfo,
			"Under the default network of WSL2, another device needs a forwarded port on Windows."},
		{"not WSL2", fixedProfile(notUnderWSL), apitypes.DoctorOK,
			"Spork does not run under WSL2, so its network needs no forwarded port."},
		{"profile not read", failing, apitypes.DoctorInfo,
			"Spork could not read the system, so it cannot tell whether it runs under WSL2."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			check := networkWSL2(c.profile)
			if check.ID != "network.wsl2" || check.Title != "Other devices can reach Spork" || check.Group != GroupEnv {
				t.Errorf("check = %s %q in %s, want network.wsl2 with its title in the environment group", check.ID, check.Title, check.Group)
			}
			r := check.Run(context.Background())
			if r.Status != c.status || r.Summary != c.summary {
				t.Errorf("result = %s %q, want %s %q", r.Status, r.Summary, c.status, c.summary)
			}
			if c.name == "WSL2" && !strings.Contains(r.Explanation, "Forward the port on Windows, and name the address of Windows in network.addresses.") {
				t.Errorf("explanation = %q, want the steps", r.Explanation)
			}
			if c.name == "WSL2" && !strings.Contains(r.Explanation, networkGuide) {
				t.Errorf("explanation = %q, want the link to the install guide", r.Explanation)
			}
			// The check cannot see Windows, so it never says that a device can
			// or cannot reach Spork.
			if text := resultText(r); strings.Contains(text, "can reach") || strings.Contains(text, "cannot reach") {
				t.Errorf("the check says whether a device can reach Spork: %q", text)
			}
		})
	}
}

// TestRegistryAddsTheWSL2NetworkCheckOnlyWhenNeeded checks that the registry
// adds the check on Linux, and only when a listener takes requests from other
// devices and no further address is set.
func TestRegistryAddsTheWSL2NetworkCheckOnlyWhenNeeded(t *testing.T) {
	network := func(edit func(*config.Config)) config.Config {
		cfg := config.Default()
		edit(&cfg)
		return cfg
	}
	cases := []struct {
		name string
		cfg  config.Config
		want bool // on Linux
	}{
		{"both listeners on loopback", config.Default(), false},
		{"gateway on an address, lan false", network(func(c *config.Config) { c.Gateway.Host = "192.168.1.20" }), false},
		{"gateway on an address, lan true", network(func(c *config.Config) {
			c.Gateway.Host, c.Gateway.LAN = "192.168.1.20", true
		}), true},
		{"control on every address, lan true", network(func(c *config.Config) {
			c.Control.Host, c.Control.LAN = "0.0.0.0", true
		}), true},
		{"control on an address, lan false", network(func(c *config.Config) { c.Control.Host = "192.168.1.20" }), false},
		{"lan true with a further address", network(func(c *config.Config) {
			c.Gateway.Host, c.Gateway.LAN = "192.168.1.20", true
			c.Network.Addresses = []string{"192.168.1.20"}
		}), false},
	}
	for _, c := range cases {
		for _, goos := range []string{"linux", "windows"} {
			t.Run(c.name+", "+goos, func(t *testing.T) {
				deps := testDeps(t)
				deps.GOOS = goos
				deps.Config = c.cfg
				want := c.want && goos == "linux"
				ids := make([]string, 0)
				for _, ch := range Registry(deps) {
					ids = append(ids, ch.ID)
				}
				got := slices.Contains(ids, "network.wsl2")
				if got != want {
					t.Errorf("the registry has network.wsl2 = %v, want %v", got, want)
				}
				if got {
					// The check sits directly before envHF.
					for i, id := range ids {
						if id == "env.hf" && (i == 0 || ids[i-1] != "network.wsl2") {
							t.Errorf("network.wsl2 is not directly before env.hf: %v", ids)
						}
					}
				}
			})
		}
	}
}

// TestTheWSL2NetworkNoteKeepsTheGrade checks that the finding of the check
// is information, and that the grade of a Linux machine under WSL2 stays A.
func TestTheWSL2NetworkNoteKeepsTheGrade(t *testing.T) {
	deps := testDeps(t)
	deps.GOOS = "linux"
	deps.Env = fakeEnv{}
	deps.Config = config.Default()
	deps.Config.Gateway.Host, deps.Config.Gateway.LAN = "192.168.1.20", true
	profile := rtxLinuxProfile()
	profile.Linux.WSL2 = true
	deps.Profile = func(context.Context) (machine.Profile, error) { return profile, nil }
	deps.Memory = func() (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 20 << 30,
			CommitChargeBytes: 5 << 30, CommitLimitBytes: 40 << 30,
			Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30}}, nil
	}
	// The machine checks alone, plus the check of the network. The Spork group
	// reads the real folders of the home, so the test leaves it out.
	d, err := NewWith(deps, machineChecks(deps)...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Check != "network.wsl2" {
				continue
			}
			found = true
			if f.Status != apitypes.DoctorInfo {
				t.Errorf("network.wsl2 status = %s, want info", f.Status)
			}
		}
	}
	if !found {
		t.Fatal("the report has no network.wsl2 finding")
	}
	if report.Grade != apitypes.DoctorGradeA || len(report.Deductions) != 0 {
		t.Errorf("grade %s with deductions %v, want A with none", report.Grade, report.Deductions)
	}
}
