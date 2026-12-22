package integrations

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeRights keeps the access rights of the files in memory. The state of a
// file is one word, and its record is the word with the prefix fake:. A file
// without a state is open. restores holds the record of each restore that
// was asked for, in order, and contents the content that came with it.
type fakeRights struct {
	state      map[string]string
	recordErr  error
	restoreErr error
	restores   []string
	contents   [][]byte
}

// fakePrefix marks the records of fakeRights.
const fakePrefix = "fake:"

func newFakeRights() *fakeRights {
	return &fakeRights{state: map[string]string{}}
}

// rights returns the access rights that use the fake.
func (f *fakeRights) rights() accessRights {
	return accessRights{
		record: func(path string) (string, error) {
			if f.recordErr != nil {
				return "", f.recordErr
			}
			word, ok := f.state[path]
			if !ok {
				word = "open"
			}
			return fakePrefix + word, nil
		},
		restore: func(path, record string, content []byte) error {
			f.restores = append(f.restores, record)
			f.contents = append(f.contents, content)
			if f.restoreErr != nil {
				return f.restoreErr
			}
			word, ok := strings.CutPrefix(record, fakePrefix)
			if !ok {
				return errUnknownRecord
			}
			f.state[path] = word
			return nil
		},
	}
}

// rightsEnv builds the test service with the access rights in memory.
func rightsEnv(t *testing.T, mutate ...func(*Deps)) (*testEnv, *fakeRights) {
	t.Helper()
	e := newTestEnv(t, mutate...)
	f := newFakeRights()
	e.svc.rights = f.rights()
	return e, f
}

// pinnedTool sets the program of a tool that reads its key from the
// environment, so that its detection finds it.
func pinnedTool(tool Tool) func(*Deps) {
	return func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
	}
}

// plantLeftovers writes two temporary files of Spork beside path, an hour
// old, and returns their paths.
func plantLeftovers(t *testing.T, path string) []string {
	t.Helper()
	base := filepath.Base(path)
	names := []string{base + ".spork-123.tmp", base + ".spork-backup-20260101T000000Z.spork-77.tmp"}
	old := time.Now().Add(-time.Hour)
	var out []string
	for _, name := range names {
		p := filepath.Join(filepath.Dir(path), name)
		writeFile(t, p, "leftover")
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// countPresent returns how many of the paths still exist.
func countPresent(t *testing.T, paths []string) int {
	t.Helper()
	n := 0
	for _, p := range paths {
		_, err := os.Stat(p)
		switch {
		case err == nil:
			n++
		case errors.Is(err, fs.ErrNotExist):
		default:
			t.Fatal(err)
		}
	}
	return n
}

// TestApplyAndUndoRemoveLeftovers checks that Apply and Undo remove the
// temporary files of Spork in the folder of the settings file. A created file
// is checked too: its folder goes with the file at Undo.
func TestApplyAndUndoRemoveLeftovers(t *testing.T) {
	ctx := context.Background()
	t.Run("an existing file", func(t *testing.T) {
		e, _ := rightsEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		left := plantLeftovers(t, e.settingsPath())
		p, err := e.svc.Preview(ctx, "claude-code")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err != nil {
			t.Fatal(err)
		}
		if n := countPresent(t, left); n != 0 {
			t.Errorf("apply left %d leftover files", n)
		}
		left = plantLeftovers(t, e.settingsPath())
		if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
			t.Fatal(err)
		}
		if n := countPresent(t, left); n != 0 {
			t.Errorf("undo left %d leftover files", n)
		}
	})
	t.Run("a created file", func(t *testing.T) {
		tool := toolByID(t, "pi")
		e, _ := rightsEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Apply(ctx, "pi", p.Token); err != nil {
			t.Fatal(err)
		}
		left := plantLeftovers(t, path)
		if _, err := e.svc.Undo(ctx, "pi"); err != nil {
			t.Fatal(err)
		}
		if n := countPresent(t, left); n != 0 {
			t.Errorf("undo left %d leftover files", n)
		}
		if _, err := os.Stat(filepath.Join(e.home, tool.Dir[0])); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("undo left the folder %s: %v", tool.Dir[0], err)
		}
	})
}

