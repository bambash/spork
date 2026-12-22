//go:build !windows

package winsys

// PageFileSettings returns ErrUnsupported.
func PageFileSettings() ([]PageFileSetting, error) {
	return nil, ErrUnsupported
}

// ExistingPageFiles returns ErrUnsupported.
func ExistingPageFiles() ([]string, error) {
	return nil, ErrUnsupported
}
