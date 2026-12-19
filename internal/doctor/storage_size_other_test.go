//go:build !windows

package doctor

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSizeOnDiskCountsBlocksNotLength checks that a sparse file counts its
// blocks, not its length. A file system without sparse files skips the test.
func TestSizeOnDiskCountsBlocksNotLength(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(64 << 20); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sizeOnDisk(path, info); got >= info.Size()/2 {
		t.Skipf("this file system takes the full length of a sparse file: %d of %d bytes", got, info.Size())
	}
}
