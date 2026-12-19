package winsys

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Every listener in this file is on a loopback address, with a port that
// Windows chooses.

// controlReuseAddress is a control function that sets SO_REUSEADDR. A socket
// that is made with it stands for a program that tries to take the address
// and port of a listener.
func controlReuseAddress(network, address string, c syscall.RawConn) error {
	var optionErr error
	err := c.Control(func(fd uintptr) {
		optionErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return optionErr
}

// exclusiveOption reads the option SO_EXCLUSIVEADDRUSE from the socket of a
// TCP listener.
func exclusiveOption(t *testing.T, listener net.Listener) bool {
	t.Helper()
	tcp, ok := listener.(*net.TCPListener)
	if !ok {
		t.Fatalf("the listener is a %T, want a TCP listener", listener)
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		t.Fatalf("SyscallConn: %v", err)
	}
	var value int
	var optionErr error
	err = raw.Control(func(fd uintptr) {
		value, optionErr = windows.GetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, soExclusiveAddrUse)
	})
	if err != nil {
		t.Fatalf("control the socket: %v", err)
	}
	if optionErr != nil {
		t.Fatalf("getsockopt SO_EXCLUSIVEADDRUSE: %v", optionErr)
	}
	return value != 0
}

// listenExclusive makes a listener with ControlExclusive.
func listenExclusive(t *testing.T, address string) net.Listener {
	t.Helper()
	config := net.ListenConfig{Control: ControlExclusive}
	listener, err := config.Listen(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("listen with ControlExclusive: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

// checkSecondBindsRefused tries to bind the address and port of an open
// listener in three ways. Windows must refuse each of them.
func checkSecondBindsRefused(t *testing.T, address string) {
	t.Helper()
	seconds := []struct {
		name    string
		control func(network, address string, c syscall.RawConn) error
	}{
		{"a second socket without options", nil},
		{"a second socket with SO_REUSEADDR", controlReuseAddress},
		{"a second socket with SO_EXCLUSIVEADDRUSE", ControlExclusive},
	}
	var codes []string
	for _, second := range seconds {
		config := net.ListenConfig{Control: second.control}
		other, err := config.Listen(t.Context(), "tcp", address)
		if err == nil {
			other.Close()
			t.Errorf("%s got the address and port of the listener", second.name)
			continue
		}
		// The error code of Windows says how the bind was refused: 10048 is
		// "address in use" and 10013 is "access denied".
		var code syscall.Errno
		if errors.As(err, &code) {
			codes = append(codes, fmt.Sprintf("%s: error %d", second.name, uintptr(code)))
		} else {
			codes = append(codes, fmt.Sprintf("%s: %v", second.name, err))
		}
	}
	if len(codes) > 0 {
		t.Logf("Windows refused %s", strings.Join(codes, "; "))
	}
}

// These two tests need no hardware.

func TestControlExclusiveKeepsThePort(t *testing.T) {
	for _, loopback := range loopbacks {
		t.Run(loopback.name, func(t *testing.T) {
			if loopback.ipv6 {
				needIPv6Loopback(t)
			}
			listener := listenExclusive(t, loopback.address)

			// Windows can refuse the second sockets below also without the
			// option, so the test reads the option itself as well.
			if !exclusiveOption(t, listener) {
				t.Error("the socket of the listener does not have SO_EXCLUSIVEADDRUSE")
			}
			checkSecondBindsRefused(t, listener.Addr().String())

			// The listener still gets the connections to its address and
			// port.
			checkListenerWorks(t, listener)
		})
	}
}

// This test is the record of what Windows does for a listener that was made
// without ControlExclusive. It asserts nothing about the second socket:
// whether Windows gives it the address and port depends on the Windows
// version, on the accounts of the two sockets and on their addresses.
func TestSecondSocketWithoutControlExclusive(t *testing.T) {
	for _, loopback := range loopbacks {
		t.Run(loopback.name, func(t *testing.T) {
			if loopback.ipv6 {
				needIPv6Loopback(t)
			}
			var plain net.ListenConfig
			listener, err := plain.Listen(t.Context(), "tcp", loopback.address)
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			defer listener.Close()

			if exclusiveOption(t, listener) {
				t.Error("a listener that was made without ControlExclusive has SO_EXCLUSIVEADDRUSE")
			}

			reuse := net.ListenConfig{Control: controlReuseAddress}
			second, err := reuse.Listen(t.Context(), "tcp", listener.Addr().String())
			if err != nil {
				t.Logf("the listener has no SO_EXCLUSIVEADDRUSE, and Windows refused a second socket with SO_REUSEADDR: %v", err)
				return
			}
			defer second.Close()
			t.Log("the listener has no SO_EXCLUSIVEADDRUSE, and Windows gave its address and port to a second socket with SO_REUSEADDR")
		})
	}
}

// The rest of the file checks that the address and port of an exclusive
// listener are free again after the listener is closed.

const (
	// rebindLimit is the time that Windows gets to free the address and
	// port.
	rebindLimit = time.Second
	// rebindEvery is the time between two tries to bind them again.
	rebindEvery = 25 * time.Millisecond
	// connectionDeadline is the longest time that one step of a connection
	// can take.
	connectionDeadline = 10 * time.Second
)

// rebindExclusive binds an address and port again with ControlExclusive,
// after the listener that held them is closed. closed is the time of that
// close. The test fails when no try succeeds within rebindLimit.
//
// The log line gives the wait from the close to the bind that succeeded. The
// clock that the test reads can move in steps that are longer than the wait,
// so a wait of 0.0 ms is a wait below one step of the clock.
func rebindExclusive(t *testing.T, address string, closed time.Time) net.Listener {
	t.Helper()
	config := net.ListenConfig{Control: ControlExclusive}
	for try := 1; ; try++ {
		listener, err := config.Listen(t.Context(), "tcp", address)
		if err == nil {
			wait := time.Since(closed)
			t.Cleanup(func() { listener.Close() })
			t.Logf("the address was free on try %d, %.1f ms after the close", try, float64(wait)/float64(time.Millisecond))
			return listener
		}
		if time.Since(closed) >= rebindLimit {
			t.Fatalf("no bind succeeded within %v of the close, in %d tries: %v", rebindLimit, try, err)
		}
		time.Sleep(rebindEvery)
	}
}

// dialLoopback connects to a listener. The connection is closed when the
// test ends, if the test has not closed it before.
func dialLoopback(t *testing.T, address string) net.Conn {
	t.Helper()
	dialer := net.Dialer{Timeout: connectionDeadline}
	conn, err := dialer.DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("connect to the listener: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// sendByte sends one byte from one end of a connection and reads it at the
// other end.
func sendByte(t *testing.T, from, to net.Conn) {
	t.Helper()
	deadline := time.Now().Add(connectionDeadline)
	_ = from.SetDeadline(deadline)
	_ = to.SetDeadline(deadline)
	if _, err := from.Write([]byte{1}); err != nil {
		t.Fatalf("write to the connection: %v", err)
	}
	if _, err := io.ReadFull(to, make([]byte, 1)); err != nil {
		t.Fatalf("read from the connection: %v", err)
	}
}

// waitForClose reads from a connection until the other end has closed it.
func waitForClose(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(connectionDeadline))
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("read from a connection that the other end closed: error = %v, want the end of the data", err)
	}
}

// roundTrip connects to the listener and sends one byte each way. It returns
// both ends of the connection. They are closed when the test ends, if the
// test has not closed them before.
func roundTrip(t *testing.T, listener net.Listener) (client, server net.Conn) {
	t.Helper()
	type accepted struct {
		conn net.Conn
		err  error
	}
	result := make(chan accepted, 1)
	go func() {
		conn, err := listener.Accept()
		result <- accepted{conn, err}
	}()
	client = dialLoopback(t, listener.Addr().String())
	select {
	case got := <-result:
		if got.err != nil {
			t.Fatalf("accept the connection: %v", got.err)
		}
		server = got.conn
	case <-time.After(connectionDeadline):
		t.Fatal("the listener did not accept the connection in time")
	}
	t.Cleanup(func() { server.Close() })
	sendByte(t, client, server)
	sendByte(t, server, client)
	return client, server
}

// Each case plays a connection of an open listener. The test closes the
// listener after the case, and every connection that the case left open
// stays open until the address and port are bound again.
var afterCloseCases = []struct {
	name string
	play func(t *testing.T, listener net.Listener)
}{
	{
		name: "no connection",
		play: func(t *testing.T, listener net.Listener) {},
	},
	{
		name: "the client closes first",
		play: func(t *testing.T, listener net.Listener) {
			client, server := roundTrip(t, listener)
			client.Close()
			waitForClose(t, server)
			server.Close()
		},
	},
	{
		name: "the server closes first",
		play: func(t *testing.T, listener net.Listener) {
			client, server := roundTrip(t, listener)
			server.Close()
			waitForClose(t, client)
			client.Close()
		},
	},
	{
		name: "the server closes and the client stays open",
		play: func(t *testing.T, listener net.Listener) {
			_, server := roundTrip(t, listener)
			server.Close()
		},
	},
	{
		name: "the server resets the connection and the client stays open",
		play: func(t *testing.T, listener net.Listener) {
			_, server := roundTrip(t, listener)
			tcp, ok := server.(*net.TCPConn)
			if !ok {
				t.Fatalf("the connection is a %T, want a TCP connection", server)
			}
			// With a linger time of zero, the close sends a reset and drops
			// the connection at once.
			if err := tcp.SetLinger(0); err != nil {
				t.Fatalf("set the linger time: %v", err)
			}
			server.Close()
		},
	},
	{
		name: "both ends stay open",
		play: func(t *testing.T, listener net.Listener) {
			roundTrip(t, listener)
		},
	},
}

// The listen helper is a second process that holds an exclusive listener.
//
// It uses the role mechanism of the process tests: startRole starts the test
// binary again with the role in roleEnv. TestMain belongs to the process
// tests and ends a helper whose role it does not know. So this role starts
// from an init function, which runs before TestMain.
const (
	roleListen = "listen-exclusive"

	// listenAddressEnv names the loopback address that the helper binds.
	listenAddressEnv = "SPORK_WINSYS_TEST_LISTEN_ADDRESS"
	// listenReportEnv names the file in which the helper writes the address
	// and port that it got.
	listenReportEnv = "SPORK_WINSYS_TEST_LISTEN_REPORT"

	// Commands that the test sends to the helper after the round trip.
	commandExitNow        = 'x' // exit at once
	commandExitAfterClose = 'c' // exit when the client has closed the connection

	exitListenFailed = 5
)

func init() {
	if os.Getenv(roleEnv) == roleListen {
		os.Exit(listenRole())
	}
}

// listenRole is the helper. It binds a loopback address with
// ControlExclusive, serves one connection, and never closes a socket: its
// sockets end with the process.
func listenRole() int {
	// A helper that nobody ends leaves by itself.
	time.AfterFunc(roleLifetime, func() { os.Exit(exitNoBreak) })

	address := os.Getenv(listenAddressEnv)
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "0" || !net.ParseIP(host).IsLoopback() {
		fmt.Fprintln(os.Stderr, "the helper binds a loopback address with a port that the system chooses, and it got:", address)
		return exitListenFailed
	}
	config := net.ListenConfig{Control: ControlExclusive}
	listener, err := config.Listen(context.Background(), "tcp", address)
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		return exitListenFailed
	}
	if err := os.WriteFile(os.Getenv(listenReportEnv), []byte(listener.Addr().String()), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "report the address:", err)
		return exitListenFailed
	}
	fmt.Println("ready")

	conn, err := listener.Accept()
	if err != nil {
		fmt.Fprintln(os.Stderr, "accept:", err)
		return exitListenFailed
	}
	// The round trip: the helper sends the first byte back.
	buffer := make([]byte, 1)
	if _, err := io.ReadFull(conn, buffer); err != nil {
		fmt.Fprintln(os.Stderr, "read:", err)
		return exitListenFailed
	}
	if _, err := conn.Write(buffer); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		return exitListenFailed
	}

	exitAfterClose := false
	for {
		if _, err := io.ReadFull(conn, buffer); err != nil {
			// The client closed the connection.
			if exitAfterClose {
				os.Exit(0)
			}
			// Without a command, the helper stays until the test ends it.
			time.Sleep(roleLifetime)
			return exitNoBreak
		}
		switch buffer[0] {
		case commandExitNow:
			os.Exit(0)
		case commandExitAfterClose:
			exitAfterClose = true
		}
	}
}

// How a helper case ends the helper, and what the client does before.
var helperCases = []struct {
	name string
	// exits is true when the helper exits by itself, and false when the
	// test ends it.
	exits bool
	// clientClosesFirst is true when the client closes its end before the
	// helper ends.
	clientClosesFirst bool
}{
	{name: "the helper exits and the client stays open", exits: true},
	{name: "the helper exits after the client closed", exits: true, clientClosesFirst: true},
	{name: "the test ends the helper and the client stays open"},
	{name: "the test ends the helper after the client closed", clientClosesFirst: true},
}

// startListenHelper starts a helper that listens on the loopback address,
// and returns it with the address and port that it got.
func startListenHelper(t *testing.T, address string) (*helper, string) {
	t.Helper()
	report := filepath.Join(t.TempDir(), "address")
	t.Setenv(listenAddressEnv, address)
	t.Setenv(listenReportEnv, report)
	listening := startRole(t, roleListen, CreateNoWindow)

	text, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("read the address of the helper: %v", err)
	}
	bound := string(text)
	host, _, err := net.SplitHostPort(bound)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatalf("the helper listens on %q, want a loopback address", bound)
	}
	return listening, bound
}

