//go:build !windows

package winsys

// FileSizeOnDisk returns ErrUnsupported.
func FileSizeOnDisk(path string) (uint64, error) {
	return 0, ErrUnsupported
}
