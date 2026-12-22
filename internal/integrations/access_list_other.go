//go:build !windows && !linux

package integrations

import (
	"errors"
	"os"
)

// hasAccessList cannot read the access lists of this system. Every restore
// then leaves the file owner only, with a note.
func hasAccessList(*os.File) (bool, error) {
	return false, errors.ErrUnsupported
}
