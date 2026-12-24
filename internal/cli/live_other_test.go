//go:build !windows

package cli

import (
	"os"
	"testing"
)

// TestControlCodesNeedATerm checks that a terminal with no TERM, or the dumb
// one, is refused: it takes no control codes.
func TestControlCodesNeedATerm(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, term := range []string{"", "dumb"} {
		t.Run("TERM="+term, func(t *testing.T) {
			t.Setenv("TERM", term)
			if restore, err := controlCodesOn(f); err == nil {
				_ = restore()
				t.Errorf("controlCodesOn with TERM=%q succeeded, want an error", term)
			}
		})
	}
	t.Run("a real TERM", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		restore, err := controlCodesOn(f)
		if err != nil {
			t.Fatalf("controlCodesOn: %v", err)
		}
		if err := restore(); err != nil {
			t.Errorf("restore: %v", err)
		}
	})
}
