//go:build !windows

package winsys

// IsConsole returns ErrUnsupported.
func IsConsole(handle uintptr) (bool, error) {
	return false, ErrUnsupported
}
