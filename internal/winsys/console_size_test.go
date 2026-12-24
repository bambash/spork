package winsys

import (
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestConsoleSizeRefusesAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if _, _, err := ConsoleSize(w.Fd()); err == nil {
		t.Fatal("ConsoleSize took a pipe, want an error")
	}
}

func TestConsoleSizeOfATerminal(t *testing.T) {
	// The terminal of the process is opened by its name. The test skips when
	// it does not open, as TestIsConsole does.
	name := "/dev/tty"
	if runtime.GOOS == "windows" {
		name = "CONOUT$"
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no terminal to open: %v", err)
	}
	defer f.Close()
	columns, rows, err := ConsoleSize(f.Fd())
	if errors.Is(err, ErrUnsupported) {
		t.Skip("the size of a terminal is not read on this system")
	}
	if err != nil {
		t.Skipf("the terminal does not report its size: %v", err)
	}
	if columns <= 0 || rows <= 0 {
		t.Fatalf("ConsoleSize = %d, %d; want both above zero", columns, rows)
	}
}
