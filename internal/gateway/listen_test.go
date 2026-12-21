package gateway

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// fakeHolders is a PortHolders that returns what a test sets. It records
// each address that it was asked about.
type fakeHolders struct {
	found []PortHolder
	err   error
	asked []string
}

func (f *fakeHolders) Holders(_ context.Context, addr netip.Addr, port int) ([]PortHolder, error) {
	f.asked = append(f.asked, netip.AddrPortFrom(addr, uint16(port)).String())
	return f.found, f.err
}

func TestPortTableHolders(t *testing.T) {
	const port = 7775
	row := func(addr string, p uint16, pid uint32) winsys.TCPListener {
		return winsys.TCPListener{Address: netip.MustParseAddr(addr), Port: p, PID: pid}
	}
	proc := func(pid uint32, exe string) winsys.ProcessEntry {
		return winsys.ProcessEntry{PID: pid, Exe: exe}
	}
	tests := []struct {
		name    string
		rows    []winsys.TCPListener
		procs   []winsys.ProcessEntry
		procErr error
		ask     string
		want    []PortHolder
	}{
		{"same address", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			[]winsys.ProcessEntry{proc(10, "node.exe")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 10, Image: "node.exe"}}},
		{"only the IPv6 loopback, ask IPv4", []winsys.TCPListener{row("::1", port, 10)},
			nil, nil, "127.0.0.1", nil},
		{"only another port", []winsys.TCPListener{row("127.0.0.1", port+1, 10)},
			nil, nil, "127.0.0.1", nil},
		{"all interfaces, IPv4 ask", []winsys.TCPListener{row("0.0.0.0", port, 10)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 10}}},
		{"all IPv6 interfaces, IPv4 ask", []winsys.TCPListener{row("::", port, 11)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 11, Likely: true}}},
		{"all IPv6 interfaces, IPv4 wildcard ask", []winsys.TCPListener{row("::", port, 11)},
			nil, nil, "0.0.0.0", []PortHolder{{PID: 11, Likely: true}}},
		{"all IPv6 interfaces, IPv6 ask", []winsys.TCPListener{row("::", port, 12)},
			nil, nil, "::1", []PortHolder{{PID: 12}}},
		{"IPv6 wildcard and IPv4 wildcard of one process", []winsys.TCPListener{
			row("::", port, 13), row("0.0.0.0", port, 13)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 13}}},
		{"exact address beats the likely wildcard", []winsys.TCPListener{
			row("::", port, 14), row("127.0.0.1", port, 14)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 14}}},
		{"all IPv4 interfaces, IPv6 ask", []winsys.TCPListener{row("0.0.0.0", port, 10)},
			nil, nil, "::1", nil},
		{"ask all interfaces, loopback held", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			nil, nil, "0.0.0.0", []PortHolder{{PID: 10}}},
		{"ask all interfaces, IPv6 loopback held", []winsys.TCPListener{row("::1", port, 10)},
			nil, nil, "0.0.0.0", nil},
		{"PID zero", []winsys.TCPListener{row("127.0.0.1", port, 0)},
			nil, nil, "127.0.0.1", nil},
		{"PID not in the snapshot", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 10}}},
		{"snapshot fails", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			nil, errors.New("snapshot closed"), "127.0.0.1", []PortHolder{{PID: 10}}},
		{"folder of a Windows path", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			[]winsys.ProcessEntry{proc(10, `\Tools\node.exe`)}, nil, "127.0.0.1",
			[]PortHolder{{PID: 10, Image: "node.exe"}}},
		{"folder of a slash path", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			[]winsys.ProcessEntry{proc(10, "/x/y.exe")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 10, Image: "y.exe"}}},
		{"folder after a colon", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			[]winsys.ProcessEntry{proc(10, "Tools:y.exe")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 10, Image: "y.exe"}}},
		{"a control character in the name", []winsys.TCPListener{row("127.0.0.1", port, 10)},
			[]winsys.ProcessEntry{proc(10, "bad\x07.exe")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 10, Image: ""}}},
		{"the system process", []winsys.TCPListener{row("127.0.0.1", port, 4)},
			[]winsys.ProcessEntry{proc(4, "System")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 4, Image: "System"}}},
		{"one entry per process, exact address first", []winsys.TCPListener{
			row("0.0.0.0", port, 10), row("127.0.0.1", port, 20), row("::", port, 20)},
			nil, nil, "127.0.0.1", []PortHolder{{PID: 20}, {PID: 10}}},
		{"this process", []winsys.TCPListener{row("127.0.0.1", port, 999)},
			[]winsys.ProcessEntry{proc(999, "spork.exe")}, nil, "127.0.0.1",
			[]PortHolder{{PID: 999, Image: "spork.exe", Self: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procCalls := 0
			pt := PortTable{
				Listeners: func() ([]winsys.TCPListener, error) { return tt.rows, nil },
				Processes: func() ([]winsys.ProcessEntry, error) {
					procCalls++
					return tt.procs, tt.procErr
				},
				SelfPID: 999,
			}
			got, err := pt.Holders(context.Background(), netip.MustParseAddr(tt.ask), port)
			if err != nil {
				t.Fatalf("Holders: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Holders = %+v, want %+v", got, tt.want)
			}
			if (procCalls > 0) != (len(tt.want) > 0) {
				t.Errorf("the snapshot was read %d times for %d holders", procCalls, len(tt.want))
			}
		})
	}
}

