package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/winsys"
)

// The adapter names are invented.
var (
	exampleWireless = winsys.NetAdapter{Description: "Example Wireless Adapter 7"}
	exampleEthernet = winsys.NetAdapter{Description: "Example Ethernet Adapter"}
	exampleVirtual  = winsys.NetAdapter{Description: "Example Virtual Switch Adapter"}
)

// withProblem returns the adapter with a problem code.
func withProblem(a winsys.NetAdapter, code uint32) winsys.NetAdapter {
	a.HasProblem = true
	a.ProblemCode = code
	return a
}

// adapterReader returns a reader that gives the adapters and the error.
func adapterReader(adapters []winsys.NetAdapter, err error) func() ([]winsys.NetAdapter, error) {
	return func() ([]winsys.NetAdapter, error) { return adapters, err }
}

func TestDeviceWifi(t *testing.T) {
	tests := []struct {
		name    string
		read    func() ([]winsys.NetAdapter, error)
		status  apitypes.DoctorStatus
		summary []string // texts that the summary holds
		restart bool     // the explanation tells to restart Windows
	}{
		{"no adapter", adapterReader(nil, nil), apitypes.DoctorOK, nil, false},
		{"no problem", adapterReader([]winsys.NetAdapter{exampleWireless, exampleEthernet, exampleVirtual}, nil), apitypes.DoctorOK, nil, false},
		{"disabled by the user is not a problem", adapterReader([]winsys.NetAdapter{exampleWireless, withProblem(exampleEthernet, 22)}, nil), apitypes.DoctorOK, nil, false},
		{"a code without the problem flag is not a problem", adapterReader([]winsys.NetAdapter{{Description: "Example Wireless Adapter 7", ProblemCode: 10}}, nil), apitypes.DoctorOK, nil, false},
		{"code 10 asks for a restart", adapterReader([]winsys.NetAdapter{withProblem(exampleWireless, 10), exampleEthernet}, nil), apitypes.DoctorWarn,
			[]string{"Example Wireless Adapter 7 (code 10)"}, true},
		{"a virtual adapter with a problem warns too", adapterReader([]winsys.NetAdapter{exampleWireless, withProblem(exampleVirtual, 31)}, nil), apitypes.DoctorWarn,
			[]string{"Example Virtual Switch Adapter (code 31)"}, false},
		{"two problems", adapterReader([]winsys.NetAdapter{withProblem(exampleWireless, 10), withProblem(exampleVirtual, 43)}, nil), apitypes.DoctorWarn,
			[]string{"2 network adapters", "Example Wireless Adapter 7 (code 10)", "Example Virtual Switch Adapter (code 43)"}, true},
		{"an adapter without a description", adapterReader([]winsys.NetAdapter{withProblem(winsys.NetAdapter{}, 10)}, nil), apitypes.DoctorWarn,
			[]string{"an adapter without a name (code 10)"}, true},
		{"read fails", adapterReader(nil, errors.New("example failure")), apitypes.DoctorInfo, []string{"could not read"}, false},
		{"not Windows", adapterReader(nil, winsys.ErrUnsupported), apitypes.DoctorInfo, []string{"not Windows"}, false},
		{"no reader", nil, apitypes.DoctorInfo, []string{"no reader"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := deviceWifi(tt.read).Run(context.Background())
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			for _, want := range tt.summary {
				if !strings.Contains(r.Summary, want) {
					t.Errorf("summary = %q, want it to hold %q", r.Summary, want)
				}
			}
			if got := strings.Contains(r.Explanation, "Restart Windows"); got != tt.restart {
				t.Errorf("explanation tells to restart Windows = %v, want %v (%q)", got, tt.restart, r.Explanation)
			}
			wantNote := ""
			if r.Status == apitypes.DoctorWarn {
				wantNote = "FN-14"
			}
			if r.FieldNote != wantNote {
				t.Errorf("field note = %q, want %q", r.FieldNote, wantNote)
			}
		})
	}

	t.Run("the evidence counts the adapters and lists a disabled one", func(t *testing.T) {
		r := deviceWifi(adapterReader([]winsys.NetAdapter{exampleWireless, withProblem(exampleEthernet, 22)}, nil)).Run(context.Background())
		if v, _ := evidenceOf(r, "adapters present"); v != "2" {
			t.Errorf("adapters present = %q, want 2", v)
		}
		if v, _ := evidenceOf(r, "Example Ethernet Adapter"); v != "disabled (code 22)" {
			t.Errorf("evidence of the disabled adapter = %q, want disabled (code 22)", v)
		}
	})
	t.Run("the error of a failed read is in the evidence", func(t *testing.T) {
		r := deviceWifi(adapterReader(nil, errors.New("example failure"))).Run(context.Background())
		if v, _ := evidenceOf(r, "error"); v != "example failure" {
			t.Errorf("error evidence = %q, want example failure", v)
		}
	})
	t.Run("the check is in the machine group", func(t *testing.T) {
		c := deviceWifi(nil)
		if c.ID != "device.wifi" || c.Group != GroupMachine || c.Fix != nil {
			t.Errorf("check = %s in %s with fix %v, want device.wifi in %s without a fix", c.ID, c.Group, c.Fix, GroupMachine)
		}
	})
}
