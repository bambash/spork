package doctor

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

func TestHomeWritable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	tests := []struct {
		name   string
		home   string
		status apitypes.DoctorStatus
	}{
		{"writable folder", t.TempDir(), apitypes.DoctorOK},
		{"folder that does not exist", missing, apitypes.DoctorInfo},
		{"file, not a folder", file, apitypes.DoctorFail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := homeWritable(config.Layout{Home: tt.home}).Run(context.Background())
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if tt.status == apitypes.DoctorOK {
				entries, err := os.ReadDir(tt.home)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 0 {
					t.Errorf("the home holds %d files after the check, want none", len(entries))
				}
			}
		})
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("the check made the missing folder, want it to stay missing")
	}
}

// holdPort holds a loopback port for the length of the test and returns it.
func holdPort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

func TestPortsFreeReportsAPortThatAnotherProgramHolds(t *testing.T) {
	cfg := config.Config{}
	cfg.Control.Port = holdPort(t)
	cfg.Gateway.Port = 0
	cfg.Gateway.Host = "127.0.0.1"
	r := portsFree(cfg, nil).Run(context.Background())
	if r.Status != apitypes.DoctorFail || !strings.Contains(r.Summary, "control.port") {
		t.Fatalf("result = %+v, want fail naming control.port", r)
	}
	var gateway string
	for _, e := range r.Evidence {
		if e.Label == "gateway.port" {
			gateway = e.Value
		}
	}
	if !strings.Contains(gateway, "chosen by the system") {
		t.Errorf("gateway.port evidence = %q, want \"chosen by the system\"", gateway)
	}
}

func TestPortsFreeCountsThePortsOfTheDaemonAsFine(t *testing.T) {
	port := holdPort(t)
	cfg := config.Config{}
	cfg.Control.Port = port
	daemon := func(context.Context) []int { return []int{port} }
	r := portsFree(cfg, daemon).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Fatalf("status = %s, want ok (%s)", r.Status, r.Summary)
	}
	if !strings.Contains(r.Evidence[0].Value, "held by the running Spork daemon") {
		t.Errorf("control.port evidence = %q, want the daemon text", r.Evidence[0].Value)
	}
}

func TestPortsFreeReportsAFreePort(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{}
	cfg.Control.Port = port
	r := portsFree(cfg, nil).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Fatalf("status = %s, want ok (%s)", r.Status, r.Summary)
	}
	if !strings.Contains(r.Evidence[0].Value, "free") {
		t.Errorf("control.port evidence = %q, want free", r.Evidence[0].Value)
	}
}

func TestPortsFreeWithSystemPortsIsOK(t *testing.T) {
	r := portsFree(config.Config{}, nil).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Fatalf("status = %s, want ok (%s)", r.Status, r.Summary)
	}
}