func TestPortTableFailures(t *testing.T) {
	boom := errors.New("table closed")
	pt := PortTable{Listeners: func() ([]winsys.TCPListener, error) { return nil, boom }}
	if _, err := pt.Holders(context.Background(), netip.MustParseAddr("127.0.0.1"), 7775); !errors.Is(err, boom) {
		t.Errorf("listener error = %v, want it wrapped", err)
	}

	called := false
	pt = PortTable{Listeners: func() ([]winsys.TCPListener, error) { called = true; return nil, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pt.Holders(ctx, netip.MustParseAddr("127.0.0.1"), 7775); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v, want context.Canceled", err)
	}
	if called {
		t.Error("the listeners were read with a cancelled context")
	}
}

func TestHolderWords(t *testing.T) {
	tests := []struct {
		name    string
		holders []PortHolder
		who     string
		todo    string
	}{
		{"no holder", nil, "", ""},
		{"this daemon", []PortHolder{{PID: 10, Image: "x.test.exe", Self: true}},
			"this Spork daemon", "Set gateway.port to a port that no other listener of this daemon uses."},
		{"a program named spork.exe is not this daemon", []PortHolder{{PID: 77, Image: "spork.exe"}},
			"spork.exe (process ID 77)", "Stop that program, or set gateway.port to another port."},
		{"a named program", []PortHolder{{PID: 4120, Image: "node.exe"}},
			"node.exe (process ID 4120)", "Stop that program, or set gateway.port to another port."},
		{"an unnamed program", []PortHolder{{PID: 4120}},
			"a program with process ID 4120", "Stop that program, or set gateway.port to another port."},
		{"the System process", []PortHolder{{PID: 4, Image: "System"}},
			"Windows (the System process, process ID 4)", "Set gateway.port to another port."},
		{"the System process without a name", []PortHolder{{PID: 4}},
			"Windows (the System process, process ID 4)", "Set gateway.port to another port."},
		{"this process sorts second", []PortHolder{{PID: 10, Image: "node.exe"}, {PID: 20, Image: "daemon.test.exe", Self: true}},
			"node.exe (process ID 10)", "Stop that program, or set gateway.port to another port."},
		{"this process sorts first, one other", []PortHolder{{PID: 20, Image: "daemon.test.exe", Self: true}, {PID: 10, Image: "node.exe"}},
			"this Spork daemon and 1 other program", "Set gateway.port to a port that no other listener of this daemon uses."},
		{"two programs", []PortHolder{{PID: 10, Image: "node.exe"}, {PID: 11, Image: "go.exe"}},
			"node.exe (process ID 10) and 1 other program", "Stop those programs, or set gateway.port to another port."},
		{"three programs", []PortHolder{{PID: 10, Image: "node.exe"}, {PID: 11}, {PID: 12}},
			"node.exe (process ID 10) and 2 other programs", "Stop those programs, or set gateway.port to another port."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			who, todo := HolderWords(tt.holders, "gateway.port")
			if who != tt.who || todo != tt.todo {
				t.Errorf("HolderWords = %q, %q; want %q, %q", who, todo, tt.who, tt.todo)
			}
		})
	}
}

