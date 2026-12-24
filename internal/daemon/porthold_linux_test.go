package daemon

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
)

// holdKeepsReleasedPort is true where the hold keeps a released port from
// other programs until the test ends. A socket with SO_REUSEADDR keeps the
// port, so the test can require a listener on each released port (D1644).
const holdKeepsReleasedPort = true

// portHold keeps one port of 127.0.0.1 for a test with a socket that is bound
// and does not listen. Linux gives a bound port to no listener on port 0 and
// to no outgoing connection (D1644).
type portHold struct {
	fd   int
	port int
}

// holdPortNumber holds the port. Port 0 lets the system choose. Until share,
// no other socket can bind the port.
func holdPortNumber(port int) (*portHold, error) {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	h := &portHold{fd: fd}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		h.free()
		return nil, os.NewSyscallError("bind", err)
	}
	name, err := syscall.Getsockname(fd)
	if err != nil {
		h.free()
		return nil, os.NewSyscallError("getsockname", err)
	}
	addr, ok := name.(*syscall.SockaddrInet4)
	if !ok {
		h.free()
		return nil, errors.New("the held socket has no IPv4 address")
	}
	h.port = addr.Port
	return h, nil
}

// share lets a program listen on the port, and keeps the port. The program
// must ask for the port by its number and set SO_REUSEADDR, as every listener
// of Go does. The option is set after the bind, so the bind itself fails on a
// port that another socket has.
func (h *portHold) share() error {
	return os.NewSyscallError("setsockopt", syscall.SetsockoptInt(h.fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1))
}

// free gives the port back to the system. A second call does nothing.
func (h *portHold) free() {
	if h.fd < 0 {
		return
	}
	_ = syscall.Close(h.fd)
	h.fd = -1
}

// ipLocalPortRange is IP_LOCAL_PORT_RANGE of Linux 6.3 and later. It limits
// the ports that the system can choose for one socket. The high half of the
// value is the last port, and the low half is the first.
const ipLocalPortRange = 0x33

// TestTheSystemGivesAReleasedPortToNobody: after release, the ports of the
// range are still not given to a socket that lets the system choose. The test
// asks for a port of the range only, so the answer does not depend on luck.
func TestTheSystemGivesAReleasedPortToNobody(t *testing.T) {
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	p := holdPortRange(t, 4)
	p.release()
	onlyRange := func(_, _ string, c syscall.RawConn) error {
		var optionErr error
		err := c.Control(func(fd uintptr) {
			optionErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipLocalPortRange, p.last<<16|p.first)
		})
		return errors.Join(err, optionErr)
	}

	lc := net.ListenConfig{Control: onlyRange}
	ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err == nil {
		got := ln.Addr()
		_ = ln.Close()
		t.Fatalf("a listener on port 0 got %s, a port of the range %d to %d", got, p.first, p.last)
	}
	if errors.Is(err, syscall.ENOPROTOOPT) {
		t.Skip("this kernel cannot limit the ports of one socket")
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("listen on port 0 inside the range: %v, want the address in use", err)
	}

	d := net.Dialer{Control: onlyRange}
	conn, err := d.DialContext(t.Context(), "tcp4", other.Addr().String())
	if err == nil {
		got := conn.LocalAddr()
		_ = conn.Close()
		t.Fatalf("an outgoing connection got %s, a port of the range %d to %d", got, p.first, p.last)
	}
	if !errors.Is(err, syscall.EADDRNOTAVAIL) {
		t.Fatalf("connect from inside the range: %v, want no address available", err)
	}
}
