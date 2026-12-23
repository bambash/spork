package winsys

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// HeldForWriting reports whether a program has the file open so that Spork
// cannot share it for reading only: as a rule, a program that writes it. It
// changes nothing, and holds the file for the length of the call. The error
// holds no path.
//
// The open shares reading and deleting, not writing. A program that opens the
// file for writing, or for reading without sharing reads, is refused while the
// call runs, for the length of one open and one close. Handles that are already
// open are not affected. Spork closes its handle at once.
func HeldForWriting(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(longFilePath(path))
	if err != nil {
		return false, fmt.Errorf("ask who writes a file: %w", err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("ask who writes a file: CreateFile: %w", err)
	}
	return false, windows.CloseHandle(h)
}
