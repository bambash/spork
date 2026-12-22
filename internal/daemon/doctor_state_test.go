package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/doctor"
)

// TestDoctorKnowsTheFileThatTheFleetMovesAside guards the names and the
// version that the Doctor check fleet-state copies from internal/fleet. The
// check cannot import the fleet, so the test shows what the fleet does with
// the files, and then asks the check. A change of the name of the state file,
// of the pattern of the file that was moved aside, or of the version, fails it.
func TestDoctorKnowsTheFileThatTheFleetMovesAside(t *testing.T) {
	t.Run("a damaged file is moved aside and the check warns", func(t *testing.T) {
		opts := testOptions(t)
		if err := opts.Layout.Ensure(); err != nil {
			t.Fatal(err)
		}
		stateFile := filepath.Join(opts.Layout.StateDir(), "fleet.json")
		if err := os.WriteFile(stateFile, []byte(`{"version":1,`), 0o600); err != nil {
			t.Fatal(err)
		}
		d := start(t, opts)
		if err := d.stop(t); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
			t.Fatalf("the damaged state file is still in place: %v", err)
		}
		matches, err := filepath.Glob(filepath.Join(opts.Layout.StateDir(), "fleet.unreadable-*.json"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("the files that were moved aside = %v (%v), want one", matches, err)
		}

		f := doctorFinding(t, opts)
		if f.Status != apitypes.DoctorWarn {
			t.Fatalf("fleet-state = %s (%s), want warn", f.Status, f.Summary)
		}
		want := filepath.Join("state", filepath.Base(matches[0]))
		if len(f.Evidence) != 1 || f.Evidence[0].Value != want {
			t.Errorf("evidence = %v, want the file %s", f.Evidence, want)
		}
	})

	t.Run("a file of the version that the fleet reads is kept and the check is ok", func(t *testing.T) {
		opts := testOptions(t)
		if err := opts.Layout.Ensure(); err != nil {
			t.Fatal(err)
		}
		stateFile := filepath.Join(opts.Layout.StateDir(), "fleet.json")
		// The version 1 is the version that the fleet reads. If the fleet
		// moves to another version, this file is moved aside, and the test fails.
		content := []byte(`{"version":1,"instances":[]}`)
		if err := os.WriteFile(stateFile, content, 0o600); err != nil {
			t.Fatal(err)
		}
		d := start(t, opts)
		if err := d.stop(t); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got, err := os.ReadFile(stateFile)
		if err != nil {
			t.Fatalf("the state file is gone: %v", err)
		}
		if !bytes.Equal(got, content) {
			t.Errorf("the state file changed to %q", got)
		}
		if matches, _ := filepath.Glob(filepath.Join(opts.Layout.StateDir(), "fleet.unreadable-*.json")); len(matches) != 0 {
			t.Errorf("the fleet moved a good file aside: %v", matches)
		}
		f := doctorFinding(t, opts)
		if f.Status != apitypes.DoctorOK {
			t.Errorf("fleet-state = %s (%s), want ok", f.Status, f.Summary)
		}
		// The check names the file that it read, so a changed name in the check
		// shows here.
		if len(f.Evidence) != 1 || f.Evidence[0].Value != filepath.Join("state", "fleet.json") {
			t.Errorf("evidence = %v, want the file state/fleet.json", f.Evidence)
		}
	})
}

// doctorFinding runs only the check fleet-state on the home of opts and
// returns its finding.
func doctorFinding(t *testing.T, opts Options) apitypes.DoctorFinding {
	t.Helper()
	d, err := doctor.New(doctor.Deps{Layout: opts.Layout})
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(callContext(t), "fleet-state")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Check == "fleet-state" {
				return f
			}
		}
	}
	t.Fatal("the report has no finding for fleet-state")
	return apitypes.DoctorFinding{}
}
