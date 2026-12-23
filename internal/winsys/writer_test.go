//go:build windows || linux

package winsys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHeldForWriting checks the answer for a file that a writer has open, a
// file that is closed, and a file that a reader has open. It also checks that
// the probe changes neither the size nor the change time of the file, and that
// the writer can still write.
func TestHeldForWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.basalt")
	if err := os.WriteFile(path, make([]byte, 16), 0o600); err != nil {
		t.Fatal(err)
	}
	// Set the time a little in the past, so a change of it shows.
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	before := statOf(t, path)

	w, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	held, err := HeldForWriting(path)
	if err != nil {
		t.Skipf("this system does not answer whether a writer has the file: %v", err)
	}
	if !held {
		t.Error("HeldForWriting with a writer open = false, want true")
	}
	if got := statOf(t, path); got.size != before.size || !got.mod.Equal(before.mod) {
		t.Errorf("the probe changed the file: before %+v, after %+v", before, got)
	}
	if _, err := w.WriteAt([]byte("y"), 0); err != nil {
		t.Errorf("the writer cannot write after the probe: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	held, err = HeldForWriting(path)
	if err != nil {
		t.Fatalf("HeldForWriting of a closed file: %v", err)
	}
	if held {
		t.Error("HeldForWriting of a closed file = true, want false")
	}

	r, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	held, err = HeldForWriting(path)
	if err != nil {
		t.Fatalf("HeldForWriting with a reader open: %v", err)
	}
	if held {
		t.Error("HeldForWriting with a reader open = true, want false")
	}
}

// TestHeldForWritingMissingFile checks that an error for a file that is not
// there does not hold the path.
func TestHeldForWritingMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.basalt")
	_, err := HeldForWriting(path)
	if err == nil {
		t.Fatal("HeldForWriting of a missing file: no error")
	}
	if strings.Contains(err.Error(), path) {
		t.Errorf("the error holds the path: %v", err)
	}
}

type fileState struct {
	size int64
	mod  time.Time
}

func statOf(t *testing.T, path string) fileState {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileState{size: st.Size(), mod: st.ModTime()}
}
