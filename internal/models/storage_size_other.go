//go:build !windows

package models

import (
	"io/fs"
	"syscall"
)

// statBlockSize is the unit of the block count of stat: 512 bytes, whatever
// the block size of the file system is.
const statBlockSize = 512

// sizeOnDisk returns the space that a regular file takes on its volume: its
// blocks. When the system gives no block count, it returns the length.
func sizeOnDisk(_ string, info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * statBlockSize
	}
	return info.Size()
}
