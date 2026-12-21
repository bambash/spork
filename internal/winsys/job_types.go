package winsys

import (
	"errors"
	"fmt"
	"strings"
)

// ErrJobExists is the error of CreateJob when a job with the name exists
// already.
var ErrJobExists = errors.New("winsys: a job with this name exists already")

// ErrJobNotFound is the error of OpenJob when no job has the name. Windows
// removes a name when its last handle closes, so the job of a name that no
// process holds a handle to is not found.
var ErrJobNotFound = errors.New("winsys: no job has this name")

// ErrJobName is the error of CreateJob and OpenJob for a name of another form
// than the form of ValidJobName. The call makes no system call then.
var ErrJobName = errors.New("winsys: the job name is not of the form spork-group-<32 lowercase hex digits>")

// ErrJobClosed is the error of a method on a zero Job, or on a Job whose handle
// is closed. The method makes no system call then.
var ErrJobClosed = errors.New("winsys: the job handle is closed or was never opened")

// ErrJobNotOwned is the error of Terminate on a job that OpenJob opened. Only
// the job that CreateJob made can be ended through its handle.
var ErrJobNotOwned = errors.New("winsys: the job was opened by name, so it cannot be ended here")

// closedJob returns ErrJobClosed with what the method was doing.
func closedJob(doing string) error {
	return fmt.Errorf("%s: %w", doing, ErrJobClosed)
}

// Prefix and length of the name of a job. The name is the prefix and the
// digits of 128 random bits.
const (
	jobNamePrefix    = "spork-group-"
	jobNameDigits    = 32
	jobNameHexDigits = "0123456789abcdef"
)

// ValidJobName reports whether name has the form of a job name: the prefix
// spork-group- and 32 lowercase hexadecimal digits. The form has no path
// separator and no namespace, so a name of this form always names a job in the
// session namespace of the caller, and never an object of another kind.
func ValidJobName(name string) bool {
	if len(name) != len(jobNamePrefix)+jobNameDigits || name[:len(jobNamePrefix)] != jobNamePrefix {
		return false
	}
	for i := len(jobNamePrefix); i < len(name); i++ {
		c := name[i]
		if !strings.ContainsRune(jobNameHexDigits, rune(c)) {
			return false
		}
	}
	return true
}

// Process creation flags and access rights for the calls of a job. Combine
// them with the | operator.
const (
	// CreateSuspended starts the process with its first thread suspended. The
	// process runs no code until a thread is resumed, so Job.Assign can put it
	// in the job first.
	CreateSuspended uint32 = 0x00000004
	// ProcessSetQuota is the right that AssignProcessToJobObject needs on the
	// process. Job.Assign also asks for ProcessTerminate.
	ProcessSetQuota uint32 = 0x00000100
)
