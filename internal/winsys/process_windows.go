package winsys

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Processes returns a snapshot of the process table: every process with the
// ID of its creator. The snapshot holds no creation times, and it is out of
// date as soon as it is made. Read the creation time of a process through
// OpenProcess before you trust an ID from it.
func Processes() ([]ProcessEntry, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create process snapshot: %w", err)
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, fmt.Errorf("read process snapshot: %w", err)
	}
	var entries []ProcessEntry
	for {
		entries = append(entries, ProcessEntry{
			PID:       entry.ProcessID,
			ParentPID: entry.ParentProcessID,
			Exe:       windows.UTF16ToString(entry.ExeFile[:]),
		})
		err := windows.Process32Next(snapshot, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read process snapshot: %w", err)
		}
	}
}

// Process is an open handle to a process. While the handle is open, Windows
// gives the process ID to no other process, also after the process has ended.
// So every call on one Process is about the same process. Call Close when the
// handle is not needed any more.
type Process struct {
	handle windows.Handle
}

// OpenProcess opens the process with the given ID for the given access
// rights. The error is ErrProcessNotFound when no process has the ID, and
// ErrProcessDenied when Windows does not let the caller open the process for
// these rights. Windows ignores the two lowest bits of the ID.
func OpenProcess(pid uint32, access uint32) (*Process, error) {
	handle, err := windows.OpenProcess(access, false, pid)
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return nil, fmt.Errorf("open process %d: %w", pid, ErrProcessNotFound)
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, fmt.Errorf("open process %d: %w", pid, ErrProcessDenied)
	case err != nil:
		return nil, fmt.Errorf("open process %d: %w", pid, err)
	}
	return &Process{handle: handle}, nil
}

// CreationTime returns the time the process was created, as Windows stores
// it: the number of 100-nanosecond steps since 1601-01-01 UTC. The value
// never changes for one process. It needs ProcessQueryLimited.
func (p *Process) CreationTime() (int64, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(p.handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, fmt.Errorf("read process times: %w", err)
	}
	return int64(creation.HighDateTime)<<32 | int64(creation.LowDateTime), nil
}

// Wait waits until the process has ended or the timeout has passed, and
// reports whether the process has ended. A timeout of zero only looks. It
// needs ProcessSynchronize.
func (p *Process) Wait(timeout time.Duration) (bool, error) {
	// Round up, so that a short timeout does not become a busy loop.
	ms := int64((timeout + time.Millisecond - 1) / time.Millisecond)
	if ms < 0 {
		ms = 0
	}
	// The largest value means "no timeout" to Windows.
	if ms >= windows.INFINITE {
		ms = windows.INFINITE - 1
	}
	event, err := windows.WaitForSingleObject(p.handle, uint32(ms))
	switch event {
	case windows.WAIT_OBJECT_0:
		return true, nil
	case uint32(windows.WAIT_TIMEOUT):
		return false, nil
	default:
		return false, fmt.Errorf("wait for process: %w", err)
	}
}

// Exited reports whether the process has ended. It needs ProcessSynchronize.
func (p *Process) Exited() (bool, error) {
	return p.Wait(0)
}

// ExitCode returns the exit code of a process that has ended. For a process
// that still runs Windows gives 259, which a program can also return, so call
// Exited first. It needs ProcessQueryLimited.
func (p *Process) ExitCode() (uint32, error) {
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return 0, fmt.Errorf("read process exit code: %w", err)
	}
	return code, nil
}

// stillActive is the exit code that Windows gives for a process that has no
// exit code yet.
const stillActive = 259

// HasExitCode reports whether Windows has set the exit code of the process.
// It needs ProcessQueryLimited only, so it also works on a handle that cannot
// wait.
//
// Windows sets the exit code when the end of the process begins. The process
// can hold its memory and its files for some time after that: Exited tells
// when the end is complete. A process that ended with the exit code 259
// reads as a process without an exit code.
func (p *Process) HasExitCode() (bool, error) {
	code, err := p.ExitCode()
	if err != nil {
		return false, err
	}
	return code != stillActive, nil
}

// Terminate ends the process at once and without telling it. exitCode
// becomes the exit code of the process. The process ends a short time after
// the call returns: use Wait. Windows refuses with "access denied" when the
// process has ended already. It needs ProcessTerminate.
func (p *Process) Terminate(exitCode uint32) error {
	if err := windows.TerminateProcess(p.handle, exitCode); err != nil {
		return fmt.Errorf("terminate process: %w", err)
	}
	return nil
}

// Close closes the handle. The process itself is not changed. A second call
// does nothing.
func (p *Process) Close() error {
	if p.handle == 0 {
		return nil
	}
	handle := p.handle
	p.handle = 0
	if err := windows.CloseHandle(handle); err != nil {
		return fmt.Errorf("close process handle: %w", err)
	}
	return nil
}
