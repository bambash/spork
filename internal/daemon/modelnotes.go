package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/machine"
)

const (
	// maxNameChars is the most characters that a name of an unlisted item has.
	maxNameChars = 200
	// nameHeadChars and nameTailChars are the characters that a long name keeps
	// at its start and at its end. The tail keeps the extension.
	nameHeadChars = 120
	nameTailChars = 79
)

// modelNotesDeps are the parts that the notes of the model folders read.
type modelNotesDeps struct {
	Library *modelLibrary
	// Downloading gives the folders of the downloads that have not ended. Nil
	// means none.
	Downloading func(ctx context.Context) ([]string, error)
	// SlowFolders gives the model folders that are on a Windows drive under
	// WSL2, and false when it cannot tell. Nil means machine.WindowsDriveFolders.
	SlowFolders func(folders []string) ([]string, bool)
}

// modelNotes answers what the model list leaves out (D1575).
type modelNotes struct {
	deps modelNotesDeps
}

// newModelNotes returns the notes over the library and the downloads.
func newModelNotes(deps modelNotesDeps) *modelNotes {
	if deps.SlowFolders == nil {
		deps.SlowFolders = machine.WindowsDriveFolders
	}
	return &modelNotes{deps: deps}
}

// ReadModelNotes returns a function that reads the notes of the model folders
// of the settings. The command line uses it for the doctor. It has no list of
// downloads, and its log is discarded.
func ReadModelNotes(m config.Models) func(context.Context) (apitypes.LibraryNotes, error) {
	lib := newModelLibrary(modelFolders(m), slog.New(slog.DiscardHandler))
	return newModelNotes(modelNotesDeps{Library: lib}).Notes
}

// Notes returns the items of the model folders that the list leaves out. A
// part of a download that has not ended is left out: the page shows the
// download as a row. Names are relative to their model folder. At most
// apitypes.MaxUnlisted items are named, with the count of all of them. It also
// names the model folders that are on a Windows drive under WSL2 (D1575-3).
func (n *modelNotes) Notes(ctx context.Context) (apitypes.LibraryNotes, error) {
	items, dirs, err := n.deps.Library.Unlisted(ctx)
	if err != nil {
		return apitypes.LibraryNotes{}, fmt.Errorf("read the items of the model folders that are not listed: %w", err)
	}
	var downloading []string
	if n.deps.Downloading != nil {
		downloading, err = n.deps.Downloading(ctx)
		if err != nil {
			return apitypes.LibraryNotes{}, fmt.Errorf("list the downloads for the model folders: %w", err)
		}
	}
	entries := []apitypes.UnlistedEntry{}
	counts := map[apitypes.UnlistedReason]int{}
	for _, it := range items {
		if inAny(it.path, downloading) {
			continue
		}
		i := folderIndex(it.path, dirs)
		if i < 0 {
			continue
		}
		rel, err := filepath.Rel(dirs[i], it.path)
		if err != nil {
			continue
		}
		counts[it.reason]++
		entries = append(entries, apitypes.UnlistedEntry{
			Folder: dirs[i],
			Name:   shortName(filepath.ToSlash(rel)),
			Reason: it.reason,
		})
	}
	// A nil list means that the mount table cannot be read: the route then
	// writes an empty list, and the check says that it cannot tell.
	slow, known := n.deps.SlowFolders(dirs)
	if known && slow == nil {
		slow = []string{}
	}
	out := apitypes.LibraryNotes{UnlistedCount: len(entries), Counts: counts, SlowFolders: slow}
	if len(entries) > apitypes.MaxUnlisted {
		entries = entries[:apitypes.MaxUnlisted]
	}
	out.Unlisted = entries
	return out, nil
}

// inAny reports whether path lies in one of the folders, or is one of them.
func inAny(path string, folders []string) bool {
	key := pathKey(path)
	for _, dir := range folders {
		d := pathKey(filepath.Clean(dir))
		if key == d || strings.HasPrefix(key, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// shortName returns a name for people: invalid UTF-8 is replaced, control and
// format characters become blanks, and a name longer than maxNameChars keeps
// its start and its end, with an ellipsis between them.
func shortName(name string) string {
	name = strings.ToValidUTF8(name, "?")
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, name)
	rs := []rune(name)
	if len(rs) <= maxNameChars {
		return name
	}
	return string(rs[:nameHeadChars]) + "…" + string(rs[len(rs)-nameTailChars:])
}
