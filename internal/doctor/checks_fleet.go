package doctor

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// The names and the version of the state file of the fleet. The fleet is in
// internal/fleet, and this package cannot import it. A test in internal/daemon
// fails when the fleet moves to another name or version.
const (
	// fleetStateName is the name of the state file in the state folder.
	fleetStateName = "fleet.json"
	// fleetAsidePattern matches a state file that the fleet moved aside.
	fleetAsidePattern = "fleet.unreadable-*.json"
	// fleetStateVersion is the version that the fleet reads and writes.
	fleetStateVersion = 1
)

// fleetStateHead is the part of the state file that the check reads. The
// other fields are not decoded, so a damaged instance record is not found.
type fleetStateHead struct {
	Version int `json:"version"`
}

// fleetState reports whether the state file of the fleet can be read. The
// fleet does not start when the file exists and cannot be read. It moves a
// file that was read and is damaged, or has another version, aside at its
// start. The read of store.ReadJSON waits about one second for a file that
// another program holds, as the fleet does. That wait is acceptable here: the
// check runs only in spork doctor and on the Doctor page.
func fleetState(layout config.Layout) Check {
	return Check{
		ID: "fleet-state", Title: "The record of the loaded model is readable", Group: GroupSpork,
		Run: func(context.Context) Result {
			evidence := []apitypes.DoctorEvidence{{Label: "file", Value: filepath.Join("state", fleetStateName)}}
			var head fleetStateHead
			err := store.ReadJSON(filepath.Join(layout.StateDir(), fleetStateName), &head)
			var damaged *store.DecodeError
			switch {
			case errors.Is(err, fs.ErrNotExist):
				// No state file. An earlier file that was moved aside still counts.
			case err != nil && !errors.As(err, &damaged):
				return Result{Status: apitypes.DoctorFail, Summary: "Spork cannot read the record of the loaded model.",
					Explanation: "Spork does not start without it. Close the program that holds the file, or check its access rights, then run `spork start`. Do not delete the file.",
					Evidence:    append(evidence, apitypes.DoctorEvidence{Label: "error", Value: unreadCause(err).Error()})}
			case err != nil || head.Version != fleetStateVersion:
				return Result{Status: apitypes.DoctorWarn, Summary: "The record of the loaded model is damaged, or has another version.",
					Explanation: "The next start moves the file aside. A model that runs can keep its memory: end its process, or restart the computer.",
					Evidence:    evidence}
			}
			if name, ok := asideFile(layout); ok {
				return Result{Status: apitypes.DoctorWarn, Summary: "An earlier record of the loaded model was damaged.",
					Explanation: "A model of that time can still run and use memory. End its process or restart the computer, then delete the file that is named here.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "file", Value: filepath.Join("state", name)}}}
			}
			if errors.Is(err, fs.ErrNotExist) {
				return Result{Status: apitypes.DoctorOK, Summary: "No model was loaded yet.", Evidence: evidence}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Spork can read the record of the loaded model.", Evidence: evidence}
		},
	}
}

// asideFile returns the name of a state file that the fleet moved aside, and
// whether there is one. A folder that cannot be listed has no such file.
func asideFile(layout config.Layout) (string, bool) {
	matches, err := filepath.Glob(filepath.Join(layout.StateDir(), fleetAsidePattern))
	if err != nil || len(matches) == 0 {
		return "", false
	}
	return filepath.Base(matches[0]), true
}

// unreadCause returns the cause of a failed read without the path, which
// holds the home folder.
func unreadCause(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}
