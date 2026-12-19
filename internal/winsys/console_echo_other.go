//go:build !windows

package winsys

// ConsoleEchoOff returns ErrUnsupported.
func ConsoleEchoOff(handle uintptr) (restore func() error, err error) {
	return nil, ErrUnsupported
}
