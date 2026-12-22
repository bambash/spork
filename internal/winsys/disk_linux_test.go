package winsys

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestDiskFreeSpace(t *testing.T) {
	got, err := DiskFreeSpace(t.TempDir())
	if err != nil {
		t.Fatalf("DiskFreeSpace: %v", err)
	}
	if got.TotalBytes == 0 {
		t.Error("TotalBytes = 0, want the size of the file system")
	}
	if got.FreeBytes > got.TotalBytes {
		t.Errorf("FreeBytes = %d is more than TotalBytes = %d", got.FreeBytes, got.TotalBytes)
	}
}

func TestDiskFreeSpaceOfAMissingFolder(t *testing.T) {
	_, err := DiskFreeSpace(filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want fs.ErrNotExist", err)
	}
}
