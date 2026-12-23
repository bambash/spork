package winsys

import "errors"

// ErrProcessNotFound is the error of OpenProcess when no process has the
// given ID.
var ErrProcessNotFound = errors.New("winsys: no process has this ID")

// ErrProcessDenied is the error of OpenProcess when Windows does not let the
// caller open the process for the given access rights.
var ErrProcessDenied = errors.New("winsys: access to the process is denied")

// ProcessEntry is one process in a snapshot of the process table.
type ProcessEntry struct {
	// PID is the process ID.
	PID uint32
	// ParentPID is the ID of the process that created this one. Windows never
	// updates it: the creator can be gone, and its ID can belong to a newer
	// process.
	ParentPID uint32
	// Exe is the file name of the program, without the folder.
	Exe string
}

// Access rights for OpenProcess. Combine them with the | operator.
const (
	// ProcessTerminate allows Terminate.
	ProcessTerminate uint32 = 0x0001
	// ProcessQueryLimited allows CreationTime, ExitCode, HasExitCode and
	// WorkingSetBytes.
	ProcessQueryLimited uint32 = 0x1000
	// ProcessSynchronize allows Wait and Exited.
	ProcessSynchronize uint32 = 0x00100000
)

// Process creation flags, for the CreationFlags field of syscall.SysProcAttr.
const (
	// DetachedProcess starts a console program with no console at all.
	DetachedProcess uint32 = 0x00000008
	// CreateNewProcessGroup makes the new process the root of a process
	// group. The ID of the group is the ID of the process. The process gets
	// no CTRL+C event, but it gets a break event that is sent to its group.
	CreateNewProcessGroup uint32 = 0x00000200
	// CreateBreakawayFromJob keeps the new process out of the jobs of its
	// creator. The start fails with "access denied" when a job does not
	// allow that.
	CreateBreakawayFromJob uint32 = 0x01000000
	// CreateNoWindow gives a console program a console that has no window.
	CreateNoWindow uint32 = 0x08000000
)
