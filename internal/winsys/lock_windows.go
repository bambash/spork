package winsys

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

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
	// The file is shared for reading and writing, so that a second caller can
	// open it and fails at the lock, which gives the clear error. It is not
	// shared for deletion.
	handle, err := lockHandle(path,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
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

// lockHandle opens the file at path with the given access and sharing,
// creates it when there is none, and locks it. The caller owns the handle
// that it returns.
func lockHandle(path string, access, share uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("lock file %s: %w", path, err)
	}
	// No security attributes, so the handle is not inheritable.
	handle, err := windows.CreateFile(name,
		access,
		share,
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

// LockTransientFile takes an exclusive lock on the file at path, as LockFile
// does, and removes the file when it unlocks. It creates the file when there
// is none. The folder of path must exist. Use it for a lock file in a folder
// that must not collect files.
//
// LockTransientFile answers a live holder at once: when another holder has
// the file, the error is ErrLockHeld, without a wait. It waits up to 95 ms
// only for a file that its holder is removing, or that another program holds
// open. The lock lasts until unlock is called or the process ends. A process
// that ends without unlock leaves the file without a holder, and the next
// call takes it.
//
// The removal is safe against a second caller: a caller that opened the
// file before the holder removed it finds, after its lock, that path names
// no file or another file, and opens path again.
//
// The holder marks the file for removal and then closes it. Between the two,
// Windows refuses every open of the path with "Access is denied", with POSIX
// semantics too. A caller that meets this refusal waits a few milliseconds
// and tries again, at most transientTries times. When the file is still in
// removal after the last try, the error is ErrLockHeld. Another refusal,
// such as a folder that does not let the user create a file, returns its
// own error after the tries.
//
// The file is shared for deletion, so other programs can remove or rename
// it while it is held. The lock binds callers of LockTransientFile only. Do
// not lock one path with both LockFile and LockTransientFile.
//
// unlock can be called more than once. It releases the lock also when it
// cannot remove the file, and then returns that error.
func LockTransientFile(path string) (unlock func() error, err error) {
	return lockTransient(path, nil, time.Sleep)
}

// lockTransient is LockTransientFile. afterLock, when set, runs after each
// lock and before the check of the path. Tests replace the file in it.
// sleep waits between two tries.
func lockTransient(path string, afterLock func(), sleep func(time.Duration)) (func() error, error) {
	return retryTransient(path, sleep, func() (func() error, openFault, error) {
		handle, err := lockHandle(path,
			windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
		if err != nil {
			return nil, openFaultOf(path, err), err
		}
		if afterLock != nil {
			afterLock()
		}
		same, err := namesHandle(path, handle)
		if err != nil {
			_ = windows.CloseHandle(handle)
			return nil, faultFatal, fmt.Errorf("lock file %s: %w", path, err)
		}
		if !same {
			// The holder before removed the file after this open. The name
			// can belong to a new file with a holder of its own.
			_ = windows.CloseHandle(handle)
			return nil, faultReplaced, nil
		}
		return transientUnlock(path, handle), faultNone, nil
	})
}

// openFaultOf says what the error of lockHandle on the file at path means
// for the next try.
func openFaultOf(path string, err error) openFault {
	switch {
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
		return faultBusy
	case errors.Is(err, windows.ERROR_ACCESS_DENIED), errors.Is(err, windows.ERROR_DELETE_PENDING):
		if inRemoval(path) {
			return faultPending
		}
		return faultRefused
	default:
		return faultFatal
	}
}

// inRemoval reports whether the file at path is marked for removal and still
// open. Such a file refuses every open, also one that asks for its
// attributes only and shares everything. A file or a folder that a
// permission closes to this user still gives its attributes, when the
// folder above lets the user list it.
func inRemoval(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	// Backup semantics let the open succeed on a folder, so a folder at path
	// is not taken for a file in removal.
	probe, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		_ = windows.CloseHandle(probe)
		return false
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_DELETE_PENDING)
}

// namesHandle reports whether path names the file that handle has open.
func namesHandle(path string, handle windows.Handle) (bool, error) {
	var held, named windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &held); err != nil {
		return false, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	// Attributes only, and every sharing mode, so the open works beside
	// every holder.
	other, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	switch {
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND), errors.Is(err, windows.ERROR_ACCESS_DENIED), errors.Is(err, windows.ERROR_DELETE_PENDING):
		return false, nil
	case err != nil:
		return false, err
	}
	defer func() { _ = windows.CloseHandle(other) }()
	if err := windows.GetFileInformationByHandle(other, &named); err != nil {
		return false, err
	}
	return held.VolumeSerialNumber == named.VolumeSerialNumber &&
		held.FileIndexHigh == named.FileIndexHigh &&
		held.FileIndexLow == named.FileIndexLow, nil
}

// transientUnlock returns the unlock function of LockTransientFile.
func transientUnlock(path string, handle windows.Handle) func() error {
	var once sync.Once
	var unlockErr error
	return func() error {
		once.Do(func() {
			// The file goes while the lock is held, so no caller can lock
			// it after this and take it for the current file.
			removeErr := markDeleted(handle)
			var start windows.Overlapped
			err := windows.UnlockFileEx(handle, 0, allBytes, allBytes, &start)
			if closeErr := windows.CloseHandle(handle); err == nil {
				err = closeErr
			}
			if err = errors.Join(removeErr, err); err != nil {
				unlockErr = fmt.Errorf("unlock file %s: %w", path, err)
			}
		})
		return unlockErr
	}
}

// markDeleted marks the file that handle has open for removal. The POSIX
// form removes the name when this handle closes, also while another handle
// has the file open. Not every file system has it; the plain form removes
// the name when the last handle closes. Until the name goes, Windows refuses
// every open of it.
func markDeleted(handle windows.Handle) error {
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS)
	err := windows.SetFileInformationByHandle(handle, windows.FileDispositionInfoEx,
		(*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
	if err == nil {
		return nil
	}
	// FILE_DISPOSITION_INFO holds one BOOLEAN.
	deleteFile := byte(1)
	if plainErr := windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &deleteFile, 1); plainErr != nil {
		return fmt.Errorf("remove: %w", errors.Join(err, plainErr))
	}
	return nil
}
