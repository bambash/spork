package store

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A File that reads a file held with no sharing keeps the file and its
// content. The waits never free the file, so the read fails. Then the handle
// closes, and a try after the gap reads the old content.
func TestFileHeldWithNoSharingIsKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "prep.json")
	if err := os.WriteFile(path, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read or write or delete the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	// A second close of a handle fails without harm.
	t.Cleanup(func() { syscall.CloseHandle(holder) })

	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	f := NewFile(path, FileOptions{Now: func() time.Time { return now }})
	waits := 0
	f.ops.sleep = func(time.Duration) { waits++ }

	var got string
	decode := func(data []byte) error { got = string(data); return nil }
	if err := f.Read(decode); err == nil {
		t.Fatal("a file held with no sharing was read")
	}
	if waits == 0 {
		t.Error("the read did not wait for the held file")
	}
	if f.Unread() == nil {
		t.Fatal("the held file is settled")
	}

	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	now = now.Add(2 * time.Second)
	settled, err := f.Retry(decode)
	if !settled || err != nil {
		t.Fatalf("Retry after the handle closed = %v, %v", settled, err)
	}
	if got != "good" {
		t.Errorf("decoded %q, want the old content", got)
	}
}
