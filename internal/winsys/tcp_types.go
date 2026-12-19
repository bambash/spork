package winsys

import (
	"encoding/binary"
	"errors"
	"net/netip"
)

// TCPListener is one listening TCP socket of the machine.
type TCPListener struct {
	// Address is the local address of the socket: one address of the
	// machine, or the address of every interface (0.0.0.0 or ::).
	Address netip.Addr
	// Port is the local port.
	Port uint16
	// PID is the ID of the process that owns the socket.
	PID uint32
}

// The layout of the tables that GetExtendedTcpTable gives for
// TCP_TABLE_OWNER_PID_LISTENER. A table starts with the number of its rows,
// a 32-bit number, and the rows follow at once.
const (
	// tcpTableHeader is the size of dwNumEntries.
	tcpTableHeader = 4
	// tcp4RowSize is the size of MIB_TCPROW_OWNER_PID: state, local
	// address, local port, remote address, remote port, owning process.
	tcp4RowSize = 24
	// tcp6RowSize is the size of MIB_TCP6ROW_OWNER_PID: local address (16
	// bytes), scope, local port, remote address (16 bytes), scope, remote
	// port, state, owning process.
	tcp6RowSize = 56
)

// errShortTCPTable is the error of a table that is shorter than its number
// of rows says.
var errShortTCPTable = errors.New("the table of TCP sockets is shorter than its number of rows says")

// parseTCP4Table reads a MIB_TCPTABLE_OWNER_PID. The numbers of the table
// are in the byte order of the machine, which is little-endian on every
// Windows that Spork runs on. The address and the port are in network byte
// order: the four bytes of the address in their order, and the port in the
// first two bytes of its 32-bit field.
func parseTCP4Table(buf []byte) ([]TCPListener, error) {
	rows, err := tableRows(buf, tcp4RowSize)
	if err != nil {
		return nil, err
	}
	out := make([]TCPListener, 0, len(rows))
	for _, row := range rows {
		out = append(out, TCPListener{
			Address: netip.AddrFrom4([4]byte(row[4:8])),
			Port:    binary.BigEndian.Uint16(row[8:10]),
			PID:     binary.LittleEndian.Uint32(row[20:24]),
		})
	}
	return out, nil
}

// parseTCP6Table reads a MIB_TCP6TABLE_OWNER_PID, with the byte orders of
// parseTCP4Table.
func parseTCP6Table(buf []byte) ([]TCPListener, error) {
	rows, err := tableRows(buf, tcp6RowSize)
	if err != nil {
		return nil, err
	}
	out := make([]TCPListener, 0, len(rows))
	for _, row := range rows {
		out = append(out, TCPListener{
			Address: netip.AddrFrom16([16]byte(row[0:16])),
			Port:    binary.BigEndian.Uint16(row[20:22]),
			PID:     binary.LittleEndian.Uint32(row[52:56]),
		})
	}
	return out, nil
}

// tableRows splits a table into its rows of the given size.
func tableRows(buf []byte, size int) ([][]byte, error) {
	if len(buf) < tcpTableHeader {
		return nil, errShortTCPTable
	}
	n := int(binary.LittleEndian.Uint32(buf[:tcpTableHeader]))
	if n > (len(buf)-tcpTableHeader)/size {
		return nil, errShortTCPTable
	}
	rows := make([][]byte, n)
	for i := range n {
		off := tcpTableHeader + i*size
		rows[i] = buf[off : off+size]
	}
	return rows, nil
}
