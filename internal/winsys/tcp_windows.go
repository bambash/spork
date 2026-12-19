package winsys

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

// tcpTableOwnerPIDListener is TCP_TABLE_OWNER_PID_LISTENER: the listening
// sockets, each with the ID of the process that owns it.
const tcpTableOwnerPIDListener = 3

// tcpTableTries is how often tcpTable asks again when the table grew
// between the call that gave the size and the call that read it.
const tcpTableTries = 4

// TCPListeners returns the listening TCP sockets of IPv4 and IPv6, each with
// the process that owns it. It reads the table of the system: it opens no
// socket and connects to nothing. A machine without IPv6 gives the IPv4
// sockets only.
func TCPListeners() ([]TCPListener, error) {
	if err := findProcs(procGetExtendedTCPTable); err != nil {
		return nil, fmt.Errorf("read the listening TCP ports: %w", err)
	}
	buf, err := tcpTable(windows.AF_INET)
	if err != nil {
		return nil, fmt.Errorf("read the listening TCP ports of IPv4: %w", err)
	}
	listeners, err := parseTCP4Table(buf)
	if err != nil {
		return nil, fmt.Errorf("read the listening TCP ports of IPv4: %w", err)
	}
	buf, err = tcpTable(windows.AF_INET6)
	if errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return listeners, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the listening TCP ports of IPv6: %w", err)
	}
	more, err := parseTCP6Table(buf)
	if err != nil {
		return nil, fmt.Errorf("read the listening TCP ports of IPv6: %w", err)
	}
	return append(listeners, more...), nil
}

// tcpTable returns the raw table of one address family.
func tcpTable(family uint32) ([]byte, error) {
	size := uint32(4096)
	for range tcpTableTries {
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTCPTable.Call(
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)),
			0, uintptr(family), tcpTableOwnerPIDListener, 0)
		err := codeError(r)
		if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("GetExtendedTcpTable: %w", err)
		}
		return buf, nil
	}
	return nil, errors.New("GetExtendedTcpTable: the table kept growing")
}
