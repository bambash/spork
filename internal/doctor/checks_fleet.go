package doctor

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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
	// fleetAsidePrefix and fleetAsideSuffix frame the name of a state file that
	// the fleet moved aside.
	fleetAsidePrefix = "fleet.unreadable-"
	fleetAsideSuffix = ".json"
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
					Explanation: "Spork does not start without it. Close the program that holds the file, or check its access rights, then run 'spork start'. Do not delete the file.",
					Evidence:    append(evidence, apitypes.DoctorEvidence{Label: "error", Value: unreadCause(err).Error()})}
			case err != nil || head.Version != fleetStateVersion:
				return Result{Status: apitypes.DoctorWarn, Summary: "The record of the loaded model is damaged, or has another version.",
					Explanation: "The next start moves the file aside. A model that runs can keep its memory. Restart the computer to free it.",
					Evidence:    evidence}
			}
			name, found, lerr := asideFile(layout)
			if lerr != nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork cannot look for an earlier record of the loaded model.",
					Explanation: "Check that your account can read the state folder in the home directory.",
					Evidence:    append(evidence, apitypes.DoctorEvidence{Label: "error", Value: unreadCause(lerr).Error()})}
			}
			if found {
				return Result{Status: apitypes.DoctorWarn, Summary: "An earlier record of the loaded model was damaged.",
					Explanation: "A model of that time can still run and use memory. Restart the computer to free it, then delete the file that is named here.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "file", Value: filepath.Join("state", name)}}}
			}
			if errors.Is(err, fs.ErrNotExist) {
				return Result{Status: apitypes.DoctorOK, Summary: "No model was loaded yet.", Evidence: evidence}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Spork can read the record of the loaded model.", Evidence: evidence}
		},
	}
}

// errStateNotFolder is the error for a state folder that is a file.
var errStateNotFolder = errors.New("the state folder is a file, not a folder")

// asideFile returns the name of a state file that the fleet moved aside, and
// whether there is one. A state folder that does not exist has no such file.
// A folder that exists and cannot be listed is an error: the check must not
// read it as no file. The names are matched in Go, not as a glob pattern, so
// a home folder with brackets in its name does not hide the file.
func asideFile(layout config.Layout) (string, bool, error) {
	info, err := os.Stat(layout.StateDir())
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, errStateNotFolder
	}
	entries, err := os.ReadDir(layout.StateDir())
	if err != nil {
		return "", false, err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, fleetAsidePrefix) && strings.HasSuffix(name, fleetAsideSuffix) {
			return name, true, nil
		}
	}
	return "", false, nil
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
