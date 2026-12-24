//go:build !windows && !linux

package winsys

// ConsoleSize returns ErrUnsupported.
func ConsoleSize(handle uintptr) (columns, rows int, err error) {
	return 0, 0, ErrUnsupported
}
