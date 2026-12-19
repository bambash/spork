package integrations

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolve(t *testing.T) {
	home := t.TempDir()
	rel := []string{".claude", "settings.json"}

	full, exists, err := resolve(home, rel)
	if err != nil || exists {
		t.Fatalf("missing file: exists %v, err %v", exists, err)
	}
	if want := filepath.Join(home, ".claude", "settings.json"); full != want {
		t.Errorf("path = %q, want %q", full, want)
	}

	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), "{}")
	if _, exists, err := resolve(home, rel); err != nil || !exists {
		t.Errorf("existing file: exists %v, err %v", exists, err)
	}

	for _, bad := range [][]string{{"..", "x"}, {"a/b"}, {""}, {"."}} {
		if _, _, err := resolve(home, bad); err == nil {
			t.Errorf("resolve(%q) accepted a path part that is not a plain name", bad)
		}
	}

	blocked := t.TempDir()
	writeFile(t, filepath.Join(blocked, ".claude"), "a file, not a folder")
	if _, _, err := resolve(blocked, rel); err == nil {
		t.Error("a file where a folder should be was accepted")
	}

	if _, _, err := resolve("relative/home", rel); err == nil {
		t.Error("a relative home folder was accepted")
	}
}

func TestResolveRefusesALink(t *testing.T) {
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "settings.json"), "{}")

	home := t.TempDir()
	if err := os.Symlink(other, filepath.Join(home, ".claude")); err != nil {
		t.Skipf("cannot make a link here: %v", err)
	}
	if _, _, err := resolve(home, []string{".claude", "settings.json"}); !errors.Is(err, errLink) {
		t.Errorf("a linked folder: err = %v, want a link error", err)
	}

	home2 := t.TempDir()
	if err := os.Mkdir(filepath.Join(home2, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "settings.json"), filepath.Join(home2, ".claude", "settings.json")); err != nil {
		t.Skipf("cannot make a link here: %v", err)
	}
	if _, _, err := resolve(home2, []string{".claude", "settings.json"}); !errors.Is(err, errLink) {
		t.Errorf("a linked file: err = %v, want a link error", err)
	}
}

func TestEnsureDirsAndRemoveDirs(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	made, err := ensureDirs(home, []string{"a", "b", "file.json"})
	if err != nil {
		t.Fatal(err)
	}
	if len(made) != 1 || made[0] != filepath.Join(home, "a", "b") {
		t.Fatalf("made %v, want only a/b", made)
	}

	writeFile(t, filepath.Join(home, "a", "b", "keep.txt"), "x")
	removeDirs(made)
	if _, err := os.Stat(filepath.Join(home, "a", "b")); err != nil {
		t.Errorf("a folder that is not empty was removed: %v", err)
	}
}
