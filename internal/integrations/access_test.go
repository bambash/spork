package integrations

import (
	"bytes"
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
	"github.com/bambash/spork/internal/gateway"
)

// fakeRights keeps the access rights of the files in memory. The state of a
// file is one word, and its record is the word with the prefix fake:. A file
// without a state is open. restores holds the record of each restore that
// was asked for, in order, and contents the content that came with it.
//
// The fake models a write. A write changes the content of the file, and the
// file is then owner only, as WriteSecretFile leaves it. A test that changes
// the rights sets them with set, which keeps the content of that moment.
type fakeRights struct {
	state map[string]string
	// snaps holds the content of each file when its state was set or its
	// record was read, or after a restore.
	snaps map[string][]byte
	// commons maps "first+now" to the word of the rights that both give. A
	// pair that is not in it has no rights in common.
	commons map[string]string
	// noRights makes the record empty: a volume that keeps no rights.
	noRights   bool
	recordErr  error
	ownerErr   error
	restoreErr error
	// volumeErr makes the fact of the volume unknown.
	volumeErr error
	// looseCopies makes a new copy of the settings file not owner only, so
	// the proof of Apply fails.
	looseCopies bool
	restores    []string
	contents    [][]byte
}

// fakePrefix marks the records of fakeRights.
const fakePrefix = "fake:"

// fakeOwner is the word of a file that admits only its owner.
const fakeOwner = "owner"

func newFakeRights() *fakeRights {
	return &fakeRights{state: map[string]string{}, snaps: map[string][]byte{}, commons: map[string]string{}}
}

// fileBytes returns the content of path, or nil when it cannot be read.
func fileBytes(path string) []byte {
	b, _ := os.ReadFile(path)
	return b
}

// set sets the state of path and keeps the content that the file has now.
func (f *fakeRights) set(path, word string) {
	f.state[path] = word
	f.snaps[path] = fileBytes(path)
}

// observe returns the state of path. A write since the last observation made
// the file owner only, so the state becomes owner only. The content is kept for
// the next observation.
func (f *fakeRights) observe(path string) string {
	cur := fileBytes(path)
	if snap, ok := f.snaps[path]; ok && !bytes.Equal(cur, snap) {
		f.state[path] = fakeOwner
	}
	f.snaps[path] = cur
	return f.word(path)
}

// word returns the state of path: "open" for a file without a state.
func (f *fakeRights) word(path string) string {
	word, ok := f.state[path]
	if !ok {
		return "open"
	}
	return word
}

