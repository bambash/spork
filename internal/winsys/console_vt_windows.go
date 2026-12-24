package winsys

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// ConsoleVirtualTerminal lets a console output handle take control codes, such
// as the ones that move the cursor. It returns the function that gives the
// handle its old mode back. It fails for a handle that is not a console, and
// for a console that does not know the codes.
func ConsoleVirtualTerminal(handle uintptr) (restore func() error, err error) {
	h := windows.Handle(handle)
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, fmt.Errorf("get console mode: %w", err)
	}
	want := mode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if err := windows.SetConsoleMode(h, want); err != nil {
		return nil, fmt.Errorf("set console mode: %w", err)
	}
	return func() error {
		if err := windows.SetConsoleMode(h, mode); err != nil {
			return fmt.Errorf("restore console mode: %w", err)
		}
		return nil
	}, nil
}
