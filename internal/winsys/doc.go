// Package winsys holds the Win32 calls that Spork makes. Each function is a
// thin binding: it makes the call and returns the error of the system. When to
// call and what a value means is policy, and policy belongs to the caller.
//
// Every function has a stub for other systems that returns ErrUnsupported, so
// the packages that use winsys compile and run their tests anywhere. The
// package imports nothing else from Spork.
package winsys

import "errors"

// ErrUnsupported is the error of every function on a system that is not
// Windows.
var ErrUnsupported = errors.New("winsys: not supported on this system")
