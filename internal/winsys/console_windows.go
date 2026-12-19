package winsys

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// Console calls of kernel32 that golang.org/x/sys/windows does not wrap. The
// library and the procedures load on first use.
var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procFreeConsole   = kernel32.NewProc("FreeConsole")
)

// callBool calls a procedure that returns a Win32 BOOL, and turns a false
// result into the last error of the thread.
func callBool(proc *windows.LazyProc, args ...uintptr) error {
	if err := proc.Find(); err != nil {
		return err
	}
	result, _, err := proc.Call(args...)
	if result != 0 {
		return nil
	}
	if errors.Is(err, windows.ERROR_SUCCESS) {
		// The call failed and set no error code.
		return windows.ERROR_INVALID_FUNCTION
	}
	return err
}

// FreeConsole detaches the calling process from its console. A process can
// be attached to one console only, so call it before AttachConsole. It fails
// when the process has no console.
func FreeConsole() error {
	if err := callBool(procFreeConsole); err != nil {
		return fmt.Errorf("free console: %w", err)
	}
	return nil
}

// AttachConsole attaches the calling process to the console of the process
// pid. It fails when the calling process has a console already, when the
// process pid has no console, and when no process has this ID.
//
// The call changes the console of the whole calling process. Use it in a
// helper process that has no other work.
func AttachConsole(pid uint32) error {
	if err := callBool(procAttachConsole, uintptr(pid)); err != nil {
		return fmt.Errorf("attach console of process %d: %w", pid, err)
	}
	return nil
}

// SendConsoleBreak sends a CTRL+BREAK event to the processes of a process
// group that share the console of the calling process. group must be the ID
// of a process that was started with CreateNewProcessGroup and is on that
// console.
//
// For the ID of a process on that console that leads no group, the result
// depends on the parent of the process. When the parent is on the console
// too, Windows reports no error and sends the event to every process on the
// console. When it is not, the call fails and no process gets the event.
func SendConsoleBreak(group uint32) error {
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, group); err != nil {
		return fmt.Errorf("send break event to process group %d: %w", group, err)
	}
	return nil
}
