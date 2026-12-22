package configtest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bambash/spork/internal/config"
)

func TestHomeIsANewEmptyFolderThatEnsureAccepts(t *testing.T) {
	first := Home(t)
	second := Home(t)

	if first == second {
		t.Fatalf("Home returned the same folder twice: %s", first)
	}
	for _, dir := range []string{first, second} {
		if !filepath.IsAbs(dir) {
			t.Errorf("Home = %q, want a full path", dir)
		}
	}

	entries, err := os.ReadDir(first)
	if err != nil {
		t.Fatalf("read the home: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("the home has %d entries, want none", len(entries))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(first)
		if err != nil {
			t.Fatalf("stat the home: %v", err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("mode = %o, want 700", got)
		}
	}

	if err := (config.Layout{Home: first}).Ensure(); err != nil {
		t.Errorf("Ensure on a Home folder: %v", err)
	}
}
