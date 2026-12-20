package doctor

import (
	"context"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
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
