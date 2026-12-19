package gateway

import (
	"errors"
	"runtime"
	"syscall"
)

// The Winsock error numbers that matter to a bind. Go's syscall package
// does not map them to its own constants on Windows.
const (
	wsaEAFNOSUPPORT  syscall.Errno = 10047
	wsaEADDRINUSE    syscall.Errno = 10048
	wsaEADDRNOTAVAIL syscall.Errno = 10049
	// wsaEACCES is what Windows answers to a bind of an address that
	// another socket holds with exclusive use.
	wsaEACCES syscall.Errno = 10013
)

// addressInUse reports whether a bind failed because another socket holds
// the address and the port.
func addressInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	var errno syscall.Errno
	return runtime.GOOS == "windows" && errors.As(err, &errno) && (errno == wsaEADDRINUSE || errno == wsaEACCES)
}

// addressMissing reports whether a bind failed because the machine has no
// such address or no such address family. It is the answer of a machine
// without IPv6.
func addressMissing(err error) bool {
	if errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT) {
		return true
	}
	var errno syscall.Errno
	return runtime.GOOS == "windows" && errors.As(err, &errno) && (errno == wsaEADDRNOTAVAIL || errno == wsaEAFNOSUPPORT)
}
