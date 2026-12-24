// Package winsys holds the Win32 calls that Spork makes. Each function is a
// thin binding: it makes the call and returns the error of the system. When to
// call and what a value means is policy, and policy belongs to the caller.
//
// Every function has a stub for other systems that returns ErrUnsupported, so
// the packages that use winsys compile and run their tests anywhere.
// Three functions are not stubs on other systems. ControlExclusive does nothing
// and returns nil there, because the other systems refuse a second listener on
// the same address and port by themselves. LockFile and LockTransientFile lock
// with flock there, so the code that needs one holder for a file is the same
// everywhere. The
// package imports nothing else from Spork.
//
// Memory, DiskFreeSpace and ConsoleSize read Linux as well as Windows. Their
// stubs cover the other systems only.
package winsys

import "errors"

// ErrUnsupported is the error of a stub: the function needs Windows, and the
// program runs on another system.
var ErrUnsupported = errors.New("winsys: not supported on this system")
