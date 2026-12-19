package opencode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModelRef(t *testing.T) {
	if got := ModelRef("example-model-7b"); got != "spork/example-model-7b" {
		t.Errorf("ModelRef = %q", got)
	}
}

func TestManual(t *testing.T) {
	home := t.TempDir()
	none := func(string) string { return "" }
	if got := Manual(home, none); got != "" {
		t.Errorf("Manual without opencode.jsonc = %q, want empty", got)
	}
	dir := filepath.Join(append([]string{home}, Dir()...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Manual(home, none); got == "" {
		t.Error("Manual with opencode.jsonc = empty, want the reason")
	}
}
