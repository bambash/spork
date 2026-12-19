package winsys

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// ConsoleEchoOff turns off the echo of the console input handle, so a
// person can type a secret that the console does not show. It returns the
// function that gives the handle its old mode back. It fails for a handle
// that is not a console, such as a pipe.
func ConsoleEchoOff(handle uintptr) (restore func() error, err error) {
	h := windows.Handle(handle)
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, fmt.Errorf("get console mode: %w", err)
	}
	if err := windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT); err != nil {
		return nil, fmt.Errorf("set console mode: %w", err)
	}
	return func() error {
		if err := windows.SetConsoleMode(h, mode); err != nil {
			return fmt.Errorf("restore console mode: %w", err)
		}
		return nil
	}, nil
}
