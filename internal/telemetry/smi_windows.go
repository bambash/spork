package telemetry

import (
	"os/exec"
	"syscall"

	"github.com/bambash/spork/internal/winsys"
)

// hideWindow makes cmd start without a window. The tool is a console
// program, and the daemon has no console, so Windows would open one.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winsys.CreateNoWindow}
}
