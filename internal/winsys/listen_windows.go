package winsys

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/windows"
)

// soExclusiveAddrUse is the socket option SO_EXCLUSIVEADDRUSE. The Windows
// header defines it as the complement of SO_REUSEADDR.
const soExclusiveAddrUse = ^windows.SO_REUSEADDR

// ControlExclusive makes a listener the only holder of its address and port.
// It is made for the Control field of a net.ListenConfig.
//
// It sets SO_EXCLUSIVEADDRUSE on the socket before the bind. Windows then
// refuses every other socket that asks for the same address and port, also a
// socket that sets SO_REUSEADDR.
//
// Without the option, the answer of Windows depends on its version, on the
// accounts of the two programs and on the two addresses. Microsoft documents
// a case that current Windows allows: while a listener holds a port on all
// addresses, another program of the same user can bind the same port on one
// address of the machine. Windows does not define which of the two sockets
// then gets a connection, so the other program can take traffic that was
// meant for the listener.
//
// Microsoft documents two limits of the option. The first: a listener on one
// address of the machine does not stop a socket that binds the same port on
// all addresses. That socket gets no traffic of the address of the listener.
//
// The second limit is documented and was not seen. After the listener is
// closed, Windows can keep the address and port taken until the connections
// that the listener accepted have ended, so a new listener on the same
// address and port can fail for a time. On the reference machine, a new bind
// with the option succeeded on the first try after the close, in every case
// of the hardware test TestExclusiveAddressIsFreeAfterClose: without a
// connection, with a connection that was closed, was reset or was still
// open, and after the process that held the listener had ended. The test
// covers the two loopback addresses with one connection, and it fails when
// the new bind takes more than one second.
func ControlExclusive(network, address string, c syscall.RawConn) error {
	var optionErr error
	err := c.Control(func(fd uintptr) {
		optionErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, soExclusiveAddrUse, 1)
	})
	if err != nil {
		return fmt.Errorf("make listener exclusive: %w", err)
	}
	if optionErr != nil {
		return fmt.Errorf("make listener exclusive: setsockopt SO_EXCLUSIVEADDRUSE: %w", optionErr)
	}
	return nil
}
