package client_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
)

// newLayout returns a layout in a new temporary home directory with its
// folders.
func newLayout(t *testing.T) config.Layout {
	t.Helper()
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatalf("create the home directory: %v", err)
	}
	return layout
}

func TestRunInfoRoundTrip(t *testing.T) {
	layout := newLayout(t)
	want := client.RunInfo{
		PID: 4242,
		// A stamp that a 64-bit floating point number cannot hold.
		Created:     134102345678901235,
		StartedAt:   time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC),
		ControlAddr: "127.0.0.1:7776",
		GatewayAddr: "127.0.0.1:7775",
		Version:     "1.2.3",
	}
	if err := client.WriteRunInfo(layout, want); err != nil {
		t.Fatalf("WriteRunInfo: %v", err)
	}

	got, err := client.ReadRunInfo(layout)
	if err != nil {
		t.Fatalf("ReadRunInfo: %v", err)
	}
	if got.PID != want.PID || got.Created != want.Created || !got.StartedAt.Equal(want.StartedAt) ||
		got.ControlAddr != want.ControlAddr || got.GatewayAddr != want.GatewayAddr || got.Version != want.Version {
		t.Errorf("ReadRunInfo = %+v, want %+v", got, want)
	}

	// The names in the file are the contract with the tray and with other
	// tools that read it.
	data, err := os.ReadFile(layout.DaemonFile())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("the run file is not JSON: %v", err)
	}
	wantFields := map[string]any{
		"pid": float64(4242),
		// The stamp is text, so no reader rounds it.
		"created":      "134102345678901235",
		"started_at":   "2031-03-04T05:06:07Z",
		"control_addr": "127.0.0.1:7776",
		"gateway_addr": "127.0.0.1:7775",
		"version":      "1.2.3",
	}
	if len(fields) != len(wantFields) {
		t.Errorf("the run file has the fields %v, want %v", fields, wantFields)
	}
	for name, value := range wantFields {
		if fields[name] != value {
			t.Errorf("field %s = %v, want %v", name, fields[name], value)
		}
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(layout.DaemonFile())
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode of the run file = %o, want 600", got)
		}
	}
}

// A run file without the creation stamp reads as a stamp of zero.
func TestReadRunInfoWithoutACreationStamp(t *testing.T) {
	layout := newLayout(t)
	content := `{"pid": 4242, "started_at": "2031-03-04T05:06:07Z", "control_addr": "127.0.0.1:7776"}`
	if err := os.WriteFile(layout.DaemonFile(), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := client.ReadRunInfo(layout)
	if err != nil {
		t.Fatalf("ReadRunInfo: %v", err)
	}
	if got.PID != 4242 || got.Created != 0 || got.ControlAddr != "127.0.0.1:7776" {
		t.Errorf("ReadRunInfo = %+v, want the pid, the address and no stamp", got)
	}
}

func TestWriteRunInfoReplacesTheFile(t *testing.T) {
	layout := newLayout(t)
	for _, pid := range []int{1001, 1002} {
		if err := client.WriteRunInfo(layout, client.RunInfo{PID: pid, ControlAddr: "127.0.0.1:7776"}); err != nil {
			t.Fatalf("WriteRunInfo: %v", err)
		}
	}
	got, err := client.ReadRunInfo(layout)
	if err != nil {
		t.Fatal(err)
	}
	if got.PID != 1002 {
		t.Errorf("pid = %d, want the pid of the second write", got.PID)
	}
	// The write leaves no temporary file beside the run file.
	entries, err := os.ReadDir(layout.RunDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "daemon.json" {
			t.Errorf("the run folder holds %s beside the run file", entry.Name())
		}
	}
}

func TestWriteRunInfoNeedsTheFoldersOfTheLayout(t *testing.T) {
	// The home directory exists and the run folder does not.
	layout := config.Layout{Home: t.TempDir()}
	err := client.WriteRunInfo(layout, client.RunInfo{PID: 1})
	if err == nil {
		t.Fatal("WriteRunInfo wrote into a folder that does not exist")
	}
	if !strings.Contains(err.Error(), "write the run file") {
		t.Errorf("error = %q, want it to say what failed", err)
	}
}

func TestReadRunInfoWithoutARunFile(t *testing.T) {
	_, err := client.ReadRunInfo(newLayout(t))
	if !errors.Is(err, client.ErrNotRunning) {
		t.Errorf("error = %v, want one that is ErrNotRunning", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want one that is fs.ErrNotExist", err)
	}
}

// A run file that cannot be read says nothing about the daemon. So the
// error is not ErrNotRunning: a command must not start a second daemon
// because of it.
func TestReadRunInfoOfADamagedFile(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":       "daemon is here",
		"an empty file":  "",
		"half an object": `{"pid": 4242, "control_addr": "127.0.`,
		"another shape":  `{"pid": "many"}`,
	} {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			if err := os.WriteFile(layout.DaemonFile(), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := client.ReadRunInfo(layout)
			if err == nil {
				t.Fatal("ReadRunInfo read a damaged run file")
			}
			if errors.Is(err, client.ErrNotRunning) {
				t.Errorf("error = %v, which reads as a daemon that does not run", err)
			}
			if !strings.Contains(err.Error(), "read the run file") {
				t.Errorf("error = %q, want it to say what failed", err)
			}
		})
	}
}

