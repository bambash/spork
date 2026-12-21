package winsys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// holdInRemoval creates the file at path, marks it for removal as the unlock
// of LockTransientFile does, and keeps it open: the moment between the mark
// and the close of a holder. The returned function closes the file, which
// removes its name. The test cleanup closes it too.
func holdInRemoval(t *testing.T, path string) (closeFile func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name,
		windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("create the file: %v", err)
	}
	if err := markDeleted(handle); err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("mark the file for removal: %v", err)
	}
	var once sync.Once
	closeFile = func() { once.Do(func() { _ = windows.CloseHandle(handle) }) }
	t.Cleanup(closeFile)
	return closeFile
}

// A holder between the mark for removal and the close makes every open of
// the path fail with "Access is denied". The next caller must wait and then
// take the lock.
func TestLockTransientFileWaitsForAHolderInRemoval(t *testing.T) {
	path := lockPath(t)
	closeFile := holdInRemoval(t, path)
	var waits []time.Duration
	sleep := func(d time.Duration) {
		waits = append(waits, d)
		if len(waits) == 2 {
			closeFile()
		}
	}
	unlock, err := lockTransient(path, nil, sleep)
	if err != nil {
		t.Fatalf("lockTransient after the holder closed its file: %v", err)
	}
	if want := []time.Duration{time.Millisecond, 2 * time.Millisecond}; !slices.Equal(waits, want) {
		t.Errorf("waits = %v, want %v", waits, want)
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat after the unlock: %v, want the file gone", err)
	}
}

// A holder that stays between the mark and the close for every try still
// holds the lock. The caller gets ErrLockHeld, not "Access is denied".
func TestLockTransientFileReportsAHolderStuckInRemovalAsHeld(t *testing.T) {
	path := lockPath(t)
	holdInRemoval(t, path)
	waits := 0
	unlock, err := lockTransient(path, nil, func(time.Duration) { waits++ })
	if err == nil {
		_ = unlock()
		t.Fatal("lockTransient on a file in removal: no error")
	}
	if !errors.Is(err, ErrLockHeld) {
		t.Errorf("error = %v, want ErrLockHeld", err)
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_DELETE_PENDING) {
		t.Errorf("error = %v, want it to keep the error of the open", err)
	}
	if waits != transientTries-1 {
		t.Errorf("waits = %d, want %d", waits, transientTries-1)
	}
}

// A refusal that is not a removal reaches the caller with its own error and
// without a wait. A folder at path is one: Windows refuses to open it as a
// file with "Access is denied".
func TestLockTransientFileOnAFolderFailsWithItsError(t *testing.T) {
	path := t.TempDir()
	waits := 0
	unlock, err := lockTransient(path, nil, func(time.Duration) { waits++ })
	if err == nil {
		_ = unlock()
		t.Fatal("lockTransient on a folder: no error")
	}
	if errors.Is(err, ErrLockHeld) {
		t.Errorf("error = %v, which says that the lock is held", err)
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("error = %v, want Access is denied", err)
	}
	if waits != 0 {
		t.Errorf("waits = %d, want none", waits)
	}
}

func TestOpenFaultOf(t *testing.T) {
	denied := fmt.Errorf("lock file: open: %w", windows.ERROR_ACCESS_DENIED)
	tests := []struct {
		name  string
		setup func(t *testing.T, path string)
		err   error
		want  openFault
	}{
		{name: "denied, file in removal", setup: func(t *testing.T, path string) { holdInRemoval(t, path) }, err: denied, want: faultPending},
		{name: "delete pending, file in removal", setup: func(t *testing.T, path string) { holdInRemoval(t, path) }, err: fmt.Errorf("open: %w", windows.ERROR_DELETE_PENDING), want: faultPending},
		{name: "denied, no file", err: denied, want: faultRefused},
		{name: "denied, plain file", setup: func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, err: denied, want: faultRefused},
		{name: "denied, folder", setup: func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, err: denied, want: faultRefused},
		{name: "sharing violation", err: fmt.Errorf("open: %w", windows.ERROR_SHARING_VIOLATION), want: faultBusy},
		{name: "lock held", err: fmt.Errorf("lock file: %w", ErrLockHeld), want: faultFatal},
		{name: "no folder", err: fmt.Errorf("open: %w", windows.ERROR_PATH_NOT_FOUND), want: faultFatal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := lockPath(t)
			if tt.setup != nil {
				tt.setup(t, path)
			}
			if got := openFaultOf(path, tt.err); got != tt.want {
				t.Errorf("openFaultOf(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}
