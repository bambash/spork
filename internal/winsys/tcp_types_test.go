package winsys

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
)

// tcp4Row builds a MIB_TCPROW_OWNER_PID of a listening socket.
func tcp4Row(addr [4]byte, port uint16, pid uint32) []byte {
	row := make([]byte, tcp4RowSize)
	binary.LittleEndian.PutUint32(row[0:4], 2) // MIB_TCP_STATE_LISTEN
	copy(row[4:8], addr[:])
	binary.BigEndian.PutUint16(row[8:10], port)
	binary.LittleEndian.PutUint32(row[20:24], pid)
	return row
}

// tcp6Row builds a MIB_TCP6ROW_OWNER_PID of a listening socket.
func tcp6Row(addr [16]byte, port uint16, pid uint32) []byte {
	row := make([]byte, tcp6RowSize)
	copy(row[0:16], addr[:])
	binary.BigEndian.PutUint16(row[20:22], port)
	binary.LittleEndian.PutUint32(row[48:52], 2)
	binary.LittleEndian.PutUint32(row[52:56], pid)
	return row
}

// table joins rows behind the count of rows.
func table(count uint32, rows ...[]byte) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, count)
	for _, r := range rows {
		buf = append(buf, r...)
	}
	return buf
}

func TestParseTCP4Table(t *testing.T) {
	buf := table(2, tcp4Row([4]byte{127, 0, 0, 1}, 7776, 100), tcp4Row([4]byte{0, 0, 0, 0}, 11434, 200))
	got, err := parseTCP4Table(buf)
	if err != nil {
		t.Fatal(err)
	}
	want := []TCPListener{
		{Address: netip.MustParseAddr("127.0.0.1"), Port: 7776, PID: 100},
		{Address: netip.MustParseAddr("0.0.0.0"), Port: 11434, PID: 200},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseTCP6Table(t *testing.T) {
	loopback := netip.MustParseAddr("::1").As16()
	got, err := parseTCP6Table(table(1, tcp6Row(loopback, 8080, 300)))
	if err != nil {
		t.Fatal(err)
	}
	want := TCPListener{Address: netip.MustParseAddr("::1"), Port: 8080, PID: 300}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want [%+v]", got, want)
	}
}

func TestParseTCPTableRefusesAShortTable(t *testing.T) {
	cases := map[string][]byte{
		"no header":  {1, 0},
		"fewer rows": table(3, tcp4Row([4]byte{127, 0, 0, 1}, 1, 1)),
		"half a row": table(1, make([]byte, tcp4RowSize-1)),
	}
	for name, buf := range cases {
		if _, err := parseTCP4Table(buf); !errors.Is(err, errShortTCPTable) {
			t.Errorf("%s: error = %v, want errShortTCPTable", name, err)
		}
	}
	if got, err := parseTCP4Table(table(0)); err != nil || len(got) != 0 {
		t.Errorf("empty table: got %v, %v, want no rows and no error", got, err)
	}
}
