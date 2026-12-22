package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// TestFleetStateCheck gives the state file of the fleet in each state, and
// the result for each. A folder in the place of the file is a file that
// cannot be read: on every system its read fails and is not a decode error.
func TestFleetStateCheck(t *testing.T) {
	asideName := "fleet.unreadable-20261222T080000Z.json"
	tests := []struct {
		name    string
		file    func(t *testing.T, state string) // writes the file, or nothing
		want    apitypes.DoctorStatus
		summary string
		aside   string // the name of the file that was moved aside, or empty
	}{
		{name: "missing", file: func(*testing.T, string) {}, want: apitypes.DoctorOK, summary: "No model was loaded yet."},
		{name: "good", file: writeStateFile(`{"version":1,"instances":[]}`), want: apitypes.DoctorOK,
			summary: "Spork can read the record of the loaded model."},
		{name: "damaged", file: writeStateFile(`{"version":1,`), want: apitypes.DoctorWarn,
			summary: "The record of the loaded model is damaged, or has another version."},
		{name: "another version", file: writeStateFile(`{"version":2,"instances":[]}`), want: apitypes.DoctorWarn,
			summary: "The record of the loaded model is damaged, or has another version."},
		{name: "not read", file: func(t *testing.T, state string) {
			if err := os.Mkdir(filepath.Join(state, fleetStateName), 0o700); err != nil {
				t.Fatal(err)
			}
		}, want: apitypes.DoctorFail, summary: "Spork cannot read the record of the loaded model."},
		{name: "moved aside, good file", file: moveAside(asideName, `{"version":1,"instances":[]}`),
			want: apitypes.DoctorWarn, summary: "An earlier record of the loaded model was damaged.", aside: asideName},
		{name: "moved aside, no file", file: moveAside(asideName, ""),
			want: apitypes.DoctorWarn, summary: "An earlier record of the loaded model was damaged.", aside: asideName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := config.Layout{Home: t.TempDir()}
			state := layout.StateDir()
			if err := os.MkdirAll(state, 0o700); err != nil {
				t.Fatal(err)
			}
			tt.file(t, state)

			r := fleetState(layout).Run(context.Background())
			if r.Status != tt.want {
				t.Errorf("status = %s, want %s (%s)", r.Status, tt.want, r.Summary)
			}
			if r.Summary != tt.summary {
				t.Errorf("summary = %q, want %q", r.Summary, tt.summary)
			}
			for _, e := range r.Evidence {
				if strings.Contains(e.Value, layout.Home) {
					t.Errorf("evidence %s = %q names the home folder", e.Label, e.Value)
				}
			}
			if tt.aside != "" && !hasEvidence(r, filepath.Join("state", tt.aside)) {
				t.Errorf("evidence = %v, want the file %s", r.Evidence, filepath.Join("state", tt.aside))
			}
		})
	}
}

// TestFleetStateFindsTheFileInAFolderWithBrackets gives a home folder whose
// name has brackets, which a glob pattern would read as a class. The moved
// aside file must still be found.
func TestFleetStateFindsTheFileInAFolderWithBrackets(t *testing.T) {
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "home[1]")}
	if err := os.MkdirAll(layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	name := "fleet.unreadable-20261222T080000Z.json"
	moveAside(name, "")(t, layout.StateDir())
	r := fleetState(layout).Run(context.Background())
	if r.Status != apitypes.DoctorWarn || !hasEvidence(r, filepath.Join("state", name)) {
		t.Errorf("status = %s, evidence = %v; want warn with the file %s", r.Status, r.Evidence, name)
	}
}

// TestFleetStateWarnsWhenTheStateFolderIsAFile gives a state folder that is a
// file. The check must not read that as no record. What the read reports
// depends on the system: Windows gives not-exist, so the check warns; Linux
// gives an error that is not not-exist, so the check fails, as the fleet does.
// The test requires that the check is not ok, and that it holds no path.
func TestFleetStateWarnsWhenTheStateFolderIsAFile(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := os.WriteFile(layout.StateDir(), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := fleetState(layout).Run(context.Background())
	if r.Status == apitypes.DoctorOK {
		t.Errorf("status = ok (%q) for a state folder that is a file", r.Summary)
	}
	for _, e := range r.Evidence {
		if strings.Contains(e.Value, layout.Home) {
			t.Errorf("evidence %s = %q names the home folder", e.Label, e.Value)
		}
	}
}

// writeStateFile returns a step that writes the content to the state file.
func writeStateFile(content string) func(t *testing.T, state string) {
	return func(t *testing.T, state string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(state, fleetStateName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// moveAside returns a step that writes a damaged state file, moves it aside
// under the name, and then writes the content of the state file, if any.
func moveAside(name, content string) func(t *testing.T, state string) {
	return func(t *testing.T, state string) {
		t.Helper()
		writeStateFile(`{"version":1,`)(t, state)
		if err := os.Rename(filepath.Join(state, fleetStateName), filepath.Join(state, name)); err != nil {
			t.Fatal(err)
		}
		if content != "" {
			writeStateFile(content)(t, state)
		}
	}
}

// hasEvidence reports whether a result holds the value.
func hasEvidence(r Result, value string) bool {
	for _, e := range r.Evidence {
		if e.Value == value {
			return true
		}
	}
	return false
}
