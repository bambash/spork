package models

import (
	"io/fs"
	"math"

	"github.com/bambash/spork/internal/winsys"
)

// sizeOnDisk returns the space that a regular file takes on its volume.
// When Windows does not answer, it returns the length of the file, which is
// the space of a file that is neither compressed nor sparse.
func sizeOnDisk(path string, info fs.FileInfo) int64 {
	n, err := winsys.FileSizeOnDisk(path)
	if err != nil {
		return info.Size()
	}
	return clampBytes(n)
}

// clampBytes returns n as an int64, or math.MaxInt64 when it is larger.
func clampBytes(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}
