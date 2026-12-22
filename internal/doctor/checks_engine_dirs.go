package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// engineDirsAccess reports whether another account can change a folder that
// the user added to engines.dirs. Spork runs the engine from such a folder as
// the user, so another account could make it run code as the user. The check
// names the folders by their position in the setting and never by their path.
// It has no fix: a folder outside the home is the user's to change.
func engineDirsAccess(dirs []string, read func(string) config.FolderAccess) Check {
	return Check{
		ID: "engine-dirs-access", Title: "Other accounts cannot change the engine folders that you added", Group: GroupEngines,
		Run: func(context.Context) Result {
			return engineDirsResult(dirs, read)
		},
	}
}

// engineDirsResult grades the folders of engines.dirs. A folder that another
// account can change is a warning. A folder that cannot be read is information
// when no other folder is open.
func engineDirsResult(dirs []string, read func(string) config.FolderAccess) Result {
	var evidence []apitypes.DoctorEvidence
	changed, unknown := 0, 0
	for i, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		label := fmt.Sprintf("engines.dirs %d", i+1)
		folder := read(dir)
		switch {
		case folder.Err != nil && errors.Is(folder.Err, fs.ErrNotExist):
			evidence = append(evidence, apitypes.DoctorEvidence{Label: label, Value: "not found"})
		case folder.Err != nil:
			unknown++
			evidence = append(evidence, apitypes.DoctorEvidence{Label: label, Value: "unknown"})
		case folder.Open.Change:
			changed++
			evidence = append(evidence, apitypes.DoctorEvidence{Label: label, Value: openWords(folder.Open.Reason)})
		case folder.Open.Read:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: label, Value: openWords(folder.Open.Reason)})
		default:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: label, Value: "private"})
		}
	}
	switch {
	case changed > 0:
		return Result{Status: apitypes.DoctorWarn,
			Summary:     fmt.Sprintf("Other accounts can change files in %s that you added.", engineFolders(changed)),
			Explanation: "Spork runs programs from these folders as you, so another account can make them run code as you. Change the access rights of the folder, or remove it from engines.dirs. Spork does not change a folder outside its home.",
			Evidence:    evidence}
	case unknown > 0:
		return Result{Status: apitypes.DoctorInfo,
			Summary:     "Spork cannot read who can change an engine folder that you added.",
			Explanation: "Check that your account can read the folder.",
			Evidence:    evidence}
	}
	return Result{Status: apitypes.DoctorOK, Summary: "Other accounts cannot change the engine folders that you added.", Evidence: evidence}
}

// engineFolders names a count of engine folders with the right plural.
func engineFolders(n int) string {
	if n == 1 {
		return "1 engine folder"
	}
	return fmt.Sprintf("%d engine folders", n)
}
