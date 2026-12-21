package winsys

import (
	"fmt"
	"time"
)

// openFault says what one try of LockTransientFile found when it did not
// take the lock, and so what the next try does.
type openFault int

const (
	// faultNone means that the try took the lock.
	faultNone openFault = iota
	// faultFatal means that the error goes to the caller at once.
	// ErrLockHeld is one such error.
	faultFatal
	// faultReplaced means that the try locked a file that the path no longer
	// names. The next try opens the path again at once.
	faultReplaced
	// faultPending means that the file is marked for removal and its holder
	// has not closed it yet. Windows refuses every open of the path in that
	// moment. The next try waits, so the holder can close the file.
	faultPending
	// faultBusy means that another program has the file open and does not
	// share its removal, such as a virus scanner that reads a new file. The
	// next try waits.
	faultBusy
	// faultRefused means that the open was refused and the path names no
	// file in removal. The next try opens the path again at once. When every
	// try ends so, the refusal is a real one, such as a folder that does not
	// let this user create a file.
	faultRefused
)

const (
	// transientFirstWait is the wait after the first try that found the
	// file in removal or busy. Each later wait doubles, up to
	// transientMaxWait. With transientTries tries, the waits come to 95 ms
	// at most.
	transientFirstWait = time.Millisecond
	// transientMaxWait is the longest wait between two tries.
	transientMaxWait = 32 * time.Millisecond
)

// transientWait is the wait after the try with the number try, counted from
// zero, that ended in fault.
func transientWait(fault openFault, try int) time.Duration {
	if fault != faultPending && fault != faultBusy {
		return 0
	}
	return min(transientFirstWait<<try, transientMaxWait)
}

// retryTransient runs attempt up to transientTries times and returns the
// unlock function of the first try that takes the lock. sleep waits between
// two tries.
//
// When the last try finds the file replaced or in removal, the error is
// ErrLockHeld: another holder has the file, or is about to give it up. When
// the last try ends in a refusal or a busy file, the error is the one of
// that try, so a real permission problem reaches the caller.
func retryTransient(path string, sleep func(time.Duration), attempt func() (func() error, openFault, error)) (func() error, error) {
	var fault openFault
	var err error
	for try := range transientTries {
		var unlock func() error
		unlock, fault, err = attempt()
		switch fault {
		case faultNone:
			return unlock, nil
		case faultFatal:
			return nil, err
		}
		if try < transientTries-1 {
			if wait := transientWait(fault, try); wait > 0 {
				sleep(wait)
			}
		}
	}
	switch fault {
	case faultReplaced:
		return nil, fmt.Errorf("lock file %s: the file was replaced %d times: %w", path, transientTries, ErrLockHeld)
	case faultPending:
		// err already names the path.
		return nil, fmt.Errorf("the file was still in removal after %d tries: %w: %w", transientTries, ErrLockHeld, err)
	default:
		return nil, err
	}
}
