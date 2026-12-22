package integrations

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/bambash/spork/internal/store"
)

// accessRights reads and restores who can open a file. A record is text for
// the journal. On Windows it can hold SIDs, so no log line and no error holds
// it.
type accessRights struct {
	// record returns "" for a file on a volume that keeps no rights.
	record  func(path string) (string, error)
	restore func(path, record string) error
}

// errUnknownRecord says that a record of access rights is not of a form that
// this system writes.
var errUnknownRecord = errors.New("the record of the access rights has an unknown form")

// rightsLost is the note that a write leaves when the access rights of the
// settings file were not kept. The file is then owner only.
const rightsLost = "Spork could not keep the access rights of the settings file. Only your account can open it now."

// recordRights returns the rights of a file. ok is false when they cannot be
// read.
func (s *Service) recordRights(id, path string) (record string, ok bool) {
	record, err := s.rights.record(path)
	if err != nil {
		s.log.Warn("the access rights of an integration file cannot be read", "integration", id, "path", path, "error", err)
		return "", false
	}
	return record, true
}

// restoreRights puts rights back after a write. It returns "" or rightsLost.
// An empty record does nothing.
func (s *Service) restoreRights(id, path, record string) string {
	if record == "" {
		return ""
	}
	if err := s.rights.restore(path, record); err != nil {
		s.log.Warn("the access rights of an integration file cannot be put back", "integration", id, "path", path, "error", err)
		return rightsLost
	}
	return ""
}

// removeLeftovers removes the temporary files that a write of Spork left in
// the folder of a settings file. The name form is the one that
// store.RemoveStaleTemp knows, and no other file is touched. The age is zero:
// the caller holds writeMu, so no write of Spork runs at the same time, and
// only the daemon writes these files. The caller holds writeMu.
func (s *Service) removeLeftovers(id, path string) {
	removed, err := store.RemoveStaleTemp(filepath.Dir(path), 0)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		s.log.Warn("the leftover files of an integration cannot be listed", "integration", id, "path", path, "error", err)
		return
	}
	if removed > 0 {
		s.log.Info("removed the leftover files of an integration", "integration", id, "count", removed)
	}
}
