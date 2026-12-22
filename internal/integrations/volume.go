package integrations

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bambash/spork/internal/api/apitypes"
)

// volumeRights says whether a volume keeps the access rights of a file.
type volumeRights int

const (
	// rightsUnproven: this cannot be told before a write. It is the zero
	// value, so a fact that is missing never counts as kept.
	rightsUnproven volumeRights = iota
	// rightsKept: the volume keeps access rights.
	rightsKept
	// rightsAbsent: the volume keeps none, so other accounts can open every
	// file on it.
	rightsAbsent
)

// noRightsText is the reason of an integration on a volume that keeps no
// access rights, and the start of its error.
const noRightsText = "The drive of the settings file keeps no access rights, so other accounts on this computer can open the file. Spork does not write an API key into it."

// noProofText is the error of an Apply that cannot prove owner only rights.
const noProofText = "Spork could not make a file in the settings folder that only your account can open. It created no API key and did not change the settings file."

// onlyYouNote is the sentence of the preview for a settings file that exists on
// a volume that keeps access rights. Apply proves it before the key exists.
const onlyYouNote = "Only your account can open the file while it holds the key. Undo puts the old access rights back when that is safe."

// checkFirstNote is the sentence of the preview when Spork cannot tell the
// rights of the volume before the write.
const checkFirstNote = "Before Spork creates the key, it checks that it can make a file in the settings folder that only your account can open. If it cannot, Apply stops and does not change the settings file."

// keyRemedy says what to do instead of a key in the settings file.
func keyRemedy(t Tool) string {
	if t.LaunchEnv != nil && !t.LaunchNeedsFile {
		return fmt.Sprintf(" To use %s with Spork, run spork launch %s: it writes no key to a file.", t.Title, t.ID)
	}
	return " Move the settings folder to a drive that keeps access rights, then preview the change again."
}

// noRights refuses a key on a volume that keeps no access rights.
func noRights(t Tool) error {
	return &Error{Code: apitypes.CodeIntegrationCannotApply, Message: noRightsText + keyRemedy(t)}
}

// noProof refuses a key when no owner-only file can be proven.
func noProof(t Tool) error {
	return &Error{Code: apitypes.CodeIntegrationCannotApply, Message: noProofText + keyRemedy(t)}
}

// nearestExisting returns path, or the nearest folder above it that exists.
// The settings file and its folders may not exist yet, and they come to be on
// the volume of that folder.
func nearestExisting(path string) (string, error) {
	for {
		_, err := os.Lstat(path)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", withoutPath(err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", fmt.Errorf("no folder of the settings file exists: %w", fs.ErrNotExist)
		}
		path = parent
	}
}

// volumeOf returns what is known of the volume of a settings file. A fact that
// cannot be read is rightsUnproven: Apply then proves the rights or refuses.
func (s *Service) volumeOf(id, path string) volumeRights {
	existing, err := nearestExisting(path)
	if err != nil {
		s.log.Debug("an integration cannot find the volume of its settings file", "integration", id, "path", path, "error", err)
		return rightsUnproven
	}
	v, err := s.rights.volume(existing)
	if err != nil {
		s.log.Debug("an integration cannot read the volume of its settings file", "integration", id, "path", path, "error", err)
		return rightsUnproven
	}
	return v
}

// proveOwnerOnly checks that a file that Spork writes beside the settings file
// admits only its owner. It runs before the key is created. The copy of the
// settings file is the proof. Without one, an empty copy stands in and is
// removed at once.
func (s *Service) proveOwnerOnly(t Tool, path, backup string) error {
	probe := backup
	if probe == "" {
		var err error
		if probe, err = s.writeBackup(path, nil); err != nil {
			return s.copyFailure(t, err)
		}
		defer func() {
			if err := os.Remove(probe); err != nil {
				s.log.Warn("an integration could not remove its empty proof file", "integration", t.ID, "path", path, "error", err)
			}
		}()
	}
	owner, err := s.rights.ownerOnly(probe)
	if err == nil && owner {
		return nil
	}
	s.log.Warn("an integration cannot prove that a new file is owner only", "integration", t.ID, "path", path, "error", err)
	return noProof(t)
}

// copyFailure turns the failure of a copy into the answer of Apply. A volume
// that refuses the owner-only mode gives a permission error, and so does a
// folder that cannot be written.
func (s *Service) copyFailure(t Tool, err error) error {
	if t.KeyInFile && errors.Is(err, fs.ErrPermission) {
		s.log.Warn("an integration cannot write a copy", "integration", t.ID, "error", err)
		return noProof(t)
	}
	return err
}
