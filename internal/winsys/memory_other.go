//go:build !windows && !linux

package winsys

// Memory returns ErrUnsupported.
func Memory() (MemoryStatus, error) {
	return MemoryStatus{}, ErrUnsupported
}
