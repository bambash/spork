//go:build !windows

package winsys

// DiskFreeSpace returns ErrUnsupported.
func DiskFreeSpace(path string) (DiskSpace, error) {
	return DiskSpace{}, ErrUnsupported
}
