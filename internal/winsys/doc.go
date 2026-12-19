// Package winsys holds the Win32 calls that Spork makes. Each function is a
// thin binding: it makes the call and returns the error of the system. When to
// call and what a value means is policy, and policy belongs to the caller.
//
// Every function has a stub for other systems that returns ErrUnsupported, so
// the packages that use winsys compile and run their tests anywhere.
// ControlExclusive is the one function whose stub does nothing and returns
// nil, because the other systems refuse a second listener on the same address
// and port by themselves. The package imports nothing else from Spork.
package winsys

import "errors"

// ErrUnsupported is the error of a stub: the function needs Windows, and the
// program runs on another system.
var ErrUnsupported = errors.New("winsys: not supported on this system")
