package winsys

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConsoleVirtualTerminalRefusesAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if restore, err := ConsoleVirtualTerminal(w.Fd()); err == nil {
		_ = restore()
		t.Fatal("ConsoleVirtualTerminal took a pipe, want an error")
	}
}

func TestConsoleVirtualTerminalRestoresTheMode(t *testing.T) {
	// CONOUT$ exists only when the process has a console. The test does not
	// attach to or create one: it skips when the file does not open.
	f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no console to open: %v", err)
	}
	defer f.Close()
	h := windows.Handle(f.Fd())
	var before uint32
	if err := windows.GetConsoleMode(h, &before); err != nil {
		t.Fatal(err)
	}
	restore, err := ConsoleVirtualTerminal(f.Fd())
	if err != nil {
		t.Skipf("the console does not take control codes: %v", err)
	}
	var during uint32
	if err := windows.GetConsoleMode(h, &during); err != nil {
		t.Fatal(err)
	}
	if during&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING == 0 {
		t.Error("the mode lacks ENABLE_VIRTUAL_TERMINAL_PROCESSING after the call")
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	var after uint32
	if err := windows.GetConsoleMode(h, &after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("mode after restore = %#x, want %#x", after, before)
	}
}
