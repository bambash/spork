//go:build !windows

package winsys

// Memory returns ErrUnsupported.
func Memory() (MemoryStatus, error) {
	return MemoryStatus{}, ErrUnsupported
}

// PageFileSettings returns ErrUnsupported.
func PageFileSettings() ([]PageFileSetting, error) {
	return nil, ErrUnsupported
}

// ExistingPageFiles returns ErrUnsupported.
func ExistingPageFiles() ([]string, error) {
	return nil, ErrUnsupported
}
