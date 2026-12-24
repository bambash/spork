//go:build !windows

package winsys

import (
	"errors"
	"testing"
	"time"
)

func TestEveryCallIsUnsupported(t *testing.T) {
	var process *Process
	calls := map[string]func() error{
		"Processes":        func() error { _, err := Processes(); return err },
		"OpenProcess":      func() error { _, err := OpenProcess(1, ProcessQueryLimited); return err },
		"CreationTime":     func() error { _, err := process.CreationTime(); return err },
		"Wait":             func() error { _, err := process.Wait(time.Millisecond); return err },
		"Exited":           func() error { _, err := process.Exited(); return err },
		"ExitCode":         func() error { _, err := process.ExitCode(); return err },
		"HasExitCode":      func() error { _, err := process.HasExitCode(); return err },
		"Terminate":        func() error { return process.Terminate(1) },
		"Close":            func() error { return process.Close() },
		"FreeConsole":      FreeConsole,
		"AttachConsole":    func() error { return AttachConsole(1) },
		"SendConsoleBreak": func() error { return SendConsoleBreak(1) },
		"ConsoleEchoOff":   func() error { _, err := ConsoleEchoOff(1); return err },
		"IsConsole":        func() error { _, err := IsConsole(1); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: error = %v, want ErrUnsupported", name, err)
		}
	}
}
