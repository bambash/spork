package winsys

import (
	"os"
	"testing"
)

func TestIsConsole(t *testing.T) {
	t.Run("the null device is no console", func(t *testing.T) {
		f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if ok, err := IsConsole(f.Fd()); err != nil || ok {
			t.Fatalf("IsConsole(NUL) = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("a pipe is no console", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()
		if ok, err := IsConsole(r.Fd()); err != nil || ok {
			t.Fatalf("IsConsole(pipe) = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("the console output is a console", func(t *testing.T) {
		// CONOUT$ exists only when the process has a console. The test does
		// not attach to or create one: it skips when the file does not open.
		f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
		if err != nil {
			t.Skipf("no console to open: %v", err)
		}
		defer f.Close()
		if ok, err := IsConsole(f.Fd()); err != nil || !ok {
			t.Fatalf("IsConsole(CONOUT$) = %v, %v; want true, nil", ok, err)
		}
	})
}
