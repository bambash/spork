package doctor

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeFile writes n bytes of data under dir and fails the test on an error.
func writeFile(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{1}, n), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMeasureFolderCountsFilesAndSkipsLinks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.bin"), 10)
	writeFile(t, filepath.Join(root, "sub", "b.bin"), 20)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "big.bin"), 8<<20)
	if err := os.Symlink(filepath.Join(outside, "big.bin"), filepath.Join(root, "link.bin")); err != nil {
		t.Logf("no links here, the walk runs without them: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Logf("no folder links here, the walk runs without them: %v", err)
	}
	got, err := measureFolder(context.Background(), root, defaultWalkLimits(nil))
	if err != nil {
		t.Fatalf("measureFolder: %v", err)
	}
	if got.Files != 2 {
		t.Errorf("Files = %d, want 2", got.Files)
	}
	if got.Partial {
		t.Errorf("Partial = true, want a complete walk")
	}
	if got.Bytes <= 0 || got.Bytes >= 8<<20 {
		t.Errorf("Bytes = %d, want more than 0 and less than %d", got.Bytes, 8<<20)
	}
}

func TestMeasureFolderStopsAtTheFileLimit(t *testing.T) {
	root := t.TempDir()
	for i := range 5 {
		writeFile(t, filepath.Join(root, "f"+string(rune('a'+i))+".bin"), 10)
	}
	limits := walkLimits{maxFiles: 3, maxTime: time.Hour, now: time.Now}
	got, err := measureFolder(context.Background(), root, limits)
	if err != nil {
		t.Fatalf("measureFolder: %v", err)
	}
	if !got.Partial {
		t.Fatalf("Partial = false, want true")
	}
	if got.Files != 3 {
		t.Errorf("Files = %d, want 3", got.Files)
	}
	if !strings.HasPrefix(sizeWords(got), "at least ") {
		t.Errorf("sizeWords = %q, want the prefix %q", sizeWords(got), "at least ")
	}
	if filesWords(got) != "at least 3" {
		t.Errorf("filesWords = %q, want %q", filesWords(got), "at least 3")
	}
}

func TestMeasureFolderStopsAtTheTimeLimit(t *testing.T) {
	root := t.TempDir()
	for i := range 3 {
		writeFile(t, filepath.Join(root, "f"+string(rune('a'+i))+".bin"), 10)
	}
	calls := 0
	clock := func() time.Time {
		calls++
		if calls == 1 {
			return exampleTime
		}
		return exampleTime.Add(time.Hour)
	}
	limits := walkLimits{maxFiles: walkMaxFiles, maxTime: time.Second, now: clock}
	got, err := measureFolder(context.Background(), root, limits)
	if err != nil {
		t.Fatalf("measureFolder: %v", err)
	}
	if !got.Partial {
		t.Errorf("Partial = false, want true")
	}
	if got.Files != 0 {
		t.Errorf("Files = %d, want 0", got.Files)
	}
}

func TestMeasureFolderStopsWhenTheContextEnds(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.bin"), 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := measureFolder(ctx, root, defaultWalkLimits(nil))
	if err != nil {
		t.Fatalf("measureFolder: %v", err)
	}
	if !got.Partial {
		t.Errorf("Partial = false, want true")
	}
}

func TestMeasureFolderErrors(t *testing.T) {
	root := t.TempDir()
	limits := defaultWalkLimits(nil)

	_, err := measureFolder(context.Background(), filepath.Join(root, "missing"), limits)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder: error = %v, want fs.ErrNotExist", err)
	}

	file := filepath.Join(root, "file.bin")
	writeFile(t, file, 10)
	if _, err := measureFolder(context.Background(), file, limits); err == nil {
		t.Errorf("a file as the root: no error")
	}

	link := filepath.Join(root, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Logf("no links here, the link root case is skipped: %v", err)
		return
	}
	if _, err := measureFolder(context.Background(), link, limits); err == nil {
		t.Errorf("a link as the root: no error")
	}
}
