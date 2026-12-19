package winsys

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// DiskFreeSpace returns the free space and the size of the volume that holds
// a folder. path names a folder that exists. It does not have to be the root
// of the volume.
//
// A path that does not exist gives an error that is fs.ErrNotExist.
// DiskFreeSpace does not try the folder above it. A caller that asks about a
// folder that it has not made yet walks up to a folder that exists.
//
// The path goes to Windows as it is given, with the two changes that the call
// needs. A UNC path, such as the root of a share, gets the final backslash
// that Windows demands for it. A full path of 248 characters or more goes in
// the long form, which starts with `\\?\` and does not have the limit of 260
// characters.
func DiskFreeSpace(path string) (DiskSpace, error) {
	name, err := windows.UTF16PtrFromString(diskSpacePath(path))
	if err != nil {
		return DiskSpace{}, fmt.Errorf("read disk space of %q: %w", path, err)
	}
	var free, total uint64
	if err := windows.GetDiskFreeSpaceEx(name, &free, &total, nil); err != nil {
		return DiskSpace{}, fmt.Errorf("read disk space of %q: GetDiskFreeSpaceEx: %w", path, err)
	}
	return DiskSpace{FreeBytes: free, TotalBytes: total}, nil
}
