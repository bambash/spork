package winsys

import "errors"

// DiskSpace is the space of one volume, in bytes. When the user has a disk
// quota on the volume, both numbers are the numbers of the quota.
type DiskSpace struct {
	// FreeBytes is the free space that the user of the calling process can
	// use.
	FreeBytes uint64
	// TotalBytes is the size of the volume for that user.
	TotalBytes uint64
}

// diskSpaceOf turns the block counts of a file system into sizes. available is
// the count that a user without administrator rights can use. The result is an
// error when the block size is zero, when a size does not fit in 64 bits, or
// when more blocks are free than the file system has.
func diskSpaceOf(blockSize, blocks, available uint64) (DiskSpace, error) {
	if blockSize == 0 {
		return DiskSpace{}, errors.New("the block size is zero")
	}
	if available > blocks {
		return DiskSpace{}, errors.New("more blocks are free than the file system has")
	}
	total, ok := multiply(blockSize, blocks)
	if !ok {
		return DiskSpace{}, errors.New("the size of the file system does not fit in 64 bits")
	}
	free, ok := multiply(blockSize, available)
	if !ok {
		return DiskSpace{}, errors.New("the free space does not fit in 64 bits")
	}
	return DiskSpace{FreeBytes: free, TotalBytes: total}, nil
}