// TestLeftoverCleanupTouchesNoOtherFile checks that the cleanup removes only
// the files with the exact temporary name of Spork. Every other entry of the
// folder stays with its content.
func TestLeftoverCleanupTouchesNoOtherFile(t *testing.T) {
	ctx := context.Background()
	e, _ := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	dir := filepath.Dir(e.settingsPath())
	old := time.Now().Add(-time.Hour)
	keep := map[string]string{
		"settings.json.tmp":                               "keep",
		"settings.json.spork-x.tmp":                       "keep",
		"history.jsonl":                                   "keep",
		"settings.json.spork-backup-20250101T000000Z":     "keep",
		filepath.Join("sub", "settings.json.spork-5.tmp"): "keep",
	}
	for name, content := range keep {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, p, content)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	folder := filepath.Join(dir, "settings.json.spork-9.tmp")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(folder, old, old); err != nil {
		t.Fatal(err)
	}

	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err != nil {
		t.Fatal(err)
	}
	for name, content := range keep {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("a file that is not a leftover was removed (%d bytes expected)", len(content))
			continue
		}
		if string(got) != content {
			t.Errorf("a file that is not a leftover changed")
		}
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		t.Error("the folder with a leftover name was removed")
	}
}

// TestRefusedWriteRemovesNothing checks that a refused apply and a refused
// undo remove no leftover, and that a preview removes none.
func TestRefusedWriteRemovesNothing(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)

	left := plantLeftovers(t, e.settingsPath())
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if n := countPresent(t, left); n != len(left) {
		t.Errorf("the preview removed %d leftover files", len(left)-n)
	}
	if _, err := e.svc.Apply(ctx, "claude-code", "not-the-token"); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("apply with a wrong token: %v", err)
	}
	writeFile(t, e.settingsPath(), sampleSettings+"\n")
	if _, err := e.svc.Apply(ctx, "claude-code", p.Token); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("apply of a changed file: %v", err)
	}
	if n := countPresent(t, left); n != len(left) {
		t.Errorf("a refused apply removed %d leftover files", len(left)-n)
	}
	if len(f.restores) != 0 {
		t.Errorf("a refused apply restored the access rights %d times", len(f.restores))
	}

	writeFile(t, e.settingsPath(), sampleSettings)
	p, err = e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err != nil {
		t.Fatal(err)
	}
	left = plantLeftovers(t, e.settingsPath())
	writeFile(t, e.settingsPath(), "changed by the user\n")
	if _, err := e.svc.Undo(ctx, "claude-code"); codeOf(err) != apitypes.CodeIntegrationFileChanged {
		t.Fatalf("undo of a changed file: %v", err)
	}
	if n := countPresent(t, left); n != len(left) {
		t.Errorf("a refused undo removed %d leftover files", len(left)-n)
	}
}

// TestKeyInFileIsOwnerOnlyUntilUndo checks that a tool with a key keeps its
// access rights until Undo: apply restores nothing, the journal holds the
// record, and undo puts exactly that record back.
func TestKeyInFileIsOwnerOnlyUntilUndo(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	if len(f.restores) != 0 {
		t.Errorf("apply restored the access rights %d times, want none", len(f.restores))
	}
	entry, _, err := e.svc.journal.find("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Access != fakePrefix+"open" {
		t.Errorf("the journal holds no record of the access rights")
	}
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != 1 || f.restores[0] != entry.Access {
		t.Errorf("undo restored %d records, want the one of the journal", len(f.restores))
	}
	if f.state[e.settingsPath()] != "open" {
		t.Errorf("undo did not put the access rights back")
	}
}

// TestToolWithoutKeyKeepsTheAccessRights checks that a tool without a key
// gets its access rights back after apply and after undo. Its journal entry
// holds no record.
func TestToolWithoutKeyKeepsTheAccessRights(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "pi")
	e, f := rightsEnv(t, pinnedTool(tool))
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, piSample)
	p, err := e.svc.Preview(ctx, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "pi", p.Token); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != 1 {
		t.Errorf("apply restored the access rights %d times, want 1", len(f.restores))
	}
	entry, _, err := e.svc.journal.find("pi")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Access != "" {
		t.Errorf("the journal of a tool without a key holds a record")
	}
	if _, err := e.svc.Undo(ctx, "pi"); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != 2 {
		t.Errorf("undo restored the access rights %d times in all, want 2", len(f.restores))
	}
}

