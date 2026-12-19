package winsys

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Libraries of Windows that hold the calls of this package. kernel32 is
// declared with the console calls.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	powrprof = windows.NewLazySystemDLL("powrprof.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")
)

// A call that takes a pointer goes through LazyProc.Call directly, with the
// conversion to uintptr inside the argument list. Only there does Go keep the
// pointed-to value alive and in place until the call returns. A helper in
// between would lose that, so the helpers below take results and not
// arguments.

// errNoErrorCode is the error of a call that failed and set no error code.
var errNoErrorCode = errors.New("the call failed and set no error code")

// findProcs looks up the procedures and returns the first failure.
// LazyProc.Call panics for a procedure that Windows does not have, so every
// binding looks up its procedures first.
func findProcs(procs ...*windows.LazyProc) error {
	for _, proc := range procs {
		if err := proc.Find(); err != nil {
			return err
		}
	}
	return nil
}

// succeeded reports whether a call that returns a Win32 BOOL succeeded. A
// BOOL has 32 bits. The register that carries it has more, and Windows does
// not define the rest.
func succeeded(result uintptr) bool {
	return uint32(result) != 0
}

// lastError returns the error of a call that reported a failure. callErr is
// the last-error value that LazyProc.Call returns. It is never nil, and it is
// ERROR_SUCCESS when the call set no error code.
func lastError(callErr error) error {
	if callErr == nil || errors.Is(callErr, windows.ERROR_SUCCESS) {
		return errNoErrorCode
	}
	return callErr
}

// codeError turns the result of a call that returns a Win32 error code into
// an error. The code has 32 bits, and zero means success.
func codeError(result uintptr) error {
	if code := uint32(result); code != 0 {
		return windows.Errno(code)
	}
	return nil
}
