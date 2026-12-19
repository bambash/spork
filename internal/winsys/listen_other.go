//go:build !windows

package winsys

import "syscall"

// ControlExclusive does nothing and returns nil. It is made for the Control
// field of a net.ListenConfig, so that the same code makes a listener on
// every system.
//
// It is not a stub that returns ErrUnsupported: a listener that is made with
// it works. The function has work to do on Windows only, where a second
// socket can take the address and port of a listener that did not ask for
// exclusive use. On Linux, the system refuses a second listener on the same
// address and port by default.
func ControlExclusive(network, address string, c syscall.RawConn) error {
	return nil
}
