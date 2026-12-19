//go:build !windows

package basalt

import "os/exec"

// hide does nothing: only Windows gives a console program a window.
func hide(*exec.Cmd) {}