// TestSecondApplyKeepsTheFirstRecord checks that a second apply keeps the
// record of the first one, not the rights that the user gave the file since.
func TestSecondApplyKeepsTheFirstRecord(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")
	f.state[e.settingsPath()] = "closed"

	e.previewAndApply(t)
	entry, _, err := e.svc.journal.find("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Access != fakePrefix+"open" {
		t.Errorf("the second apply replaced the first record")
	}
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if f.state[e.settingsPath()] != "open" {
		t.Errorf("undo did not put back the first record")
	}
}

// TestFailedApplyPutsTheAccessRightsBack drives Apply into a failure after its
// write: the journal can be read, but its save fails. The old content and the
// old rights must come back. The platform hook blockJournalSave makes the save
// fail: a read-only state folder on Linux, an open journal file on Windows.
func TestFailedApplyPutsTheAccessRightsBack(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	if err := e.svc.journal.save(journalFile{}); err != nil {
		t.Fatal(err)
	}
	f.state[e.settingsPath()] = "closed"
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	blockJournalSave(t, e.svc.journal)
	if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err == nil {
		t.Fatal("apply succeeded with a journal that cannot be saved")
	}
	if len(f.restores) != 1 || f.restores[0] != fakePrefix+"closed" {
		t.Errorf("the failed apply restored the access rights %d times, want 1 with the rights it read", len(f.restores))
	}
	if f.state[e.settingsPath()] != "closed" {
		t.Error("the failed apply did not put the access rights back")
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Error("the failed apply did not put the content back")
	}
	if len(e.keys.live) != 0 {
		t.Error("the failed apply left its key live")
	}
}

// TestBrokenJournalChangesNothing checks that a broken journal fails the
// apply and leaves the file as it was. Where the failure falls, before or
// after the write, depends on the platform, so the rights are not counted.
func TestBrokenJournalChangesNothing(t *testing.T) {
	ctx := context.Background()
	e, _ := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.spork, "state"), "not a folder")
	if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err == nil {
		t.Fatal("apply succeeded with a broken journal")
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Error("a failed apply changed the file")
	}
}

// TestLostAccessRightsGiveANote checks that a rights failure gives one note
// and no error, and that the log holds no record of the rights.
func TestLostAccessRightsGiveANote(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "pi")

	t.Run("the rights cannot be read", func(t *testing.T) {
		e, f := rightsEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, piSample)
		f.recordErr = errors.New("the rights cannot be read")
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.svc.Apply(ctx, "pi", p.Token)
		if err != nil {
			t.Fatalf("apply failed: %v", err)
		}
		if n := countNotes(res.Notes, rightsLost); n != 1 {
			t.Errorf("rights notes = %d, want 1", n)
		}
	})

	t.Run("the rights cannot be put back", func(t *testing.T) {
		e, f := rightsEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, piSample)
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		f.restoreErr = errors.New("the rights cannot be set")
		res, err := e.svc.Apply(ctx, "pi", p.Token)
		if err != nil {
			t.Fatalf("apply failed: %v", err)
		}
		if n := countNotes(res.Notes, rightsLost); n != 1 {
			t.Errorf("rights notes = %d, want 1", n)
		}
		if strings.Contains(e.logs.String(), fakePrefix) {
			t.Error("the log holds a record of the access rights")
		}
	})

	t.Run("the rights are not known", func(t *testing.T) {
		e, f := rightsEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, piSample)
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		f.restoreErr = fmt.Errorf("%w: the file was replaced", errRightsNotKnown)
		res, err := e.svc.Apply(ctx, "pi", p.Token)
		if err != nil {
			t.Fatalf("apply failed: %v", err)
		}
		if n := countNotes(res.Notes, rightsNotKnown); n != 1 {
			t.Errorf("rights-not-known notes = %d, want 1", n)
		}
		if n := countNotes(res.Notes, rightsLost); n != 0 {
			t.Errorf("a rights-not-known answer gave the lost note %d times", n)
		}
	})
}

