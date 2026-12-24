package winsys

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// ConsoleSize returns the visible size of a console output handle, in columns
// and rows. It is the window of the console, not its scroll buffer.
func ConsoleSize(handle uintptr) (columns, rows int, err error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(handle), &info); err != nil {
		return 0, 0, fmt.Errorf("get console size: %w", err)
	}
	w := info.Window
	return int(w.Right) - int(w.Left) + 1, int(w.Bottom) - int(w.Top) + 1, nil
}
