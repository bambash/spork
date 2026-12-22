package models

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/store"
)

// TestUseLogJoinsBeforeTheReadReturns proves the order of the join of the record
// of use: when the read of the file returns, the later use of each model is in
// the record. The test calls the read with the decode function of the record.
func TestUseLogJoinsBeforeTheReadReturns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-use.json")
	clock := &useClock{at: useBase}
	const id = "gguf-tern-9b-0a1b2c3d"
	if err := OpenUseLog(path, clock.now, nil).Note(id, useBase.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	held := true
	read := func(p string) ([]byte, error) {
		if held {
			return nil, errors.New("held by another program")
		}
		return os.ReadFile(p)
	}
	u := openUseLogWith(store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, Now: clock.now, ReadFile: read}), clock.now, nil)
	if err := u.Note(id, useBase, false); err != nil {
		t.Fatal(err)
	}
	held = false
	clock.at = useBase.Add(2 * time.Second)
	settled, err := u.file.Retry(u.adopt)
	if !settled || err != nil {
		t.Fatalf("Retry = %v, %v; want the record read", settled, err)
	}
	if got := u.uses[id]; !got.Equal(useBase.Add(time.Hour)) {
		t.Errorf("the use when the read returns = %v, want the file's later use %v", got, useBase.Add(time.Hour))
	}
}
