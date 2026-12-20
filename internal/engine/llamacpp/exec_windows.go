package llamacpp

import (
	"os/exec"
	"syscall"

	"github.com/bambash/spork/internal/winsys"
)

// hideWindow keeps the program from opening a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winsys.CreateNoWindow, HideWindow: true}
}
