package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// linksAt makes count links in root, each named by name(i) and each to a
// file outside the model folder.
func linksAt(t *testing.T, root string, count int, name func(int) string) {
	t.Helper()
	outside := t.TempDir()
	target := filepath.Join(outside, "target.bin")
	writeFile(t, target, []byte("not read"))
	for i := range count {
		makeLink(t, target, filepath.Join(root, name(i)))
	}
}

// TestModelNotesBounds checks that the notes name at most apitypes.MaxUnlisted
// items, with the count of all of them, and that a long name keeps its
// extension within the limit.
func TestModelNotesBounds(t *testing.T) {
	root := t.TempDir()
	linksAt(t, root, 60, func(i int) string { return fmt.Sprintf("link-%02d.basalt", i) })
	notes := newModelNotes(modelNotesDeps{Library: restedLibrary([]string{root}, testLogger(&syncBuffer{}))})
	got, err := notes.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.UnlistedCount != 60 {
		t.Errorf("unlisted_count = %d, want 60", got.UnlistedCount)
	}
	if n := got.Counts[apitypes.UnlistedLink]; n != 60 {
		t.Errorf("counts of links = %d, want all 60 of them", n)
	}
	if len(got.Unlisted) != apitypes.MaxUnlisted {
		t.Errorf("named %d items, want %d", len(got.Unlisted), apitypes.MaxUnlisted)
	}
	for _, e := range got.Unlisted {
		if e.Folder != root || strings.Contains(e.Name, string(filepath.Separator)) {
			t.Errorf("entry %+v: want the folder and a name inside it", e)
		}
	}
}

// TestModelNotesLongNameKeepsItsExtension checks the bounds of a long name.
func TestModelNotesLongNameKeepsItsExtension(t *testing.T) {
	long := strings.Repeat("a", 230) + ".gguf"
	got := shortName(long)
	if n := utf8.RuneCountInString(got); n != maxNameChars {
		t.Errorf("long name has %d characters, want %d", n, maxNameChars)
	}
	if !strings.HasSuffix(got, ".gguf") || !strings.Contains(got, "…") {
		t.Errorf("long name = %q, want an ellipsis and the extension", got)
	}
	if got := shortName("short.gguf"); got != "short.gguf" {
		t.Errorf("short name = %q, want it unchanged", got)
	}
}

// TestModelNotesCleansANameForPeople checks that invalid UTF-8 encodes and that
// a control character becomes a blank.
func TestModelNotesCleansANameForPeople(t *testing.T) {
	got := shortName("bad\xffname\x07.gguf")
	if !utf8.ValidString(got) {
		t.Errorf("name %q is not valid UTF-8", got)
	}
	if strings.ContainsRune(got, '\x07') {
		t.Errorf("name %q keeps a control character", got)
	}
}

// TestModelNotesLeavesOutDownloads checks that a link in the folder of a
// download that has not ended is not named.
func TestModelNotesLeavesOutDownloads(t *testing.T) {
	root := t.TempDir()
	download := filepath.Join(root, "repo-a")
	if err := os.MkdirAll(download, 0o700); err != nil {
		t.Fatal(err)
	}
	linksAt(t, download, 1, func(int) string { return "part-01.basalt" })
	linksAt(t, root, 1, func(int) string { return "other.basalt" })
	notes := newModelNotes(modelNotesDeps{
		Library: restedLibrary([]string{root}, testLogger(&syncBuffer{})),
		Downloading: func(context.Context) ([]string, error) {
			return []string{download}, nil
		},
	})
	got, err := notes.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.UnlistedCount != 1 || len(got.Unlisted) != 1 || got.Unlisted[0].Name != "other.basalt" {
		t.Errorf("notes = %+v, want only other.basalt", got)
	}
}

// TestModelNotesNeverNull checks that the list of items is never null.
func TestModelNotesNeverNull(t *testing.T) {
	notes := newModelNotes(modelNotesDeps{Library: restedLibrary([]string{t.TempDir()}, testLogger(&syncBuffer{}))})
	got, err := notes.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Unlisted == nil || got.UnlistedCount != 0 {
		t.Errorf("notes = %+v, want an empty list that is not null", got)
	}
}

// TestReadModelNotesReadsTheSettings checks the command line's reader on the
// model folders of the settings.
func TestReadModelNotesReadsTheSettings(t *testing.T) {
	root := t.TempDir()
	linksAt(t, root, 2, func(i int) string { return fmt.Sprintf("link-%d.gguf", i) })
	read := ReadModelNotes(config.Models{Dir: root})
	got, err := read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.UnlistedCount != 2 {
		t.Errorf("unlisted_count = %d, want 2", got.UnlistedCount)
	}
}

// TestModelNotesNamesTheSlowFolders checks that the notes ask the check of the
// drive about the model folders that the library scans, and that they give
// the answer as it is. A nil answer becomes an empty list, never null.
func TestModelNotesNamesTheSlowFolders(t *testing.T) {
	root := t.TempDir()
	var asked []string
	slow := func(folders []string) ([]string, bool) {
		asked = slices.Clone(folders)
		return folders, true
	}
	notes := newModelNotes(modelNotesDeps{
		Library:     restedLibrary([]string{root}, testLogger(&syncBuffer{})),
		SlowFolders: slow,
	})
	got, err := notes.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{root}) {
		t.Errorf("the check got %q, want the model folder %q", asked, root)
	}
	if !slices.Equal(got.SlowFolders, []string{root}) {
		t.Errorf("slow_folders = %q, want %q", got.SlowFolders, root)
	}

	none := newModelNotes(modelNotesDeps{
		Library:     restedLibrary([]string{root}, testLogger(&syncBuffer{})),
		SlowFolders: func([]string) ([]string, bool) { return nil, true },
	})
	got, err = none.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.SlowFolders == nil || len(got.SlowFolders) != 0 {
		t.Errorf("slow_folders = %#v, want an empty list that is not null", got.SlowFolders)
	}
	if got.SlowUnknown {
		t.Error("SlowUnknown is set when the check knows the answer")
	}

	unknown := newModelNotes(modelNotesDeps{
		Library:     restedLibrary([]string{root}, testLogger(&syncBuffer{})),
		SlowFolders: func([]string) ([]string, bool) { return nil, false },
	})
	got, err = unknown.Notes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.SlowUnknown || got.SlowFolders == nil {
		t.Errorf("notes = %+v, want SlowUnknown with an empty list", got)
	}
}
