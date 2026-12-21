package daemon

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"testing"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/winsys"
)

// fakeHolders is a gateway.PortHolders that returns what a test sets. It
// records each address that it was asked about.
type fakeHolders struct {
	found []gateway.PortHolder
	err   error
	asked []string
}

func (f *fakeHolders) Holders(_ context.Context, addr netip.Addr, port int) ([]gateway.PortHolder, error) {
	f.asked = append(f.asked, netip.AddrPortFrom(addr, uint16(port)).String())
	return f.found, f.err
}

// holdPort holds a port on 127.0.0.1 with exclusive use until the test ends,
// and returns the port. The system chooses it.
func holdPort(t *testing.T) int {
	t.Helper()
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	ln, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func TestListenExclusiveNamesTheHolder(t *testing.T) {
	port := holdPort(t)
	f := &fakeHolders{found: []gateway.PortHolder{{PID: 4120, Image: "node.exe"}}}

	ln, err := listenExclusiveWith(callContext(t), newFakeClock(), f, "127.0.0.1", port, "control.port")
	if ln != nil {
		_ = ln.Close()
		t.Fatal("the bind succeeded on a held port")
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != CodePortInUse {
		t.Fatalf("error = %v, want code %s", err, CodePortInUse)
	}
	wantMsg := "Port " + strconv.Itoa(port) + " is in use by node.exe (process ID 4120). " +
		"Stop that program, or set control.port to another port."
	if de.Message != wantMsg {
		t.Errorf("message = %q, want %q", de.Message, wantMsg)
	}
	if de.Detail["port"] != port || de.Detail["setting"] != "control.port" {
		t.Errorf("detail port and setting = %v, %v", de.Detail["port"], de.Detail["setting"])
	}
	wantHolders := []map[string]any{{"pid": 4120, "image": "node.exe"}}
	if !reflect.DeepEqual(de.Detail["holders"], wantHolders) {
		t.Errorf("detail holders = %v, want %v", de.Detail["holders"], wantHolders)
	}
	if want := []string{"127.0.0.1:" + strconv.Itoa(port)}; !reflect.DeepEqual(f.asked, want) {
		t.Errorf("asked = %v, want %v", f.asked, want)
	}
}

func TestListenExclusiveWithoutHolderKeepsTheMessage(t *testing.T) {
	tests := []struct {
		name    string
		holders gateway.PortHolders
	}{
		{"no holder found", &fakeHolders{}},
		{"the lookup fails", &fakeHolders{err: errors.New("table closed")}},
		{"no lookup", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := holdPort(t)
			_, err := listenExclusiveWith(callContext(t), newFakeClock(), tt.holders, "127.0.0.1", port, "control.port")
			var de *Error
			if !errors.As(err, &de) || de.Code != CodePortInUse {
				t.Fatalf("error = %v, want code %s", err, CodePortInUse)
			}
			wantMsg := "Port " + strconv.Itoa(port) + " is in use by another program, or Windows keeps it for itself. " +
				"Stop the program that holds it, or set control.port to another port."
			if de.Message != wantMsg {
				t.Errorf("message = %q, want %q", de.Message, wantMsg)
			}
			if _, has := de.Detail["holders"]; has {
				t.Error("the detail has holders, want none")
			}
		})
	}
}

func TestPortInUseNamesTheHolders(t *testing.T) {
	bindErr := errors.New("bind")
	tests := []struct {
		name        string
		cause       error
		setting     string
		wantMsg     string
		wantHolders []map[string]any
	}{
		{
			name:        "a program named spork.exe is not this daemon",
			cause:       &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 77, Image: "spork.exe"}}, Err: bindErr},
			setting:     "gateway.port",
			wantMsg:     "Port 7 is in use by spork.exe (process ID 77). Stop that program, or set gateway.port to another port.",
			wantHolders: []map[string]any{{"pid": 77, "image": "spork.exe"}},
		},
		{
			name:        "the System process",
			cause:       &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 4, Image: "System"}}, Err: bindErr},
			setting:     "control.port",
			wantMsg:     "Port 7 is in use by Windows (the System process, process ID 4). Set control.port to another port.",
			wantHolders: []map[string]any{{"pid": 4, "image": "System"}},
		},
		{
			name:        "a likely holder",
			cause:       &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 4120, Image: "node.exe", Likely: true}}, Err: bindErr},
			setting:     "control.port",
			wantMsg:     "Port 7 is in use, probably by node.exe (process ID 4120). Stop that program, or set control.port to another port.",
			wantHolders: []map[string]any{{"pid": 4120, "image": "node.exe"}},
		},
		{
			name: "this process sorts second and is not counted",
			cause: &gateway.PortHeld{Holders: []gateway.PortHolder{
				{PID: 10, Image: "node.exe"}, {PID: 20, Image: "daemon.test.exe", Self: true}}, Err: bindErr},
			setting:     "control.port",
			wantMsg:     "Port 7 is in use by node.exe (process ID 10). Stop that program, or set control.port to another port.",
			wantHolders: []map[string]any{{"pid": 10, "image": "node.exe"}, {"pid": 20, "image": "daemon.test.exe"}},
		},
		{
			name:        "this daemon",
			cause:       &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 10, Image: "daemon.test.exe", Self: true}}, Err: bindErr},
			setting:     "control.port",
			wantMsg:     "Port 7 is in use by this Spork daemon. Set control.port to a port that no other listener of this daemon uses.",
			wantHolders: []map[string]any{{"pid": 10, "image": "daemon.test.exe"}},
		},
		{
			name:        "a program without an image name",
			cause:       &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 4120}}, Err: bindErr},
			setting:     "control.port",
			wantMsg:     "Port 7 is in use by a program with process ID 4120. Stop that program, or set control.port to another port.",
			wantHolders: []map[string]any{{"pid": 4120}},
		},
		{
			name: "a gateway error that wraps the holders",
			cause: &gateway.Error{Code: gateway.CodePortInUse, Message: "m",
				Err: &gateway.PortHeld{Holders: []gateway.PortHolder{{PID: 4120, Image: "node.exe"}}, Err: bindErr}},
			setting:     "gateway.port",
			wantMsg:     "Port 7 is in use by node.exe (process ID 4120). Stop that program, or set gateway.port to another port.",
			wantHolders: []map[string]any{{"pid": 4120, "image": "node.exe"}},
		},
		{
			name:    "no holders in the cause",
			cause:   bindErr,
			setting: "control.port",
			wantMsg: "Port 7 is in use by another program, or Windows keeps it for itself. " +
				"Stop the program that holds it, or set control.port to another port.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := portInUse(7, tt.setting, tt.cause)
			if got.Code != CodePortInUse {
				t.Errorf("code = %q, want %q", got.Code, CodePortInUse)
			}
			if got.Message != tt.wantMsg {
				t.Errorf("message = %q, want %q", got.Message, tt.wantMsg)
			}
			holders, has := got.Detail["holders"]
			if tt.wantHolders == nil {
				if has {
					t.Errorf("detail has holders %v, want none", holders)
				}
			} else if !reflect.DeepEqual(holders, tt.wantHolders) {
				t.Errorf("detail holders = %v, want %v", holders, tt.wantHolders)
			}
			if !errors.Is(got, tt.cause) {
				t.Error("the error does not wrap its cause")
			}
		})
	}
}

func TestListenExclusiveHostNotAnIPAddress(t *testing.T) {
	port := holdPort(t)
	f := &fakeHolders{found: []gateway.PortHolder{{PID: 4120, Image: "node.exe"}}}

	_, err := listenExclusiveWith(callContext(t), newFakeClock(), f, "localhost", port, "control.port")
	var de *Error
	if !errors.As(err, &de) || de.Code != CodePortInUse {
		t.Fatalf("error = %v, want code %s", err, CodePortInUse)
	}
	wantMsg := "Port " + strconv.Itoa(port) + " is in use by another program, or Windows keeps it for itself. " +
		"Stop the program that holds it, or set control.port to another port."
	if de.Message != wantMsg {
		t.Errorf("message = %q, want %q", de.Message, wantMsg)
	}
	if len(f.asked) != 0 {
		t.Errorf("the lookup ran for a host that is not an IP address: asked %v", f.asked)
	}
}
