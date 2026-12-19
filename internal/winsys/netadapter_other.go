//go:build !windows

package winsys

// NetAdapters returns ErrUnsupported.
func NetAdapters() ([]NetAdapter, error) {
	return nil, ErrUnsupported
}
