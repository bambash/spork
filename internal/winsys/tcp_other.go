//go:build !windows

package winsys

// TCPListeners returns ErrUnsupported.
func TCPListeners() ([]TCPListener, error) {
	return nil, ErrUnsupported
}
