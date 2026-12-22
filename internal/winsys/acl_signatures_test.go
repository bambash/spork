package winsys

import "os"

// The signature of every exported function of the access list bindings.
//
// This file has no build constraint, so it compiles against the Windows code
// and against the code for other systems. When a function is missing on one
// side, or has another signature there, the tests of that side do not
// compile.
var (
	_ func(string) error               = MkdirOwnerOnly
	_ func(string) (*os.File, error)   = CreateOwnerOnly
	_ func(string) error               = ProtectOwnerOnly
	_ func(string) (AccessList, error) = Access
	_ func(string) (bool, error)       = KeepsAccessLists
	_ func(string) (bool, error)       = IsReparsePoint
	_ func(string) (string, error)     = AccessText
	_ func(string, string) error       = RestoreAccess
	_ func(AccessList) bool            = AccessList.OwnerOnly
	_ func(AccessList) bool            = AccessList.OwnedByTrusted
	_ func(AccessList) bool            = AccessList.InheritsOwnerOnly
)
