//go:build !windows && !linux

package winsys

// DiskFreeSpace returns ErrUnsupported.
func DiskFreeSpace(path string) (DiskSpace, error) {
	return DiskSpace{}, ErrUnsupported
}
