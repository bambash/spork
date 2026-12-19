//go:build !windows

package llamacpp

import "os/exec"

// hideWindow does nothing: only Windows gives a program a console window.
func hideWindow(*exec.Cmd) {}
