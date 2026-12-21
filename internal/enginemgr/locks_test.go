package enginemgr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

func TestIsLockName(t *testing.T) {
	tests := map[string]bool{
		"a.zip.part.lock":      true,
		"unpacked.unpack.lock": true,
		"a.zip.part":           false,
		"a.zip.part.json":      false,
		"uv.lock":              false,
		".lock":                false,
	}
	for name, want := range tests {
		if got := isLockName(name); got != want {
			t.Errorf("isLockName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestHoldLocksTakesALeftoverAndItsReleaseRemovesIt(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.part.lock")
	if err := os.WriteFile(a, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "b.unpack.lock")
	release, err := holdLocks([]string{a, missing})
	if err != nil {
		t.Fatal(err)
	}
	if unlock, err := winsys.LockTransientFile(a); !errors.Is(err, winsys.ErrLockHeld) {
		if err == nil {
			_ = unlock()
		}
		t.Errorf("LockTransientFile while held: %v, want ErrLockHeld", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, missing} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s after the release: %v, want it gone", filepath.Base(p), err)
		}
	}
}

func TestHoldLocksReleasesWhatItTookWhenALockIsHeld(t *testing.T) {
	dir := t.TempDir()
	free := filepath.Join(dir, "free.part.lock")
	held := filepath.Join(dir, "held.part.lock")
	unlock, err := winsys.LockTransientFile(held)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })
	if _, err := holdLocks([]string{free, held}); !errors.Is(err, winsys.ErrLockHeld) || !errors.Is(err, errLockNotTaken) {
		t.Fatalf("holdLocks with a held lock: %v, want ErrLockHeld and errLockNotTaken", err)
	}
	again, err := winsys.LockTransientFile(free)
	if err != nil {
		t.Fatalf("the first lock was not released: %v", err)
	}
	if err := again(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(held); err != nil {
		t.Errorf("the held lock file: %v, want it to stay", err)
	}
}

func TestHoldLocksRefusesALinkAndAFolder(t *testing.T) {
	t.Run("a folder", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "x.part.lock")
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := holdLocks([]string{p})
		if !errors.Is(err, errLockNotTaken) || errors.Is(err, winsys.ErrLockHeld) {
			t.Errorf("holdLocks on a folder: %v, want a refusal that is not a held lock", err)
		}
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			t.Errorf("the folder after the refusal: %v, want it to stay", err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "keep.txt")
		if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(t.TempDir(), "x.part.lock")
		if err := os.Symlink(outside, p); err != nil {
			t.Skipf("no symbolic link on this system: %v", err)
		}
		_, err := holdLocks([]string{p})
		if !errors.Is(err, errLockNotTaken) || errors.Is(err, winsys.ErrLockHeld) {
			t.Errorf("holdLocks on a link: %v, want a refusal that is not a held lock", err)
		}
		if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
			t.Errorf("the target of the link = %q, %v; want it unchanged", data, err)
		}
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("the link after the refusal: %v, want it to stay", err)
		}
	})
}

func TestFindLockFilesFindsLocksBelowAFolder(t *testing.T) {
	j := t.TempDir()
	writeFiles(t, j, map[string]string{
		"archive.zip.part.lock":           "",
		"libraries/archive.zip.part.lock": "",
		"unpacked.unpack.lock":            "",
		"archive.zip.part":                "x",
		"unpacked/uv.lock":                "x",
	})
	got, err := findLockFiles(j)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(j, "archive.zip.part.lock"),
		filepath.Join(j, "libraries", "archive.zip.part.lock"),
		filepath.Join(j, "unpacked.unpack.lock"),
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("findLockFiles = %q, want %q", got, want)
	}
}

func TestFindLockFilesRefusesAFolderAtALockName(t *testing.T) {
	j := t.TempDir()
	if err := os.Mkdir(filepath.Join(j, "x.part.lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := findLockFiles(j); !errors.Is(err, errLockNotTaken) {
		t.Errorf("findLockFiles with a folder at a lock name: %v, want a refusal", err)
	}
}

func TestRemoveIfFreeKeepsAHeldLockFile(t *testing.T) {
	dir := t.TempDir()
	held := filepath.Join(dir, "a.part.lock")
	unlock, err := winsys.LockTransientFile(held)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })
	if err := removeIfFree(held); !errors.Is(err, errLockNotTaken) {
		t.Fatalf("removeIfFree on a held lock: %v, want errLockNotTaken", err)
	}
	if _, err := os.Lstat(held); err != nil {
		t.Errorf("the held lock file: %v, want it to stay", err)
	}
}

func TestCauseNamesNoFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.zip.part")
	pathErr := &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
	tests := []struct {
		name     string
		err      error
		wantPart string
	}{
		{"path error", pathErr, "remove a.zip.part"},
		{"joined error", errors.Join(pathErr, errors.New("second")), "a.zip.part"},
		{"plain error", fmt.Errorf("step: %w", errors.New("plain text")), "plain text"},
		{"plain error with a path", fmt.Errorf("step: %w", errors.New(path)), "the file could not be removed"},
	}
	for _, tt := range tests {
		got := cause(tt.err)
		if !strings.Contains(got, tt.wantPart) {
			t.Errorf("%s: cause = %q, want it to contain %q", tt.name, got, tt.wantPart)
		}
		if strings.Contains(got, dir) {
			t.Errorf("%s: cause = %q names the folder", tt.name, got)
		}
	}
}