// waitForHelper waits until the helper process has ended, and returns its
// exit code.
func waitForHelper(t *testing.T, listening *helper) int {
	t.Helper()
	select {
	case <-listening.ended:
	case <-time.After(connectionDeadline):
		t.Fatal("the helper did not end in time")
	}
	return listening.cmd.ProcessState.ExitCode()
}

// The test checks a fact that a program relies on when it starts again and
// binds the address and port of its last run: after an exclusive listener is
// closed, a new listener can bind the same address and port without a long
// wait. Microsoft documents that Windows can keep them taken while a
// connection of the old listener lives. The test fails when a new bind does
// not succeed within rebindLimit, and it logs the wait of every case.
func TestExclusiveAddressIsFreeAfterClose(t *testing.T) {
	needHardware(t)

	for _, loopback := range loopbacks {
		t.Run(loopback.name, func(t *testing.T) {
			if loopback.ipv6 {
				needIPv6Loopback(t)
			}
			for _, tt := range afterCloseCases {
				t.Run("in the test process/"+tt.name, func(t *testing.T) {
					listener := listenExclusive(t, loopback.address)
					address := listener.Addr().String()
					checkSecondBindsRefused(t, address)
					tt.play(t, listener)

					if err := listener.Close(); err != nil {
						t.Fatalf("close the listener: %v", err)
					}
					rebound := rebindExclusive(t, address, time.Now())
					checkListenerWorks(t, rebound)
				})
			}
			for _, tt := range helperCases {
				t.Run("in a helper process/"+tt.name, func(t *testing.T) {
					listening, address := startListenHelper(t, loopback.address)
					checkSecondBindsRefused(t, address)

					// The round trip: the helper sends the byte back, so the
					// client reads at its own end.
					client := dialLoopback(t, address)
					sendByte(t, client, client)
					if tt.exits {
						command := byte(commandExitNow)
						if tt.clientClosesFirst {
							command = commandExitAfterClose
						}
						if _, err := client.Write([]byte{command}); err != nil {
							t.Fatalf("send the command to the helper: %v", err)
						}
					}
					if tt.clientClosesFirst {
						client.Close()
					}
					if !tt.exits {
						if err := listening.cmd.Process.Kill(); err != nil {
							t.Fatalf("end the helper: %v", err)
						}
					}
					code := waitForHelper(t, listening)
					ended := time.Now()
					// A helper that exits by itself gives 0, and a helper
					// that the test ended gives 1. Any other code means that
					// the helper failed and the case did not play.
					want := 1
					if tt.exits {
						want = 0
					}
					if code != want {
						t.Fatalf("the helper ended with the exit code %d, want %d", code, want)
					}

					rebound := rebindExclusive(t, address, ended)
					checkListenerWorks(t, rebound)
				})
			}
		})
	}
}
