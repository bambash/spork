package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

func TestRuntimeVCRedist(t *testing.T) {
	reader := func(rt winsys.VCRuntime, err error) func() (winsys.VCRuntime, error) {
		return func() (winsys.VCRuntime, error) { return rt, err }
	}
	armWithoutRuntime := sparkProfile()
	armWithoutRuntime.Windows.Architecture = machine.ArchAMD64
	tests := []struct {
		name   string
		source *profileSource
		read   func() (winsys.VCRuntime, error)
		status apitypes.DoctorStatus
	}{
		{"installed", fixedProfile(sparkProfile()), installedVC, apitypes.DoctorOK},
		{"not installed", fixedProfile(sparkProfile()), reader(winsys.VCRuntime{Installed: 0}, nil), apitypes.DoctorWarn},
		{"installed without a version", fixedProfile(sparkProfile()), reader(winsys.VCRuntime{Installed: 1}, nil), apitypes.DoctorOK},
		{"read fails", fixedProfile(sparkProfile()), reader(winsys.VCRuntime{}, errors.New("example")), apitypes.DoctorWarn},
		{"not Windows", fixedProfile(sparkProfile()), reader(winsys.VCRuntime{}, winsys.ErrUnsupported), apitypes.DoctorInfo},
		{"no reader", fixedProfile(sparkProfile()), nil, apitypes.DoctorWarn},
		{"Windows on another processor", fixedProfile(armWithoutRuntime), reader(winsys.VCRuntime{}, nil), apitypes.DoctorInfo},
		{"no Windows", fixedProfile(notSparkProfile()), installedVC, apitypes.DoctorInfo},
		{"profile read fails", failingProfile(), installedVC, apitypes.DoctorInfo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runtimeVCRedist(tt.source, tt.read).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
		})
	}

	t.Run("the version is shown without the v", func(t *testing.T) {
		r := runtimeVCRedist(fixedProfile(sparkProfile()), installedVC).Run(context.Background())
		if !strings.Contains(r.Summary, "14.40.33810.00") || strings.Contains(r.Summary, "v14") {
			t.Errorf("summary = %q, want the version without the v", r.Summary)
		}
	})
	t.Run("missing runtime gives the download address", func(t *testing.T) {
		r := runtimeVCRedist(fixedProfile(sparkProfile()), reader(winsys.VCRuntime{Installed: 0}, nil)).Run(context.Background())
		if !strings.Contains(r.Explanation, vcRuntimeDownload) {
			t.Errorf("explanation = %q, want the download address", r.Explanation)
		}
	})
	t.Run("installed without a version says not given", func(t *testing.T) {
		r := runtimeVCRedist(fixedProfile(sparkProfile()), reader(winsys.VCRuntime{Installed: 1}, nil)).Run(context.Background())
		if v, _ := evidenceOf(r, "version"); v != "not given" {
			t.Errorf("version = %q, want not given", v)
		}
	})
	t.Run("the reader is not called on another processor", func(t *testing.T) {
		called := false
		read := func() (winsys.VCRuntime, error) {
			called = true
			return winsys.VCRuntime{}, nil
		}
		runtimeVCRedist(fixedProfile(armWithoutRuntime), read).Run(context.Background())
		if called {
			t.Error("the reader was called on a processor that does not need the runtime")
		}
	})
}

func TestRuntimeWebView2(t *testing.T) {
	reader := func(rt winsys.WebView2Runtime, err error) func() (winsys.WebView2Runtime, error) {
		return func() (winsys.WebView2Runtime, error) { return rt, err }
	}
	tests := []struct {
		name   string
		read   func() (winsys.WebView2Runtime, error)
		status apitypes.DoctorStatus
	}{
		{"installed for the machine", reader(winsys.WebView2Runtime{Machine: "120.0.2210.91"}, nil), apitypes.DoctorOK},
		{"installed for the user", reader(winsys.WebView2Runtime{User: "121.0.1"}, nil), apitypes.DoctorOK},
		{"only a zero version left", reader(winsys.WebView2Runtime{Machine: "0.0.0.0"}, nil), apitypes.DoctorWarn},
		{"not installed", reader(winsys.WebView2Runtime{}, nil), apitypes.DoctorWarn},
		{"not Windows", reader(winsys.WebView2Runtime{}, winsys.ErrUnsupported), apitypes.DoctorInfo},
		{"read fails", reader(winsys.WebView2Runtime{}, errors.New("example")), apitypes.DoctorWarn},
		{"no reader", nil, apitypes.DoctorWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runtimeWebView2(tt.read).Run(context.Background())
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
		})
	}
	t.Run("the version is in the summary", func(t *testing.T) {
		r := runtimeWebView2(reader(winsys.WebView2Runtime{Machine: "120.0.2210.91"}, nil)).Run(context.Background())
		if !strings.Contains(r.Summary, "120.0.2210.91") {
			t.Errorf("summary = %q, want the version", r.Summary)
		}
	})
	t.Run("missing runtime gives the download address", func(t *testing.T) {
		r := runtimeWebView2(reader(winsys.WebView2Runtime{Machine: "0.0.0.0"}, nil)).Run(context.Background())
		if !strings.Contains(r.Explanation, webView2Download) {
			t.Errorf("explanation = %q, want the download address", r.Explanation)
		}
	})
}

func TestWebView2Version(t *testing.T) {
	tests := []struct {
		name string
		rt   winsys.WebView2Runtime
		want string
	}{
		{"machine first, trimmed", winsys.WebView2Runtime{Machine: " 1.2.3.4 ", User: "5.6"}, "1.2.3.4"},
		{"zero machine version falls back to the user", winsys.WebView2Runtime{Machine: "0.0.0.0", User: "5.6"}, "5.6"},
		{"nothing installed", winsys.WebView2Runtime{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := webView2Version(tt.rt); got != tt.want {
				t.Errorf("webView2Version = %q, want %q", got, tt.want)
			}
		})
	}
}
