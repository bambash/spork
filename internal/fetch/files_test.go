package fetch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRetryHeld(t *testing.T) {
	errHeld := errors.New("held by another program")
	other := errors.New("another failure")
	isHeld := func(err error) bool { return errors.Is(err, errHeld) }
	const ms = time.Millisecond
	tests := []struct {
		name string
		// results are the results of the operation, in order. The last one
		// repeats.
		results      []error
		want         error
		wantAttempts int
		wantWaits    []time.Duration
	}{
		{"success at once", []error{nil}, nil, 1, nil},
		{"another failure is not tried again", []error{other}, other, 1, nil},
		{"held for a moment", []error{errHeld, errHeld, errHeld, nil}, nil, 4,
			[]time.Duration{10 * ms, 20 * ms, 40 * ms}},
		{"held and then another failure", []error{errHeld, other}, other, 2,
			[]time.Duration{10 * ms}},
		{"held for good", []error{errHeld}, errHeld, 11,
			[]time.Duration{10 * ms, 20 * ms, 40 * ms, 80 * ms, 160 * ms, 160 * ms, 160 * ms, 160 * ms, 160 * ms, 160 * ms}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attempts := 0
			var waits []time.Duration
			var waited time.Duration
			err := retryHeldWith(isHeld, func(d time.Duration) {
				waits = append(waits, d)
				waited += d
			}, func() error {
				result := tt.results[min(attempts, len(tt.results)-1)]
				attempts++
				return result
			})
			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if attempts != tt.wantAttempts {
				t.Errorf("attempts = %d, want %d", attempts, tt.wantAttempts)
			}
			if !slices.Equal(waits, tt.wantWaits) {
				t.Errorf("waits = %v, want %v", waits, tt.wantWaits)
			}
			// The caller of a download waits for this, so it has an end.
			if waited > heldWait+160*ms {
				t.Errorf("waited %v in all, want at most a little over %v", waited, heldWait)
			}
		})
	}
}

func TestRenameOver(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "pear.gguf.part")
	dest := filepath.Join(dir, "pear.gguf")

	t.Run("to a new name", func(t *testing.T) {
		if err := os.WriteFile(part, []byte("first"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := renameOver(part, dest); err != nil {
			t.Fatalf("renameOver: %v", err)
		}
		mustHold(t, dest, []byte("first"))
		mustNotExist(t, part)
	})

	t.Run("over a file", func(t *testing.T) {
		if err := os.WriteFile(part, []byte("second"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := renameOver(part, dest); err != nil {
			t.Fatalf("renameOver: %v", err)
		}
		mustHold(t, dest, []byte("second"))
		mustNotExist(t, part)
	})

	// A missing file is no held file: the error comes at once, and the
	// target stays as it is.
	t.Run("no source", func(t *testing.T) {
		start := time.Now()
		err := renameOver(part, dest)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("renameOver returned %v, want an error for the missing file", err)
		}
		if took := time.Since(start); took > heldWait/2 {
			t.Errorf("renameOver took %v for a failure that no wait can mend", took)
		}
		mustHold(t, dest, []byte("second"))
	})
}

func TestRemoveFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pear.gguf.part")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeFile(path); err != nil {
		t.Fatalf("removeFile: %v", err)
	}
	mustNotExist(t, path)

	if err := removeFile(path); err != nil {
		t.Errorf("removeFile of a missing file: %v", err)
	}
	if err := removeFile(filepath.Join(dir, "missing", "pear.gguf.part")); err != nil {
		t.Errorf("removeFile in a missing folder: %v", err)
	}

	// A folder that holds a file is not deleted, and that is an error.
	folder := filepath.Join(dir, "folder")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(folder, "file.txt")
	if err := os.WriteFile(inside, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeFile(folder); err == nil {
		t.Error("removeFile deleted a folder that holds a file")
	}
	mustHold(t, inside, []byte("kept"))
}

func TestRemoveTree(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "engine.spork-1.tmp")
	if err := os.MkdirAll(filepath.Join(root, "lib", "gpu"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pear-engine.exe", "lib/pear.dll", "lib/gpu/kernels.bin"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	beside := filepath.Join(dir, "engine.zip")
	if err := os.WriteFile(beside, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := removeTree(root); err != nil {
		t.Fatalf("removeTree: %v", err)
	}
	mustNotExist(t, root)
	mustHold(t, beside, []byte("archive"))
	if err := removeTree(root); err != nil {
		t.Errorf("removeTree of a missing folder: %v", err)
	}
}
