package doctor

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

// journalName is the name of the undo journal in the state folder.
const journalName = "doctor-journal.json"

// journal is the undo journal: one entry for each applied fix. Every call
// reads the file again, because the daemon and the command line can both
// apply a fix.
type journal struct {
	layout config.Layout
}

// journalFile is the content of the journal file.
type journalFile struct {
	Entries []journalEntry `json:"entries"`
}

// journalEntry records one applied fix.
type journalEntry struct {
	// Fix is the ID of the fix.
	Fix string `json:"fix"`
	// Target is what the fix changed, such as the GUID of a power scheme,
	// or empty for a fix with one fixed target. Undo changes this target.
	Target string `json:"target,omitempty"`
	// Previous is the value before the first apply. Undo puts it back.
	Previous string `json:"previous"`
	// Value is the value that the fix set.
	Value string `json:"value"`
	// Record is what the fix needs to put the target back exactly, when the
	// words of Previous cannot say it. It is set only for a fix with a
	// Record function, and it holds the access rights of a folder, which
	// hold SIDs. No answer, log or error shows it.
	Record string `json:"record,omitempty"`
	// NotRestored is true when the old state is not known to be back: an
	// apply or an undo failed after it changed something. The undo then
	// restores from Record and skips the test of the current value, because
	// the value is not the one that the fix set. An apply does not replace a
	// marked entry. The mark goes only with the entry, when a restore
	// succeeds.
	NotRestored bool `json:"not_restored,omitempty"`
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
		return journalFile{}, fmt.Errorf("read the undo journal: %w", err)
	}
	return f, nil
}

// save writes the journal in one step. It makes the home folder and the state
// folder first, because the command line can apply a fix before the daemon
// ever ran. It uses EnsureState, not Ensure: a home that other accounts can
// open is the case that a fix makes private, and its journal must still be
// written before the change.
func (j journal) save(f journalFile) error {
	if err := j.layout.EnsureState(); err != nil {
		return fmt.Errorf("make the folders of the home directory: %w", err)
	}
	if f.Entries == nil {
		f.Entries = []journalEntry{}
	}
	// The journal holds the record of an access list, which holds SIDs. It is
	// a secret file, so only the owner can open it from the moment it exists.
	if err := store.WriteSecretJSON(j.path(), f); err != nil {
		return fmt.Errorf("write the undo journal: %w", err)
	}
	return nil
}

// find returns the entry of a fix.
func (j journal) find(fixID string) (journalEntry, bool, error) {
	f, err := j.load()
	if err != nil {
		return journalEntry{}, false, err
	}
	for _, e := range f.Entries {
		if e.Fix == fixID {
			return e, true, nil
		}
	}
	return journalEntry{}, false, nil
}

// applied returns the IDs of the fixes in the journal.
func (j journal) applied() (map[string]bool, error) {
	f, err := j.load()
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(f.Entries))
	for _, e := range f.Entries {
		out[e.Fix] = true
	}
	return out, nil
}

// record adds the entry of a fix. When the fix is in the journal already,
// the entry keeps the first previous value, so an undo goes back to the
// value before the first apply.
func (j journal) record(e journalEntry) error {
	f, err := j.load()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(f.Entries, func(old journalEntry) bool { return old.Fix == e.Fix }); i >= 0 {
		e.Previous = f.Entries[i].Previous
		f.Entries[i] = e
	} else {
		f.Entries = append(f.Entries, e)
	}
	return j.save(f)
}

// put replaces the entry of the fix e.Fix with e, exactly as given. It adds
// the entry when the journal holds none.
func (j journal) put(e journalEntry) error {
	f, err := j.load()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(f.Entries, func(old journalEntry) bool { return old.Fix == e.Fix }); i >= 0 {
		f.Entries[i] = e
	} else {
		f.Entries = append(f.Entries, e)
	}
	return j.save(f)
}

// remove drops the entry of a fix.
func (j journal) remove(fixID string) error {
	f, err := j.load()
	if err != nil {
		return err
	}
	f.Entries = slices.DeleteFunc(f.Entries, func(e journalEntry) bool { return e.Fix == fixID })
	return j.save(f)
}
