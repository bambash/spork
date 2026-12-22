package gateway

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/store"
)

// TestTheLastUsesAreKeptWhileTheyCannotBeRead proves three things about the
// last-use file of the keys. A use made while the file cannot be read stays in
// memory and does not touch the file. When the file reads, its uses join the
// memory: a key that the file holds only is added, and a key that the file holds
// later than memory keeps the file's time. The read is a function that fails
// while held is true, and the write would succeed.
func TestTheLastUsesAreKeptWhileTheyCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	clock := func() time.Time { return now }
	t0 := now
	k := NewKeys(KeysOptions{Dir: dir, Now: clock, Logger: slog.New(slog.DiscardHandler)})
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := k.Create("second", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check at t0 = %v, %v", verdict, err)
	}
	path := filepath.Join(dir, usedFileName)

	held := true
	read := func(p string) ([]byte, error) {
		if held {
			return nil, errors.New("held by another program")
		}
		return os.ReadFile(p)
	}
	k.usedFile = store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, Now: clock, ReadFile: read})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(61 * time.Second)
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("the last-use file changed while it could not be read: %s", after)
	}

	// The file now holds the first key later than memory has it, and a second
	// key that memory does not have. Only the join can bring both.
	later := t0.Add(120 * time.Second)
	fromFile := t0.Add(10 * time.Second)
	data, err := json.Marshal(map[string]time.Time{first.ID: later, second.ID: fromFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	held = false
	now = now.Add(2 * time.Second)

	k.mu.Lock()
	k.loadUsed()
	got := map[string]time.Time{first.ID: k.used[first.ID], second.ID: k.used[second.ID]}
	k.mu.Unlock()
	if !got[first.ID].Equal(later) {
		t.Errorf("the first key's last use = %v, want the file's later time %v", got[first.ID], later)
	}
	if !got[second.ID].Equal(fromFile) {
		t.Errorf("the second key's last use = %v, want the file's %v", got[second.ID], fromFile)
	}
}