func TestHeldBy(t *testing.T) {
	ctx := context.Background()
	addr := netip.MustParseAddr("127.0.0.1")
	bind := inUse("x")

	if got := HeldBy(ctx, nil, addr, 7775, bind); !errors.Is(got, bind) {
		t.Errorf("nil holders: got %v, want the bind error", got)
	}
	failing := &fakeHolders{err: errors.New("table closed")}
	if got := HeldBy(ctx, failing, addr, 7775, bind); !errors.Is(got, bind) {
		t.Errorf("failed lookup: got %v, want the bind error", got)
	}
	empty := &fakeHolders{}
	if got := HeldBy(ctx, empty, addr, 7775, bind); !errors.Is(got, bind) {
		t.Errorf("empty answer: got %v, want the bind error", got)
	}

	found := &fakeHolders{found: []PortHolder{{PID: 4120, Image: "node.exe"}}}
	got := HeldBy(ctx, found, addr, 7775, bind)
	var held *PortHeld
	if !errors.As(got, &held) || len(held.Holders) != 1 {
		t.Fatalf("found: got %v, want a *PortHeld with one holder", got)
	}
	if !errors.Is(got, syscall.EADDRINUSE) || !addressInUse(got) {
		t.Error("the wrapped error is not read as in use")
	}
	if want := []string{"127.0.0.1:7775"}; !reflect.DeepEqual(found.asked, want) {
		t.Errorf("asked = %v, want %v", found.asked, want)
	}
}

func TestBindFailureNamesTheHolder(t *testing.T) {
	const holder = "is in use by node.exe (process ID 4120). Stop that program, or set gateway.port to another port."
	tests := []struct {
		name    string
		host    string
		lan     bool
		failing string
		want    string
	}{
		{"IPv4 loopback", "127.0.0.1", false, "127.0.0.1:7775",
			"The address 127.0.0.1:7775 " + holder},
		{"IPv6 loopback", "127.0.0.1", false, "[::1]:7775",
			"The address [::1]:7775 " + holder},
		{"every address", "0.0.0.0", true, "0.0.0.0:7775",
			"The address 0.0.0.0:7775 " + holder},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &scripted{fail: func(address string, _ int) error {
				if address == tt.failing {
					return inUse(address)
				}
				return nil
			}}
			b, _, _ := newBinder(s)
			b.lan = tt.lan
			f := &fakeHolders{found: []PortHolder{{PID: 4120, Image: "node.exe"}}}
			b.holders = f

			_, err := b.listen(context.Background(), tt.host, 7775)
			var ge *Error
			if !errors.As(err, &ge) || ge.Code != CodePortInUse {
				t.Fatalf("error = %v, want code %s", err, CodePortInUse)
			}
			if ge.Message != tt.want {
				t.Errorf("message = %q, want %q", ge.Message, tt.want)
			}
			if want := []string{tt.failing}; !reflect.DeepEqual(f.asked, want) {
				t.Errorf("asked = %v, want %v", f.asked, want)
			}
			var held *PortHeld
			if !errors.As(err, &held) {
				t.Error("the error does not carry the holders")
			}
		})
	}
}

