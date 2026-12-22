package models

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/store"
)

// useClock is a clock that a test moves.
type useClock struct{ at time.Time }

func (c *useClock) now() time.Time { return c.at }

var useBase = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func TestUseLogKeepsTheLatestUse(t *testing.T) {
	clock := &useClock{at: useBase}
	u := OpenUseLog(filepath.Join(t.TempDir(), "model-use.json"), clock.now, nil)
	if err := u.Note("gguf-tern-9b-0a1b2c3d", useBase.Add(2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if err := u.Note("gguf-tern-9b-0a1b2c3d", useBase.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	if got := u.Last()["gguf-tern-9b-0a1b2c3d"]; !got.Equal(useBase.Add(2 * time.Hour)) {
		t.Errorf("last use = %v, want the later one", got)
	}
}

func TestUseLogReadsItsFileAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-use.json")
	clock := &useClock{at: useBase}
	if err := OpenUseLog(path, clock.now, nil).Note("gguf-tern-9b-0a1b2c3d", useBase, false); err != nil {
		t.Fatal(err)
	}
	if got := OpenUseLog(path, clock.now, nil).Last()["gguf-tern-9b-0a1b2c3d"]; !got.Equal(useBase) {
		t.Errorf("last use after a new open = %v, want %v", got, useBase)
	}
}

func TestUseLogWritesAKnownModelOnceAMinute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-use.json")
	clock := &useClock{at: useBase}
	u := OpenUseLog(path, clock.now, nil)
	const id = "gguf-tern-9b-0a1b2c3d"
	if err := u.Note(id, useBase, false); err != nil {
		t.Fatal(err)
	}
	if err := u.Note(id, useBase.Add(time.Second), false); err != nil {
		t.Fatal(err)
	}
	if got := OpenUseLog(path, clock.now, nil).Last()[id]; !got.Equal(useBase) {
		t.Errorf("file = %v, want the first use only", got)
	}
	clock.at = useBase.Add(time.Minute)
	if err := u.Note(id, useBase.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if got := OpenUseLog(path, clock.now, nil).Last()[id]; !got.Equal(useBase.Add(time.Minute)) {
		t.Errorf("file after a minute = %v, want the new use", got)
	}
	if err := u.Note(id, useBase.Add(time.Minute+time.Second), false); err != nil {
		t.Fatal(err)
	}
	if err := u.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := OpenUseLog(path, clock.now, nil).Last()[id]; !got.Equal(useBase.Add(time.Minute + time.Second)) {
		t.Errorf("file after Flush = %v, want the last use", got)
	}
}

func TestUseLogKeepsTheNewestEntries(t *testing.T) {
	clock := &useClock{at: useBase}
	u := OpenUseLog(filepath.Join(t.TempDir(), "model-use.json"), clock.now, nil)
	u.limit = 2
	for i, id := range []string{"gguf-a-00000001", "gguf-b-00000002", "gguf-c-00000003"} {
		if err := u.Note(id, useBase.Add(time.Duration(i)*time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	got := u.Last()
	if len(got) != 2 || !got["gguf-b-00000002"].Equal(useBase.Add(time.Hour)) || !got["gguf-c-00000003"].Equal(useBase.Add(2*time.Hour)) {
		t.Errorf("record = %v, want the two newest uses", got)
	}
}

func TestUseLogStartsEmptyAfterABrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-use.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	clock := &useClock{at: useBase}
	u := OpenUseLog(path, clock.now, nil)
	if len(u.Last()) != 0 {
		t.Fatalf("record = %v, want an empty record", u.Last())
	}
	if err := u.Note("gguf-tern-9b-0a1b2c3d", useBase, false); err != nil {
		t.Fatal(err)
	}
	if got := OpenUseLog(path, clock.now, nil).Last(); len(got) != 1 {
		t.Errorf("record after a write = %v, want one use", got)
	}
}

// TestUseLogKeepsAFileItCannotRead proves that a record which cannot be read is
// not written, that the uses of the run wait in memory, and that they join the
// file when a read succeeds.
func TestUseLogKeepsAFileItCannotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-use.json")
	clock := &useClock{at: useBase}
	const first, second = "gguf-tern-9b-0a1b2c3d", "gguf-other-4e5f6a7b"
	// The file holds a later use of the first model than the run will note.
	if err := OpenUseLog(path, clock.now, nil).Note(first, useBase.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	held := true
	read := func(p string) ([]byte, error) {
		if held {
			return nil, &fs.PathError{Op: "open", Path: p, Err: errors.New("held by another program")}
		}
		return os.ReadFile(p)
	}
	u := openUseLogWith(store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, Now: clock.now, ReadFile: read}), clock.now, nil)
	if err := u.Note(second, useBase.Add(time.Hour), true); err != nil {
		t.Fatalf("Note while the record is not read: %v", err)
	}
	// An older use of the first model than the file's: the file's later time wins.
	if err := u.Note(first, useBase, false); err != nil {
		t.Fatalf("Note of an older use while the record is not read: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, before) {
		t.Error("the record changed while it could not be read")
	}

	held = false
	clock.at = useBase.Add(2 * time.Second)
	if err := u.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := u.Last(); len(got) != 2 || !got[first].Equal(useBase.Add(time.Hour)) || !got[second].Equal(useBase.Add(time.Hour)) {
		t.Fatalf("after the read, the uses = %v, want both models", got)
	}
	if got := OpenUseLog(path, clock.now, nil).Last(); len(got) != 2 {
		t.Errorf("the file holds %d models after the read, want 2", len(got))
	}
}
