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
	// ownerOnly reports whether the file at path admits only its owner: the
	// rights that Spork gives a file with a key. On Linux and macOS the file
	// must have mode 0600 and be owned by the user that runs Spork.
	ownerOnly func(path string) (bool, error)
	// common returns the rights that both records give. false says that this
	// cannot be told.
	common func(a, b string) (string, bool)
	// volume says whether the volume of path keeps access rights. The path
	// must exist. It writes nothing.
	volume func(path string) (volumeRights, error)
}

// ownerOnlyRecord is the record of a file that stays owner only. A second
// apply writes it to the journal when the first record cannot be kept, and
// Undo then gives no rights back. An older build refuses it as an unknown
// record, and the file stays owner only.
const ownerOnlyRecord = "owner-only"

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

// rightsClosed is the note for an Undo that does not put the old rights back.
// The file stays owner only, as the write left it.
const rightsClosed = "Spork did not put back the old access rights of the settings file. Only your account can open it now."

// closedNote returns note, which says that only the owner can open the file at
// path, when that is proven. In any other case it returns rightsNotKnown.
func (s *Service) closedNote(id, path, note string) string {
	owner, err := s.rights.ownerOnly(path)
	if err != nil {
		s.log.Warn("the access rights of an integration file cannot be checked", "integration", id, "path", path, "error", err)
	}
	if err != nil || !owner {
		return rightsNotKnown
	}
	return note
}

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
// content. It returns "", rightsLost, rightsClosed or rightsNotKnown. An empty
// record does nothing. A note that says the file is owner only is given only
// when the file is proven owner only.
func (s *Service) restoreRights(id, path, record string, content []byte) string {
	if record == "" {
		return ""
	}
	if record == ownerOnlyRecord {
		// The write made the file owner only already, so nothing is set.
		return s.closedNote(id, path, rightsClosed)
	}
	err := s.rights.restore(path, record, content)
	if err == nil {
		return ""
	}
	s.log.Warn("the access rights of an integration file cannot be put back", "integration", id, "path", path, "error", err)
	if errors.Is(err, errRightsNotKnown) {
		return rightsNotKnown
	}
	return s.closedNote(id, path, rightsLost)
}

// undoRecord returns the record that a write keeps for a file: the rights that
// both the first record and the rights that the file has now give. A file that
// is owner only as Spork left it gets the first record. first is the record of
// the first setup, and now is the record of the rights that the file has. known
// is false when now could not be read. Whenever something cannot be read or
// compared, the answer is ownerOnlyRecord.
func (s *Service) undoRecord(id, path, first, now string, known bool) string {
	if first == "" {
		return now
	}
	if first == ownerOnlyRecord || !known || now == "" {
		return ownerOnlyRecord
	}
	if now == first {
		return first
	}
	owner, err := s.rights.ownerOnly(path)
	if err != nil {
		s.log.Warn("the access rights of an integration file cannot be compared", "integration", id, "path", path, "error", err)
		return ownerOnlyRecord
	}
	if owner {
		return first
	}
	if both, ok := s.rights.common(first, now); ok {
		return both
	}
	return ownerOnlyRecord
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
