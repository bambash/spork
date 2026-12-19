package daemon

import (
	"errors"
	"syscall"
)

// The Winsock codes of a bind that Windows refuses.
const (
	// wsaeAccess is WSAEACCES. Windows gives it when another socket holds
	// the address with exclusive use, and for a port in a range that Windows
	// keeps for itself.
	wsaeAccess = syscall.Errno(10013)
	// wsaeAddrInUse is WSAEADDRINUSE.
	wsaeAddrInUse = syscall.Errno(10048)
)

// addressInUse reports whether a bind failed because the address and port
// are taken.
func addressInUse(err error) bool {
	var code syscall.Errno
	return errors.As(err, &code) && (code == wsaeAddrInUse || code == wsaeAccess)
}
