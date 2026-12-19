package winsys

import (
	"os"
	"testing"
)

func TestConsoleEchoOffRefusesAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if restore, err := ConsoleEchoOff(r.Fd()); err == nil {
		_ = restore()
		t.Fatal("ConsoleEchoOff took a pipe, want an error")
	}
}
