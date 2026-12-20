//go:build !windows

package proc

import (
	"fmt"

	"github.com/bambash/spork/internal/winsys"
)

// SendBreak is the body of the hidden command "spork proc-signal", which
// Stop needs on Windows only. On this system Stop sends the terminate signal
// itself, and SendBreak returns an error that wraps winsys.ErrUnsupported.
func SendBreak(pid int) error {
	return fmt.Errorf("send break event to process %d: %w", pid, winsys.ErrUnsupported)
}
