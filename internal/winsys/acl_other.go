//go:build !windows

package winsys

import "os"

// MkdirOwnerOnly returns ErrUnsupported. On this system the mode of a new
// folder does the work.
func MkdirOwnerOnly(path string) error {
	return ErrUnsupported
}

// CreateOwnerOnly returns ErrUnsupported. On this system the mode of a new
// file does the work.
func CreateOwnerOnly(path string) (*os.File, error) {
	return nil, ErrUnsupported
}

// ProtectOwnerOnly returns ErrUnsupported.
func ProtectOwnerOnly(path string) error {
	return ErrUnsupported
}

// Access returns ErrUnsupported.
func Access(path string) (AccessList, error) {
	return AccessList{}, ErrUnsupported
}

// KeepsAccessLists returns ErrUnsupported.
func KeepsAccessLists(path string) (bool, error) {
	return false, ErrUnsupported
}

// IsReparsePoint returns ErrUnsupported.
func IsReparsePoint(path string) (bool, error) {
	return false, ErrUnsupported
}
