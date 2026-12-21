//go:build !windows

package winsys

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
)

// lockFileMode is the mode of a lock file that LockFile creates. Nobody but
// the owner has a reason to open it.
const lockFileMode = 0o600

// LockFile takes an exclusive lock on the file at path and returns the
// function that releases it. It creates the file when there is none. The
// folder of path must exist.
//
// It is not a stub that returns ErrUnsupported: it locks with flock, so the
// code that needs one holder for a file is the same on every system.
//
// LockFile does not wait. When the file is locked already, the error is
// ErrLockHeld. That holds for a lock of another process and for a lock of an
// earlier call in this process: the lock belongs to one open file.
//
// The lock lasts until unlock is called or the process ends, whichever comes
// first. The system also releases the lock of a process that was ended by
// force. A program that the holder starts does not get the open file, so
// the lock never outlives its holder.
//
// The file stays after the unlock, and it has no content. A holder that
// removed it would let a second process lock a new file of the same name.
// The lock is advisory on this system: it stops another caller of LockFile,
// and it does not stop a program that removes or replaces the file.
//
// unlock can be called more than once.
func LockFile(path string) (unlock func() error, err error) {
	fd, err := lockDescriptor(path)
	if err != nil {
		return nil, err
	}
	var once sync.Once
	var unlockErr error
	return func() error {
		once.Do(func() {
			_, err := retryInterrupted(func() (int, error) {
				return 0, syscall.Flock(fd, syscall.LOCK_UN)
			})
			// A close is not tried again after an interrupt: the system
			// has given the descriptor back already.
			if closeErr := syscall.Close(fd); err == nil && !errors.Is(closeErr, syscall.EINTR) {
				err = closeErr
			}
			if err != nil {
				unlockErr = fmt.Errorf("unlock file %s: %w", path, err)
			}
		})
		return unlockErr
	}, nil
}

// lockDescriptor opens the file at path, creates it when there is none, and
// locks it. The caller owns the descriptor that it returns.
func lockDescriptor(path string) (int, error) {
	// The system closes the descriptor when the process starts another
	// program.
	fd, err := retryInterrupted(func() (int, error) {
		return syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC, lockFileMode)
	})
	if err != nil {
		return 0, fmt.Errorf("lock file %s: open: %w", path, err)
	}
	_, err = retryInterrupted(func() (int, error) {
		return 0, syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
	})
	if err != nil {
		_ = syscall.Close(fd)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return 0, fmt.Errorf("lock file %s: %w", path, ErrLockHeld)
		}
		return 0, fmt.Errorf("lock file %s: %w", path, err)
	}
	return fd, nil
}

// LockTransientFile takes an exclusive lock on the file at path, as LockFile
// does, and removes the file when it unlocks. It creates the file when there
// is none. The folder of path must exist. Use it for a lock file in a folder
// that must not collect files.
//
// LockTransientFile does not wait. When another holder has the file, the
// error is ErrLockHeld. The lock lasts until unlock is called or the process
// ends. A process that ends without unlock leaves the file without a holder,
// and the next call takes it.
//
// The removal is safe against a second caller: a caller that opened the
// file before the holder removed it finds, after its lock, that path names
// no file or another file, and opens path again.
//
// The lock binds callers of LockTransientFile only. Do not lock one path
// with both LockFile and LockTransientFile.
//
// unlock can be called more than once. It releases the lock also when it
// cannot remove the file, and then returns that error.
func LockTransientFile(path string) (unlock func() error, err error) {
	return lockTransient(path, nil, time.Sleep)
}

// lockTransient is LockTransientFile. afterLock, when set, runs after each
// lock and before the check of the path. Tests replace the file in it.
// sleep waits between two tries. On this system no try waits: the system
// removes the name at once and refuses no open of a removed file.
func lockTransient(path string, afterLock func(), sleep func(time.Duration)) (func() error, error) {
	return retryTransient(path, sleep, func() (func() error, openFault, error) {
		fd, err := lockDescriptor(path)
		if err != nil {
			return nil, faultFatal, err
		}
		if afterLock != nil {
			afterLock()
		}
		same, err := namesDescriptor(path, fd)
		if err != nil {
			_ = syscall.Close(fd)
			return nil, faultFatal, fmt.Errorf("lock file %s: %w", path, err)
		}
		if !same {
			// The holder before removed the file after this open. The name
			// can belong to a new file with a holder of its own.
			_ = syscall.Close(fd)
			return nil, faultReplaced, nil
		}
		return transientUnlock(path, fd), faultNone, nil
	})
}

// namesDescriptor reports whether path names the file that fd has open.
func namesDescriptor(path string, fd int) (bool, error) {
	var held, named syscall.Stat_t
	if _, err := retryInterrupted(func() (int, error) { return 0, syscall.Fstat(fd, &held) }); err != nil {
		return false, err
	}
	_, err := retryInterrupted(func() (int, error) { return 0, syscall.Stat(path, &named) })
	if errors.Is(err, syscall.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return held.Dev == named.Dev && held.Ino == named.Ino, nil
}

// transientUnlock returns the unlock function of LockTransientFile.
func transientUnlock(path string, fd int) func() error {
	var once sync.Once
	var unlockErr error
	return func() error {
		once.Do(func() {
			// The file goes while the lock is held, so no caller can lock
			// it after this and take it for the current file.
			_, removeErr := retryInterrupted(func() (int, error) { return 0, syscall.Unlink(path) })
			if errors.Is(removeErr, syscall.ENOENT) {
				removeErr = nil
			}
			if removeErr != nil {
				removeErr = fmt.Errorf("remove: %w", removeErr)
			}
			_, err := retryInterrupted(func() (int, error) {
				return 0, syscall.Flock(fd, syscall.LOCK_UN)
			})
			if closeErr := syscall.Close(fd); err == nil && !errors.Is(closeErr, syscall.EINTR) {
				err = closeErr
			}
			if err = errors.Join(removeErr, err); err != nil {
				unlockErr = fmt.Errorf("unlock file %s: %w", path, err)
			}
		})
		return unlockErr
	}
}

// retryInterrupted makes a system call again while a signal interrupts it.
func retryInterrupted(call func() (int, error)) (int, error) {
	for {
		n, err := call()
		if !errors.Is(err, syscall.EINTR) {
			return n, err
		}
	}
}
