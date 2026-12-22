package integrations

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bambash/spork/internal/store"
)

// accessRights reads and restores who can open a file. A record is text for
// the journal. On Windows it can hold SIDs, so no log line and no error holds
// it.
type accessRights struct {
	// record returns "" for a file on a volume that keeps no rights.
	record func(path string) (string, error)
	// restore gives the file at path the rights of the record. content is
	// what the caller wrote there: a file with other content is not changed.
	// After an error the file is owner only, unless the error wraps
	// errRightsNotKnown.
	restore func(path, record string, content []byte) error
}

// errUnknownRecord says that a record of access rights is not of a form that
// this system writes.
var errUnknownRecord = errors.New("the record of the access rights has an unknown form")

// errRightsNotKnown says that Spork cannot prove the access rights of the file
// that it wrote. The file may have any rights.
var errRightsNotKnown = errors.New("the access rights of the file are not known")

// errNotWritten says that the path no longer leads to the file that Spork
// wrote.
var errNotWritten = errors.New("the path no longer leads to the file that Spork wrote")

// rightsLost is the note that a write leaves when the access rights of the
// settings file were not kept. The file is then owner only, and Spork has
// proven it.
const rightsLost = "Spork could not keep the access rights of the settings file. Only your account can open it now."

// rightsNotKnown is the note for a file whose rights Spork cannot prove.
const rightsNotKnown = "Spork could not check who can open the settings file. Check its access rights."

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

// restoreRights puts rights back on the file that a write made, whose text is
// content. It returns "", rightsLost or rightsNotKnown. An empty record does
// nothing.
func (s *Service) restoreRights(id, path, record string, content []byte) string {
	if record == "" {
		return ""
	}
	err := s.rights.restore(path, record, content)
	if err == nil {
		return ""
	}
	s.log.Warn("the access rights of an integration file cannot be put back", "integration", id, "path", path, "error", err)
	if errors.Is(err, errRightsNotKnown) {
		return rightsNotKnown
	}
	return rightsLost
}

// openWritten opens the file at path without following a link. It checks that
// the path still leads to the open file, that the file is a regular file, and
// that it holds content. The caller reads and changes the rights only through
// the open file, and closes it. The error holds no content and no path.
func openWritten(path string, content []byte) (*os.File, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	if err := checkWritten(f, path, content); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// checkWritten checks that path leads to f, that f is a regular file and that
// f holds content.
func checkWritten(f *os.File, path string, content []byte) error {
	opened, err := f.Stat()
	if err != nil {
		return fmt.Errorf("check the open settings file: %w", withoutPath(err))
	}
	linked, err := os.Lstat(path)
	if err != nil {
		return errNotWritten
	}
	if !opened.Mode().IsRegular() || !linked.Mode().IsRegular() || !os.SameFile(opened, linked) {
		return errNotWritten
	}
	got, err := io.ReadAll(io.LimitReader(f, int64(len(content))+1))
	if err != nil {
		return fmt.Errorf("read the open settings file: %w", withoutPath(err))
	}
	if !bytes.Equal(got, content) {
		return errNotWritten
	}
	return nil
}

// withoutPath returns the cause of an error of an open file. The error of an
// os.File holds the name of the file, and on Windows that name is the path.
// errors.Is still finds the cause.
func withoutPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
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
