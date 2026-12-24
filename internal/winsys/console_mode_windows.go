package winsys

import "golang.org/x/sys/windows"

// IsConsole reports whether the handle is a console. The null device, a pipe,
// and a file are not.
func IsConsole(handle uintptr) (bool, error) {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(handle), &mode) == nil, nil
}
