package winsys

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestFileSizeOnDiskOfASparseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	var returned uint32
	if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
		_ = f.Close()
		t.Skipf("the temporary folder takes no sparse file: %v", err)
	}
	const length = 64 << 20
	if err := f.Truncate(length); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := FileSizeOnDisk(path)
	if err != nil {
		t.Fatalf("FileSizeOnDisk: %v", err)
	}
	if got >= length/2 {
		t.Errorf("FileSizeOnDisk = %d for a sparse file of %d bytes without data, want far less", got, length)
	}
}

func TestFileSizeOnDiskOfAPlainFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.bin")
	if err := os.WriteFile(path, make([]byte, 10000), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := FileSizeOnDisk(path)
	if err != nil {
		t.Fatalf("FileSizeOnDisk: %v", err)
	}
	if got == 0 || got > 10000 {
		t.Errorf("FileSizeOnDisk = %d, want more than 0 and at most 10000", got)
	}
}
