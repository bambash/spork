package fetch

import (
	"errors"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION. Package syscall does not
// name it.
const errSharingViolation syscall.Errno = 32

// heldByAnotherProgram reports whether a rename or a delete failed in the
// way it fails while another program has the file open. Windows reports a
// held target as "access denied" and a held source as a sharing violation.
//
// "Access denied" is also the error for a read-only target and for a target
// that is a folder. Those never go away, so the caller must give up after a
// while.
func heldByAnotherProgram(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.ERROR_ACCESS_DENIED || errno == errSharingViolation
}
