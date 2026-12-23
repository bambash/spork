//go:build !windows && !linux

package winsys

// Memory returns ErrUnsupported.
func Memory() (MemoryStatus, error) {
	return MemoryStatus{}, ErrUnsupported
}

// MemoryFor returns ErrUnsupported, as Memory does.
func MemoryFor(int) (MemoryStatus, error) {
	return Memory()
}
