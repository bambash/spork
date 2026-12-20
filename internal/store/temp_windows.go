package store

import (
	"math/rand/v2"
	"os"

	"github.com/bambash/spork/internal/winsys"
)

// createTempFile creates the temporary file of a write. For ownerOnly it
// asks winsys to create the file with its access list, so the file has no
// other list at any time. Otherwise the file takes the access rules of its
// folder, as os.CreateTemp gives them.
func createTempFile(dir, base string, ownerOnly bool) (*os.File, error) {
	if !ownerOnly {
		return os.CreateTemp(dir, tempPattern(base))
	}
	return createUnique(dir, base, randomNumber, winsys.CreateOwnerOnly)
}

// randomNumber gives the number in the name of a temporary file.
func randomNumber() uint32 { return rand.Uint32() }
