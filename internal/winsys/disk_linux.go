package winsys

import (
	"fmt"
	"syscall"
)

// DiskFreeSpace returns the free space and the size of the file system that
// holds a folder, as the statfs call reports them. The free space is the part
// that a user without administrator rights can use. The path must name a
// folder that exists.
//
// A path that does not exist gives an error that is fs.ErrNotExist. A statfs
// call on a network share that has gone can wait for a long time, and this
// function sets no time limit. A caller that must not wait reads the space in
// a goroutine.
func DiskFreeSpace(path string) (DiskSpace, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return DiskSpace{}, fmt.Errorf("read disk space of %q: statfs: %w", path, err)
	}
	// Frsize is the unit of the block counts in the Linux kernel. Bsize is
	// the older field and is the same on most file systems.
	blockSize := uint64(stat.Bsize)
	if stat.Frsize > 0 {
		blockSize = uint64(stat.Frsize)
	}
	space, err := diskSpaceOf(blockSize, stat.Blocks, stat.Bavail)
	if err != nil {
		return DiskSpace{}, fmt.Errorf("read disk space of %q: %w", path, err)
	}
	return space, nil
}