func TestBindFailureKeepsTheMessageWithoutAHolder(t *testing.T) {
	const want = "Another program holds 127.0.0.1:7775. Close that program, or set gateway.port to a free port."
	tests := []struct {
		name    string
		holders PortHolders
	}{
		{"no holder found", &fakeHolders{}},
		{"the lookup fails", &fakeHolders{err: errors.New("table closed")}},
		{"no lookup", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &scripted{fail: func(address string, _ int) error { return inUse(address) }}
			b, _, _ := newBinder(s)
			b.holders = tt.holders

			_, err := b.listen(context.Background(), "127.0.0.1", 7775)
			var ge *Error
			if !errors.As(err, &ge) || ge.Code != CodePortInUse {
				t.Fatalf("error = %v, want code %s", err, CodePortInUse)
			}
			if ge.Message != want {
				t.Errorf("message = %q, want %q", ge.Message, want)
			}
			var held *PortHeld
			if errors.As(err, &held) {
				t.Error("the error carries holders, want none")
			}
			if strings.Contains(ge.Message, "table closed") {
				t.Error("the message shows the lookup error")
			}
		})
	}
}

func TestHolderUse(t *testing.T) {
	if got := HolderUse(nil); got != "" {
		t.Errorf("no holder: HolderUse = %q, want empty", got)
	}
	if got := HolderUse([]PortHolder{{PID: 4120, Image: "node.exe"}}); got != "is in use by" {
		t.Errorf("certain holder: HolderUse = %q, want %q", got, "is in use by")
	}
	if got := HolderUse([]PortHolder{{PID: 4120, Image: "node.exe", Likely: true}}); got != "is in use, probably by" {
		t.Errorf("likely holder: HolderUse = %q, want %q", got, "is in use, probably by")
	}
}

func TestBindFailureWordings(t *testing.T) {
	tests := []struct {
		name    string
		holders []PortHolder
		want    string
	}{
		{"likely holder", []PortHolder{{PID: 4120, Image: "node.exe", Likely: true}},
			"The address 127.0.0.1:7775 is in use, probably by node.exe (process ID 4120). Stop that program, or set gateway.port to another port."},
		{"the System process", []PortHolder{{PID: 4, Image: "System"}},
			"The address 127.0.0.1:7775 is in use by Windows (the System process, process ID 4). Set gateway.port to another port."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &scripted{fail: func(address string, _ int) error {
				if address == "127.0.0.1:7775" {
					return inUse(address)
				}
				return nil
			}}
			b, _, _ := newBinder(s)
			b.holders = &fakeHolders{found: tt.holders}
			_, err := b.listen(context.Background(), "127.0.0.1", 7775)
			var ge *Error
			if !errors.As(err, &ge) || ge.Code != CodePortInUse {
				t.Fatalf("error = %v, want code %s", err, CodePortInUse)
			}
			if ge.Message != tt.want {
				t.Errorf("message = %q, want %q", ge.Message, tt.want)
			}
		})
	}
}

func TestBindFailureSkipsPortZero(t *testing.T) {
	f := &fakeHolders{found: []PortHolder{{PID: 4120, Image: "node.exe"}}}
	b, _, _ := newBinder(&scripted{})
	b.holders = f
	err := b.bindFailure(context.Background(), "127.0.0.1", 0, inUse("x"))
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != CodePortInUse {
		t.Fatalf("error = %v, want code %s", err, CodePortInUse)
	}
	if want := "Another program holds 127.0.0.1:0. Close that program, or set gateway.port to a free port."; ge.Message != want {
		t.Errorf("message = %q, want %q", ge.Message, want)
	}
	if len(f.asked) != 0 {
		t.Errorf("the lookup ran for port 0: asked %v", f.asked)
	}
}

func TestPortTableOutOfRange(t *testing.T) {
	for _, port := range []int{0, -1, 65536} {
		called := false
		pt := PortTable{Listeners: func() ([]winsys.TCPListener, error) { called = true; return nil, nil }}
		got, err := pt.Holders(context.Background(), netip.MustParseAddr("127.0.0.1"), port)
		if err != nil || got != nil {
			t.Errorf("port %d: Holders = %v, %v; want nil, nil", port, got, err)
		}
		if called {
			t.Errorf("port %d: the tables were read", port)
		}
	}
}
