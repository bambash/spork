package models

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
