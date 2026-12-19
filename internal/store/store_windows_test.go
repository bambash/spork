package store

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHeldByAnotherProgram(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"access denied", syscall.ERROR_ACCESS_DENIED, true},
		{"sharing violation", errSharingViolation, true},
		{"file not found", syscall.ERROR_FILE_NOT_FOUND, false},
		{"path not found", syscall.ERROR_PATH_NOT_FOUND, false},
		{"not a system error", errors.New("other"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wrapped := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: tt.err}
			if got := heldByAnotherProgram(wrapped); got != tt.want {
				t.Errorf("heldByAnotherProgram(%v) = %v, want %v", wrapped, got, tt.want)
			}
		})
	}
}

// A program that reads the target holds it open without the right to delete
// it, which is the state a virus scanner leaves a file in. The rename fails
// until the reader closes the file. The test closes it in the first wait, so
// it needs no real time.
func TestWriteFileAtomicWhileAReaderHoldsTheTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	ops := systemOps()
	var firstErr error
	attempts := 0
	ops.rename = func(oldpath, newpath string) error {
		attempts++
		err := os.Rename(oldpath, newpath)
		if attempts == 1 {
			firstErr = err
		}
		return err
	}
	waits := 0
	ops.sleep = func(time.Duration) {
		waits++
		reader.Close()
	}

	if err := writeFileAtomic(ops, path, []byte("new"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if firstErr == nil {
		t.Fatal("the rename over an open file did not fail, so the test shows nothing")
	}
	if !heldByAnotherProgram(firstErr) {
		t.Errorf("the rename error %v is not seen as a held file", firstErr)
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
	if got := readFile(t, path); got != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
	wantOnlyFile(t, dir, "state.json")
}

// Windows does not remove a file that another program has open. The file is
// passed over, and a later call removes it.
func TestRemoveStaleTempPassesOverAnOpenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json.spork-1.tmp")
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
	longAgo := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(path, longAgo, longAgo); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	removed, err := RemoveStaleTemp(dir, time.Hour)
	if removed != 0 || err != nil {
		t.Fatalf("while the file is open: removed = %d and error = %v, want 0 and none", removed, err)
	}
	wantOnlyFile(t, dir, "state.json.spork-1.tmp")

	reader.Close()
	removed, err = RemoveStaleTemp(dir, time.Hour)
	if removed != 1 || err != nil {
		t.Fatalf("after the file is closed: removed = %d and error = %v, want 1 and none", removed, err)
	}
}

// "Access denied" for a read-only target never goes away. The write must
// end with an error and leave the file whole.
func TestWriteFileAtomicGivesUpOnAReadOnlyTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	// TempDir cannot remove a read-only file.
	defer os.Chmod(path, 0o600)

	ops := systemOps()
	waits := 0
	ops.sleep = func(time.Duration) { waits++ }

	err := writeFileAtomic(ops, path, []byte("new"), 0o600)
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if waits == 0 {
		t.Error("the write did not wait before it gave up")
	}
	if got := readFile(t, path); got != "old" {
		t.Errorf("content = %q, want the old content", got)
	}
	wantOnlyFile(t, dir, "state.json")
}
