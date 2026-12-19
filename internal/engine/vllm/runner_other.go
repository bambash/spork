//go:build !windows

package vllm

import "os/exec"

// hideWindow does nothing: only Windows has console windows.
func hideWindow(*exec.Cmd) {}
