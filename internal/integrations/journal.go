package integrations

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// journalName is the name of the integrations journal in the state folder.
const journalName = "integrations-journal.json"

// journal is the integrations journal: one entry for each applied tool.
// Every call reads the file again, because the daemon and a later run can
// both change it.
type journal struct {
	layout config.Layout
}

// journalFile is the content of the journal file.
type journalFile struct {
	Entries []journalEntry `json:"entries"`
}

// journalEntry records one applied integration. It never holds a key value.
type journalEntry struct {
	// Integration is the ID of the integration.
	Integration string `json:"integration"`
	// Path is the settings file.
	Path string `json:"path"`
	// Backup is the copy of the file from before the apply, or "" when
	// the file did not exist.
	Backup string `json:"backup"`
	// Created says that the file did not exist before the apply.
	Created bool `json:"created"`
	// CreatedDirs are the folders that the apply made, outermost first.
	CreatedDirs []string `json:"created_dirs"`
	// Access is the record of the access rights that Undo may give back: the
	// rights that the file had before the setup and still has, or the
	// ownerOnlyRecord. "" means that there is nothing to put back. Undo gives
	// owner only rights whatever this holds when the copy holds a key.
	Access string `json:"access,omitempty"`
	// Written is the SHA-256 of what the apply wrote, in hex.
	Written string `json:"written_sha256"`
	// KeyID and KeyName name the API key that the apply created, or are
	// empty.
	KeyID   string `json:"key_id"`
	KeyName string `json:"key_name"`
	// AppliedAt is the time of the apply.
	AppliedAt time.Time `json:"applied_at"`
}

func (j journal) path() string {
	return filepath.Join(j.layout.StateDir(), journalName)
}

// load reads the journal. A journal that does not exist is empty.
func (j journal) load() (journalFile, error) {
	var f journalFile
	err := store.ReadJSON(j.path(), &f)
	if errors.Is(err, fs.ErrNotExist) {
		return journalFile{Entries: []journalEntry{}}, nil
	}
	if err != nil {
		return journalFile{}, fmt.Errorf("read the integrations journal: %w", err)
	}
	return f, nil
}

// save writes the journal in one step, owner only. The journal holds the
// record of the access rights of a settings file, which can hold SIDs. It
// makes the folders of the home directory first, because the journal may be
// the first thing written.
func (j journal) save(f journalFile) error {
	if err := j.layout.Ensure(); err != nil {
		return fmt.Errorf("make the folders of the home directory: %w", err)
	}
	if f.Entries == nil {
		f.Entries = []journalEntry{}
	}
	if err := store.WriteSecretJSON(j.path(), f); err != nil {
		return fmt.Errorf("write the integrations journal: %w", err)
	}
	return nil
}

// find returns the entry of an integration.
func (j journal) find(id string) (journalEntry, bool, error) {
	f, err := j.load()
	if err != nil {
		return journalEntry{}, false, err
	}
	for _, e := range f.Entries {
		if e.Integration == id {
			return e, true, nil
		}
	}
	return journalEntry{}, false, nil
}

// put replaces the entry of the integration e.Integration with e, exactly
// as given. It adds the entry when the journal holds none.
func (j journal) put(e journalEntry) error {
	f, err := j.load()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(f.Entries, func(old journalEntry) bool { return old.Integration == e.Integration }); i >= 0 {
		f.Entries[i] = e
	} else {
		f.Entries = append(f.Entries, e)
	}
	return j.save(f)
}

// remove drops the entry of an integration.
func (j journal) remove(id string) error {
	f, err := j.load()
	if err != nil {
		return err
	}
	f.Entries = slices.DeleteFunc(f.Entries, func(e journalEntry) bool { return e.Integration == id })
	return j.save(f)
}
