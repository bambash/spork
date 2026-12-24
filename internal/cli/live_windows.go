package cli

import (
	"os"

	"github.com/bambash/spork/internal/winsys"
)

// controlCodesOn lets the console take control codes.
func controlCodesOn(f *os.File) (restore func() error, err error) {
	return winsys.ConsoleVirtualTerminal(f.Fd())
}