// TestReadRunInfoOfAnotherBoot: a run file of another run of the system reads as no
// daemon. Its content still comes back, for a log. Every other case reads as before.
func TestReadRunInfoOfAnotherBoot(t *testing.T) {
	errUnreadable := errors.New("the boot ID file is missing")
	tests := []struct {
		name     string
		saved    string
		now      string
		nowErr   error
		wantNone bool
	}{
		{"another boot ID", "boot-a", "boot-b", nil, true},
		{"equal boot IDs", "boot-a", "boot-a", nil, false},
		{"boot ID unreadable now", "boot-a", "", errUnreadable, false},
		{"boot ID empty now", "boot-a", "", nil, false},
		{"no boot ID saved", "", "boot-b", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := newLayout(t)
			if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242, ControlAddr: "127.0.0.1:7776", Boot: tt.saved}); err != nil {
				t.Fatal(err)
			}
			got, err := client.ReadRunInfoWith(layout, func() (string, error) { return tt.now, tt.nowErr })
			if got.PID != 4242 || got.ControlAddr != "127.0.0.1:7776" {
				t.Errorf("the content = %+v, want the saved pid and address", got)
			}
			if tt.wantNone {
				if !errors.Is(err, client.ErrNotRunning) {
					t.Errorf("error = %v, want ErrNotRunning", err)
				}
				return
			}
			if err != nil {
				t.Errorf("error = %v, want none", err)
			}
		})
	}
}

// TestReadRunInfoWithoutABootIDDoesNotAskTheSystem: a run file that names no boot ID
// is read as before, and the boot ID of the system is not asked for.
func TestReadRunInfoWithoutABootIDDoesNotAskTheSystem(t *testing.T) {
	layout := newLayout(t)
	if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242}); err != nil {
		t.Fatal(err)
	}
	asked := false
	if _, err := client.ReadRunInfoWith(layout, func() (string, error) {
		asked = true
		return "boot-b", nil
	}); err != nil {
		t.Errorf("ReadRunInfo = %v, want none", err)
	}
	if asked {
		t.Error("the boot ID of the system was asked for a run file that names none")
	}
}

// TestTheRunFileHoldsTheBootID: the boot ID goes into the file under "boot", and a
// run file without one has no such field.
func TestTheRunFileHoldsTheBootID(t *testing.T) {
	layout := newLayout(t)
	if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242, Boot: "boot-a"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(layout.DaemonFile())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("the run file is not JSON: %v", err)
	}
	if fields["boot"] != "boot-a" {
		t.Errorf("field boot = %v, want boot-a", fields["boot"])
	}
}
