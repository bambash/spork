//go:build !windows

package cli

import "os"

// isConsole reports whether a character device is not the null device.
func isConsole(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}
