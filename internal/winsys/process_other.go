//go:build !windows

package winsys

import "time"

// Processes returns ErrUnsupported.
func Processes() ([]ProcessEntry, error) {
	return nil, ErrUnsupported
}

// Process stands for an open process handle. No value of this type exists on
// this system, because OpenProcess always fails.
type Process struct{}

// OpenProcess returns ErrUnsupported.
func OpenProcess(pid uint32, access uint32) (*Process, error) {
	return nil, ErrUnsupported
}

// CreationTime returns ErrUnsupported.
func (p *Process) CreationTime() (int64, error) {
	return 0, ErrUnsupported
}

// Wait returns ErrUnsupported.
func (p *Process) Wait(timeout time.Duration) (bool, error) {
	return false, ErrUnsupported
}

// Exited returns ErrUnsupported.
func (p *Process) Exited() (bool, error) {
	return false, ErrUnsupported
}

// ExitCode returns ErrUnsupported.
func (p *Process) ExitCode() (uint32, error) {
	return 0, ErrUnsupported
}

// HasExitCode returns ErrUnsupported.
func (p *Process) HasExitCode() (bool, error) {
	return false, ErrUnsupported
}

// Terminate returns ErrUnsupported.
func (p *Process) Terminate(exitCode uint32) error {
	return ErrUnsupported
}

// Close returns ErrUnsupported.
func (p *Process) Close() error {
	return ErrUnsupported
}
