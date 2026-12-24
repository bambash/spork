package cli

import (
	"os"

	"github.com/bambash/spork/internal/winsys"
)

// isConsole reports whether a character device is a console, and not the null
// device.
func isConsole(f *os.File) bool {
	ok, err := winsys.IsConsole(f.Fd())
	return err == nil && ok
}
