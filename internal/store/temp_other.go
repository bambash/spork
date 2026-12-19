//go:build !windows

package store

import "os"

// createTempFile creates the temporary file of a write. A mode does the work
// of owner only on this system: the caller sets it with Chmod, and
// os.CreateTemp already creates the file with mode 0o600.
func createTempFile(dir, base string, ownerOnly bool) (*os.File, error) {
	return os.CreateTemp(dir, tempPattern(base))
}
