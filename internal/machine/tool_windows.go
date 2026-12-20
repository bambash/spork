package machine

import (
	"os/exec"
	"syscall"

	"github.com/bambash/spork/internal/winsys"
)

// hideWindow makes cmd start without a window. The tool is a console
// program. Without the flag, Windows opens a console window for it when
// Spork has no console itself, which is the case for the daemon.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winsys.CreateNoWindow}
}
