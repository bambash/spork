package winsys

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// ConsoleSize returns the visible size of a terminal, in columns and rows. A
// file that is not a terminal gives an error.
func ConsoleSize(handle uintptr) (columns, rows int, err error) {
	ws, err := unix.IoctlGetWinsize(int(handle), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, fmt.Errorf("get terminal size: %w", err)
	}
	return int(ws.Col), int(ws.Row), nil
}
