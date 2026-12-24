package cli

import (
	"os"
	"testing"
)

func TestNullDeviceIsNoTerminal(t *testing.T) {
	for _, flag := range []int{os.O_RDONLY, os.O_WRONLY} {
		f, err := os.OpenFile(os.DevNull, flag, 0)
		if err != nil {
			t.Fatal(err)
		}
		if isTerminal(f) {
			t.Errorf("isTerminal(%s, flag %d) = true, want false", os.DevNull, flag)
		}
		f.Close()
	}
}
