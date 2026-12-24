//go:build !windows

package winsys

// ConsoleVirtualTerminal returns ErrUnsupported.
func ConsoleVirtualTerminal(handle uintptr) (restore func() error, err error) {
	return nil, ErrUnsupported
}
