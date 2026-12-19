package winsys

import (
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sys/windows"
)

// allBytes is the largest value of one half of a lock range. The two halves
// together cover every byte that a file can hold.
const allBytes = ^uint32(0)

// LockFile takes an exclusive lock on the file at path and returns the
// function that releases it. It creates the file when there is none. The
// folder of path must exist.
//
// LockFile does not wait. When the file is locked already, the error is
// ErrLockHeld. That holds for a lock of another process and for a lock of an
// earlier call in this process: the lock belongs to one open handle.
//
// The lock lasts until unlock is called or the process ends, whichever comes
// first. Windows also releases the lock of a process that was ended by
// force. No process that the holder starts gets the handle, so the lock
// never outlives its holder.
//
// The file stays after the unlock, and it has no content. A holder that
// removed it would let a second process lock a new file of the same name.
// While the lock is held, Windows lets no other program read, write, remove
// or rename the file.
//
// unlock can be called more than once.
func LockFile(path string) (unlock func() error, err error) {
	handle, err := lockHandle(path)
	if err != nil {
		return nil, err
	}
	var once sync.Once
	var unlockErr error
	return func() error {
		once.Do(func() {
			// Microsoft documents that Windows frees the locks of a closed
			// handle at a time of its own. The explicit call frees them
			// before the handle closes.
			var start windows.Overlapped
			err := windows.UnlockFileEx(handle, 0, allBytes, allBytes, &start)
			if closeErr := windows.CloseHandle(handle); err == nil {
				err = closeErr
			}
			if err != nil {
				unlockErr = fmt.Errorf("unlock file %s: %w", path, err)
			}
		})
		return unlockErr
	}, nil
}

// lockHandle opens the file at path, creates it when there is none, and
// locks it. The caller owns the handle that it returns.
func lockHandle(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("lock file %s: %w", path, err)
	}
	// No security attributes, so the handle is not inheritable. The file is
	// shared for reading and writing, so that a second caller can open it
	// and fails at the lock, which gives the clear error. It is not shared
	// for deletion.
	handle, err := windows.CreateFile(name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0)
	if err != nil {
		return 0, fmt.Errorf("lock file %s: open: %w", path, err)
	}
	// LockFileEx needs the structure also for a handle without overlapped
	// I/O. It holds the offset of the range, which is zero.
	var start windows.Overlapped
	err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, allBytes, allBytes, &start)
	if err != nil {
		_ = windows.CloseHandle(handle)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return 0, fmt.Errorf("lock file %s: %w", path, ErrLockHeld)
		}
		return 0, fmt.Errorf("lock file %s: %w", path, err)
	}
	return handle, nil
}
