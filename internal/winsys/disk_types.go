package winsys

// DiskSpace is the space of one volume, in bytes. When the user has a disk
// quota on the volume, both numbers are the numbers of the quota.
type DiskSpace struct {
	// FreeBytes is the free space that the user of the calling process can
	// use.
	FreeBytes uint64
	// TotalBytes is the size of the volume for that user.
	TotalBytes uint64
}
