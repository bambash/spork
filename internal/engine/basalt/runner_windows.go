package basalt

import (
	"os/exec"
	"syscall"

	"github.com/bambash/spork/internal/winsys"
)

// hide gives the program a console with no window.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: winsys.CreateNoWindow}
}
