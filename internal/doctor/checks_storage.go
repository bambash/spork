package doctor

import (
	"context"
	"fmt"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// The free space that storage.space asks for. A download or an install that
// does not fit stops part way, after a long wait.
const (
	// modelsDiskRoom is the free space that the disk of the models folder
	// needs: the size of one large model. A model that fills the GPU share
	// of an RTX Spark is tens of GB.
	modelsDiskRoom = 32 << 30
	// homeDiskRoom is the free space that the disk of the home directory
	// needs. The home directory holds the engine installs, and one with its
	// Python environment takes several GB.
	homeDiskRoom = 10 << 30
)

// storageSpace checks the free space of each disk that holds a folder of
// Spork. It reads the disks of the machine profile, which reads each volume
// once. It names a disk by what Spork keeps on it, never by its drive, so a
// finding reads the same on every machine.
func storageSpace(profile *profileSource) Check {
	return Check{
		ID: "storage.space", Title: "The disks of Spork have free space", Group: GroupStorage,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			if err != nil {
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the machine profile, so it cannot tell.",
					Explanation: seeIdentity}
			}
			var evidence []apitypes.DoctorEvidence
			var short []string
			for _, d := range p.Disks {
				label, need := diskRole(d)
				evidence = append(evidence, apitypes.DoctorEvidence{Label: label,
					Value: fmt.Sprintf("%s free of %s", sizeText(d.FreeBytes), sizeText(d.TotalBytes))})
				if need > 0 && d.FreeBytes < need {
					short = append(short, fmt.Sprintf("%s has %s free, less than %s", label, sizeText(d.FreeBytes), sizeText(need)))
				}
			}
			for _, f := range p.FoldersWithoutDisk {
				evidence = append(evidence, apitypes.DoctorEvidence{Label: folderLabel(f.Role), Value: "not read: " + f.Absent.Message})
			}
			if len(evidence) == 0 {
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork has no folder whose disk it could read."}
			}
			why := fmt.Sprintf("A model download or an engine install that does not fit stops part way, after a long wait. "+
				"Spork asks for %s free on the disk of the models folder, the size of a large model, and %s on the disk of its home directory, for engine installs. "+
				"Spork reads the other model folders and writes nothing there, so their disks need no free space.",
				sizeText(modelsDiskRoom), sizeText(homeDiskRoom))
			if len(short) > 0 {
				return Result{Status: apitypes.DoctorWarn, Summary: upperFirst(strings.Join(short, "; ")) + ".",
					Explanation: why + " Free some space, or choose a models folder on another disk.", Evidence: evidence}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Each disk of Spork has room for a large model or an engine install.",
				Explanation: why, Evidence: evidence}
		},
	}
}

// diskRole names a disk by what Spork keeps on it, and gives the free space
// that it needs. A disk that holds only other model folders needs none.
func diskRole(d machine.Disk) (string, int64) {
	var home, models bool
	for _, f := range d.Folders {
		switch f.Role {
		case machine.FolderHome:
			home = true
		case machine.FolderModels:
			models = true
		}
	}
	switch {
	case home && models:
		return "the models and home disk", modelsDiskRoom
	case models:
		return "the models disk", modelsDiskRoom
	case home:
		return "the home disk", homeDiskRoom
	}
	return "a disk of other model folders", 0
}

// folderLabel names a folder whose disk Spork could not read.
func folderLabel(role machine.FolderRole) string {
	switch role {
	case machine.FolderHome:
		return "home directory"
	case machine.FolderModels:
		return "models folder"
	}
	return "other model folder"
}

// upperFirst writes the first letter of an ASCII text in upper case.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