// TestRestoreGetsTheWrittenContent checks that the restore of a write gets
// the content that the write made. After apply that is the file as it is
// then, and after undo it is the file from before the apply.
func TestRestoreGetsTheWrittenContent(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "pi")
	e, f := rightsEnv(t, pinnedTool(tool))
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, piSample)
	p, err := e.svc.Preview(ctx, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "pi", p.Token); err != nil {
		t.Fatal(err)
	}
	if len(f.contents) != 1 || string(f.contents[0]) != readFile(t, path) {
		t.Error("apply gave the restore other content than the file holds")
	}
	if _, err := e.svc.Undo(ctx, "pi"); err != nil {
		t.Fatal(err)
	}
	if len(f.contents) != 2 || string(f.contents[1]) != readFile(t, path) {
		t.Error("undo gave the restore other content than the file holds")
	}
}

// TestRestoreRefusesAReplacedFile checks that the rights are set only on the
// file that was written. A path that now leads to another file, through a
// link or a hard link, or to nothing, changes no rights. The answer is
// errRightsNotKnown, and the rights of the other file stay as they are.
func TestRestoreRefusesAReplacedFile(t *testing.T) {
	skipWithoutAccessLists(t)
	const written = "{\"written\": true}\n"
	dir := t.TempDir()
	other := filepath.Join(dir, "other.json")
	path := filepath.Join(dir, "settings.json")
	rights := systemRights()

	// The record comes from a file that holds the written content, so a
	// restore that reached the other file would change its rights.
	source := filepath.Join(dir, "source.json")
	writeFile(t, source, written)
	if err := os.Chmod(source, 0o640); err != nil {
		t.Fatal(err)
	}
	record, err := rights.record(source)
	if err != nil {
		t.Fatal(err)
	}

	// The other file holds other content, except in the symbolic link case:
	// there the target holds the written content, so only the no-follow open
	// and the check of the name refuse the restore.
	cases := []struct {
		name      string
		otherText string
		plant     func(t *testing.T)
	}{
		{"another plain file with other content", "another file\n", func(t *testing.T) {
			writeFile(t, path, "a file that Spork did not write\n")
		}},
		{"a hard link to another file", "another file\n", func(t *testing.T) {
			if err := os.Link(other, path); err != nil {
				t.Skipf("the account cannot make a hard link here: %v", err)
			}
		}},
		{"a symbolic link to a file with the written content", written, func(t *testing.T) {
			if err := os.Symlink(other, path); err != nil {
				t.Skipf("the account cannot make a symbolic link here: %v", err)
			}
		}},
		{"nothing", "another file\n", func(t *testing.T) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(path)
			writeFile(t, other, c.otherText)
			makeOtherRights(t, other)
			before, err := rights.record(other)
			if err != nil {
				t.Fatal(err)
			}
			c.plant(t)
			if err := rights.restore(path, record, []byte(written)); !errors.Is(err, errRightsNotKnown) {
				t.Errorf("restore gave %v, want errRightsNotKnown", err)
			}
			after, err := rights.record(other)
			if err != nil {
				t.Fatal(err)
			}
			if after != before {
				t.Error("the rights of the other file changed")
			}
		})
	}
}

// countNotes counts the notes that equal text.
func countNotes(notes []string, text string) int {
	n := 0
	for _, note := range notes {
		if note == text {
			n++
		}
	}
	return n
}

// TestUndoOfAnOlderEntryKeepsTheCurrentRights checks an entry with a key and
// without a record, as an older version wrote it. Undo keeps the rights that
// the file has now.
func TestUndoOfAnOlderEntryKeepsTheCurrentRights(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	entry, _, err := e.svc.journal.find("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	entry.Access = ""
	if err := e.svc.journal.put(entry); err != nil {
		t.Fatal(err)
	}
	f.state[e.settingsPath()] = "closed"
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != 1 || f.restores[0] != fakePrefix+"closed" {
		t.Errorf("undo restored %d records, want the current one", len(f.restores))
	}
}
