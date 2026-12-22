package enginemgr

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

// A record file that another program holds with no sharing cannot be read. The
// store keeps its probe in memory and leaves the file as it is. When the file can
// be read again, the probe joins the records of the file. The store is built
// without a read, so the first try does not wait for the held file.
func TestAHeldRecordFileIsKept(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), FileName)
	dirA, dirB := t.TempDir(), t.TempDir()
	s := Open(path, knownEngines, func() time.Time { return t0 }, quietLog())
	if _, err := s.Note(engine.Basalt, dirA, okInstall(dirA)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read, write or delete the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the record file: %v", err)
	}
	// A second close of a handle fails without harm.
	t.Cleanup(func() { syscall.CloseHandle(holder) })

	now := t0.Add(time.Hour)
	file := store.NewFile(path, store.FileOptions{
		Damaged:  store.MoveDamagedAside,
		MaxBytes: maxFileBytes,
		Now:      func() time.Time { return now },
	})
	held := &Store{
		file: file, now: func() time.Time { return now }, log: quietLog(),
		known: knownEngines, defaults: map[engine.ID]string{},
	}
	if _, err := held.Note(engine.Basalt, dirB, okInstall(dirB)); err != nil {
		t.Fatalf("Note of a held record file = %v, want no error", err)
	}

	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("the record file changed while it was held: %v", err)
	}

	now = now.Add(2 * time.Second)
	if n := len(held.Records()); n != 2 {
		t.Errorf("records after the file can be read = %d, want 2", n)
	}
	reopened := Open(path, knownEngines, nil, quietLog())
	if _, ok := reopened.Get(RecordID(engine.Basalt, dirA)); !ok {
		t.Error("the record that was in the file before the hold is gone")
	}
	if n := len(reopened.Records()); n != 2 {
		t.Errorf("the file holds %d records, want 2", n)
	}
}
