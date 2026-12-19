package fetch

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
	if heldByAnotherProgram(nil) {
		t.Error("heldByAnotherProgram(nil) = true")
	}
}

// A program that reads a file holds it open without the right to delete it,
// which is the state a virus scanner leaves a new file in. The operation
// fails until the reader closes the file. Each test closes it in the first
// wait, so it needs no real time.
func TestRenameOverWhileAReaderHoldsTheTarget(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	part := dest + partSuffix
	if err := os.WriteFile(dest, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	var firstErr error
	attempts, waits := 0, 0
	err = retryHeldWith(heldByAnotherProgram, func(time.Duration) {
		waits++
		reader.Close()
	}, func() error {
		attempts++
		err := os.Rename(part, dest)
		if attempts == 1 {
			firstErr = err
		}
		return err
	})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if firstErr == nil {
		t.Fatal("the rename over an open file did not fail, so the test shows nothing")
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
	mustHold(t, dest, []byte("new"))
	mustNotExist(t, part)
}

func TestRenameOverWhileAReaderHoldsTheSource(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	part := dest + partSuffix
	if err := os.WriteFile(part, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(part)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	var firstErr error
	attempts, waits := 0, 0
	err = retryHeldWith(heldByAnotherProgram, func(time.Duration) {
		waits++
		reader.Close()
	}, func() error {
		attempts++
		err := os.Rename(part, dest)
		if attempts == 1 {
			firstErr = err
		}
		return err
	})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if firstErr == nil {
		t.Fatal("the rename of an open file did not fail, so the test shows nothing")
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
	mustHold(t, dest, []byte("new"))
	mustNotExist(t, part)
}

func TestRemoveWhileAReaderHoldsTheFile(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "pear.gguf"+partSuffix)
	if err := os.WriteFile(part, []byte("refused"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(part)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	var firstErr error
	attempts, waits := 0, 0
	err = retryHeldWith(heldByAnotherProgram, func(time.Duration) {
		waits++
		reader.Close()
	}, func() error {
		attempts++
		err := os.Remove(part)
		if attempts == 1 {
			firstErr = err
		}
		return err
	})
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if firstErr == nil {
		t.Fatal("the delete of an open file did not fail, so the test shows nothing")
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
	mustNotExist(t, part)
}

// "Access denied" for a read-only target never goes away. The rename must
// end with an error and leave both files whole.
func TestRenameOverGivesUpOnAReadOnlyTarget(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	part := dest + partSuffix
	if err := os.WriteFile(dest, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0o400); err != nil {
		t.Fatal(err)
	}
	// TempDir cannot remove a read-only file.
	defer os.Chmod(dest, 0o600)

	waits := 0
	err := retryHeldWith(heldByAnotherProgram, func(time.Duration) { waits++ }, func() error {
		return os.Rename(part, dest)
	})
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if waits == 0 {
		t.Error("the rename did not wait before it gave up")
	}
	mustHold(t, dest, []byte("old"))
	mustHold(t, part, []byte("new"))
}