// rights returns the access rights that use the fake.
func (f *fakeRights) rights() accessRights {
	return accessRights{
		record: func(path string) (string, error) {
			if f.recordErr != nil {
				return "", f.recordErr
			}
			w := f.observe(path)
			if f.noRights {
				return "", nil
			}
			return fakePrefix + w, nil
		},
		volume: func(path string) (volumeRights, error) {
			switch {
			case f.volumeErr != nil:
				return rightsUnproven, f.volumeErr
			case f.noRights:
				return rightsAbsent, nil
			}
			return rightsKept, nil
		},
		ownerOnly: func(path string) (bool, error) {
			if f.ownerErr != nil {
				return false, f.ownerErr
			}
			if f.noRights {
				return false, nil
			}
			// Spork writes each copy owner only, so the fake gives a copy the
			// rights of a write, unless the test makes copies loose.
			if strings.Contains(filepath.Base(path), ".spork-backup-") {
				return !f.looseCopies, nil
			}
			return f.observe(path) == fakeOwner, nil
		},
		common: func(a, b string) (string, bool) {
			wa, okA := strings.CutPrefix(a, fakePrefix)
			wb, okB := strings.CutPrefix(b, fakePrefix)
			if !okA || !okB {
				return "", false
			}
			word, ok := f.commons[wa+"+"+wb]
			if !ok {
				return "", false
			}
			return fakePrefix + word, true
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
			f.set(path, word)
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

// TestSecondApplyChoosesTheRecord checks the record that a second apply keeps.
// It replaces TestSecondApplyKeepsTheFirstRecord. That test expected the first
// record in every case. The first record can be wider than the rights that the
// user gave the file since, so a second apply now keeps the record that
// undoRecord gives for the rights that the file has before it.
func TestSecondApplyChoosesTheRecord(t *testing.T) {
	cases := []struct {
		name      string
		older     bool // the first entry has no record, as an older build wrote it
		now       string
		commons   map[string]string
		recordErr bool
		want      string
	}{
		{name: "owner only as Spork left it", now: fakeOwner, want: fakePrefix + "open"},
		{name: "the same rights", now: "open", want: fakePrefix + "open"},
		{name: "other rights with common rights", now: "other",
			commons: map[string]string{"open+other": "mixed"}, want: fakePrefix + "mixed"},
		{name: "other rights without common rights", now: "other", want: ownerOnlyRecord},
		// The file looks owner only, so a missing "cannot be read" check would
		// give the first record and fail this row.
		{name: "rights that cannot be read", now: fakeOwner, recordErr: true, want: ownerOnlyRecord},
		{name: "an older entry without a record", older: true, now: "other", want: fakePrefix + "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t)
			e.install(t)
			writeFile(t, e.settingsPath(), sampleSettings)
			e.previewAndApply(t)
			if c.older {
				entry, _, err := e.svc.journal.find("claude-code")
				if err != nil {
					t.Fatal(err)
				}
				entry.Access = ""
				if err := e.svc.journal.put(entry); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, e.settingsPath(), sampleApplied+"\n")
			f.set(e.settingsPath(), c.now)
			f.commons = c.commons
			if c.recordErr {
				f.recordErr = errors.New("the rights cannot be read")
			}
			e.previewAndApply(t)
			entry, _, err := e.svc.journal.find("claude-code")
			if err != nil {
				t.Fatal(err)
			}
			if entry.Access != c.want {
				t.Errorf("the second apply kept the wrong record, want the one of the case")
			}
		})
	}
}

// TestUndoGivesNoMoreThanTheFileHas checks what Undo gives back after one
// apply. The file has rights that differ from the first record. Undo gives
// the rights that both have. When they have none, the file stays owner only,
// with a note. An owner only file gets the first record back. When the rights
// cannot be read, or the volume keeps none, Undo gives no rights and says that
// Spork cannot say who can open the file.
func TestUndoGivesNoMoreThanTheFileHas(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		now        string
		commons    map[string]string
		unreadable bool
		noRights   bool
		ownerErr   bool
		want       string // the record that Undo restores; "" for none
		note       string
	}{
		{name: "owner only as Spork left it", now: fakeOwner, want: fakePrefix + "open"},
		{name: "rights in common", now: "other",
			commons: map[string]string{"open+other": "mixed"}, want: fakePrefix + "mixed"},
		{name: "no rights in common", now: "other", note: rightsClosed},
		// The file looks owner only, so a missing "cannot be read" check would
		// give the first record and fail this row.
		{name: "rights that cannot be read", now: fakeOwner, unreadable: true, note: rightsNotKnown},
		{name: "the volume keeps no rights", now: "other", noRights: true, note: rightsNotKnown},
		// The rights of the file cannot be compared, so a missing check of the
		// error would give the first record and fail this row. Nothing proves
		// the claim of owner only here.
		{name: "owner only cannot be checked", now: "other", ownerErr: true, note: rightsNotKnown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t)
			e.install(t)
			writeFile(t, e.settingsPath(), sampleSettings)
			e.previewAndApply(t)
			f.set(e.settingsPath(), c.now)
			f.commons = c.commons
			if c.unreadable {
				f.recordErr = errors.New("the rights cannot be read")
			}
			f.noRights = c.noRights
			if c.ownerErr {
				f.ownerErr = errors.New("the rights cannot be compared")
			}
			res, err := e.svc.Undo(ctx, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				if len(f.restores) != 0 {
					t.Errorf("undo restored the rights %d times, want none", len(f.restores))
				}
			} else if len(f.restores) != 1 || f.restores[0] != c.want {
				t.Errorf("undo restored %d records, want the one of the rule", len(f.restores))
			}
			if c.note != "" && countNotes(res.Notes, c.note) != 1 {
				t.Errorf("undo gave the note %d times, want 1", countNotes(res.Notes, c.note))
			}
		})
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
	f.set(e.settingsPath(), "closed")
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
		// The fake sees the write of Apply as a change: the file is owner
		// only after it, so the note can be proven.
		f.set(path, "open")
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

// TestUndoAfterASecondApplyKeepsOwnerOnly checks the copy of a second apply. The
// user edits the file and keeps the gateway key, so the copy holds the key of
// the first apply. Undo puts that copy back, so the file stays owner only with
// the note, whatever the first record says.
func TestUndoAfterASecondApplyKeepsOwnerOnly(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")
	f.set(e.settingsPath(), fakeOwner)
	e.previewAndApply(t)
	restores := len(f.restores)
	res, err := e.svc.Undo(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != restores {
		t.Errorf("undo restored the rights %d times, want none for a copy with a key", len(f.restores)-restores)
	}
	if n := countNotes(res.Notes, rightsClosed); n != 1 {
		t.Errorf("rights-closed notes = %d, want 1", n)
	}
	if got := readFile(t, e.settingsPath()); got != sampleApplied+"\n" {
		t.Error("undo did not put back the copy of the second apply")
	}
}

// TestUndoOfAnOlderEntryWithTheKeyFieldStaysOwnerOnly checks an entry without a
// record, as an older build may have written it, over a copy that holds the
// key field. The check reads the copy, whichever build wrote the entry, so the
// file stays owner only.
func TestUndoOfAnOlderEntryWithTheKeyFieldStaysOwnerOnly(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")
	f.set(e.settingsPath(), fakeOwner)
	e.previewAndApply(t)
	entry, _, err := e.svc.journal.find("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	entry.Access = ""
	if err := e.svc.journal.put(entry); err != nil {
		t.Fatal(err)
	}
	restores := len(f.restores)
	res, err := e.svc.Undo(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != restores {
		t.Errorf("undo restored the rights %d times, want none", len(f.restores)-restores)
	}
	if n := countNotes(res.Notes, rightsClosed); n != 1 {
		t.Errorf("rights-closed notes = %d, want 1", n)
	}
}

// TestRightsAfterAKeyRemovedAndSet is the sequence of the first acceptance box,
// with the fake: the first record is open, which stands for 0644. The user
// removes the key, sets the rights to "other", which stands for 0640 with the
// same group, and applies again. Undo gives the rights both have: "mixed",
// which stands for 0640. The real modes are in TestRightsAfterAKeyRemovedOnLinux.
func TestRightsAfterAKeyRemovedAndSet(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleSettings+"\n")
	f.set(e.settingsPath(), "other")
	f.commons = map[string]string{"open+other": "mixed"}
	e.previewAndApply(t)
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) == 0 || f.restores[len(f.restores)-1] != fakePrefix+"mixed" {
		t.Errorf("undo did not give the rights that both have")
	}
}

// TestUndoAfterASecondApplyWithoutTheKey checks a second apply over a file in
// which the user removed the key. The copy holds no key, so Undo gives what
// undoRecord gives: the first record, with no note.
func TestUndoAfterASecondApplyWithoutTheKey(t *testing.T) {
	ctx := context.Background()
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleSettings+"\n")
	f.set(e.settingsPath(), fakeOwner)
	e.previewAndApply(t)
	restores := len(f.restores)
	res, err := e.svc.Undo(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != restores+1 || f.restores[len(f.restores)-1] != fakePrefix+"open" {
		t.Errorf("undo restored %d records, want the first record", len(f.restores)-restores)
	}
	if n := countNotes(res.Notes, rightsClosed); n != 0 {
		t.Errorf("rights-closed notes = %d, want none", n)
	}
}

// TestHoldsKeyReadsTheKeyField checks the content check that Undo uses. A file
// with the key field holds a key. A file without it holds none, and a file
// that cannot be read is taken to hold one.
func TestHoldsKeyReadsTheKeyField(t *testing.T) {
	tool := toolByID(t, "claude-code")
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"the key field", sampleApplied, true},
		{"no key field", sampleSettings, false},
		{"unreadable", "{not json", true},
		// A value that the person had in the key field closes the rights too:
		// the check cannot tell it from a key, and closing is the safe side.
		{"an empty value in the key field", `{"env": {"ANTHROPIC_AUTH_TOKEN": ""}}`, true},
		{"null in the key field", `{"env": {"ANTHROPIC_AUTH_TOKEN": null}}`, true},
		{"a reference in the key field", `{"env": {"ANTHROPIC_AUTH_TOKEN": "${VAR}"}}`, true},
		{"a gateway key in another field", `{"theme": "` + gateway.KeyPrefix + `abc"}`, true},
		{"a file with no key field and no prefix", `{"env": {"EXAMPLE_TIMEOUT_MS": "60000"}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := holdsKey(tool, []byte(tt.content)); got != tt.want {
				t.Errorf("holdsKey = %v, want %v", got, tt.want)
			}
		})
	}
	if holdsKey(toolByID(t, "pi"), []byte(sampleApplied)) {
		t.Error("a tool without a key in its file holds a key")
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
	f.set(e.settingsPath(), "closed")
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if len(f.restores) != 1 || f.restores[0] != fakePrefix+"closed" {
		t.Errorf("undo restored %d records, want the current one", len(f.restores))
	}
}
