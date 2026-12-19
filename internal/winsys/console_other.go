//go:build !windows

package winsys

// FreeConsole returns ErrUnsupported.
func FreeConsole() error {
	return ErrUnsupported
}

// AttachConsole returns ErrUnsupported.
func AttachConsole(pid uint32) error {
	return ErrUnsupported
}

// SendConsoleBreak returns ErrUnsupported.
func SendConsoleBreak(group uint32) error {
	return ErrUnsupported
}
