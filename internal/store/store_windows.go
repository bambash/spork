package store

import (
	"errors"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION. Package syscall does not
// name it.
const errSharingViolation syscall.Errno = 32

// errLockViolation is ERROR_LOCK_VIOLATION: another program has locked a part
// of the file. Package syscall does not name it.
const errLockViolation syscall.Errno = 33

// heldByAnotherProgram reports whether a rename or a read failed in the way it
// fails while another program has one of the files open. Windows reports a
// held target of a rename as "access denied", and a held source or a held file
// of a read as a sharing violation or a lock violation.
//
// "Access denied" is also the error for a read-only target and for a target
// that is a folder, and it can be a missing right. Those never go away, so the
// caller must give up after a while.
func heldByAnotherProgram(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.ERROR_ACCESS_DENIED || errno == errSharingViolation || errno == errLockViolation
}
