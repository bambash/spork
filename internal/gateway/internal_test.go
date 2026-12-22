package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// noTargets is a fleet with no instance.
type noTargets struct{}

func (noTargets) Targets() []Target { return nil }

// The error log of the proxy is discarded, so a broken reply writes nothing
// to the standard logger.
func TestTheErrorLogOfTheProxyIsDiscarded(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if g.proxy.ErrorLog == nil || g.proxy.ErrorLog.Writer() != io.Discard {
		t.Error("the error log of the proxy is not io.Discard")
	}
}

func TestRefuseNonLoopback(t *testing.T) {
	for address, ok := range map[string]bool{
		"127.0.0.1:80": true, "[::1]:80": true, "127.9.9.9:1": true, "[::ffff:127.0.0.1]:80": true,
		"192.168.1.5:80": false, "0.0.0.0:80": false, "[::]:80": false, "192.0.2.1:9": false, "[2001:db8::1]:80": false,
		"localhost:80": false, "garbage": false,
	} {
		if got := refuseNonLoopback(context.Background(), "tcp", address, nil) == nil; got != ok {
			t.Errorf("%s: allowed = %v, want %v", address, got, ok)
		}
	}
}

func TestErrorClassifiers(t *testing.T) {
	bind := func(errno error) error {
		return &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", errno)}
	}
	if !addressInUse(bind(syscall.EADDRINUSE)) {
		t.Error("EADDRINUSE is not read as in use")
	}
	if addressInUse(bind(syscall.EADDRNOTAVAIL)) || addressInUse(errors.New("other")) {
		t.Error("another error is read as in use")
	}
	if !addressMissing(bind(syscall.EADDRNOTAVAIL)) || !addressMissing(bind(syscall.EAFNOSUPPORT)) {
		t.Error("a missing address is not read as missing")
	}
	if addressMissing(bind(syscall.EADDRINUSE)) {
		t.Error("in use is read as missing")
	}
	if runtime.GOOS == "windows" {
		if !addressInUse(bind(wsaEADDRINUSE)) || !addressInUse(bind(wsaEACCES)) {
			t.Error("the Winsock errors for an address in use are not read")
		}
		if !addressMissing(bind(wsaEADDRNOTAVAIL)) || !addressMissing(bind(wsaEAFNOSUPPORT)) {
			t.Error("the Winsock errors for a missing address are not read")
		}
	}
}

// tracked is a listener that remembers that it was closed.
type tracked struct {
	net.Listener
	closed bool
}

func (l *tracked) Close() error { l.closed = true; return l.Listener.Close() }

// scripted is a bind function that a test controls, over real listeners.
type scripted struct {
	mu      sync.Mutex
	calls   []string
	fail    func(address string, call int) error
	opened  []*tracked
	perAddr map[string]int
}

func (s *scripted) bind(ctx context.Context, address string) (net.Listener, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, address)
	if s.perAddr == nil {
		s.perAddr = map[string]int{}
	}
	s.perAddr[address]++
	if s.fail != nil {
		if err := s.fail(address, s.perAddr[address]); err != nil {
			return nil, err
		}
	}
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	l := &tracked{Listener: real}
	s.opened = append(s.opened, l)
	return l, nil
}

func inUse(address string) error {
	return &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
}

func newBinder(s *scripted) (*binder, *fake.ManualClock, *logBuf) {
	clock := fake.NewManualClock(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	logs := &logBuf{}
	return &binder{clock: clock, log: slog.New(slog.NewTextHandler(logs, nil)), bind: s.bind}, clock, logs
}

type logBuf struct {
	mu sync.Mutex
	sb strings.Builder
}

func (b *logBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sb.Write(p)
}

func (b *logBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sb.String()
}

func TestListenRetriesAnAddressInUseForOneSecond(t *testing.T) {
	// The address is free on the 5th try, which is 200 ms later.
	s := &scripted{fail: func(address string, call int) error {
		if address == "127.0.0.1:7775" && call < 5 {
			return inUse(address)
		}
		return nil
	}}
	b, clock, _ := newBinder(s)
	start := clock.Now()
	ls, err := b.listen(context.Background(), "127.0.0.1", 7775)
	if err != nil || len(ls) != 2 {
		t.Fatalf("listen = %v, %v; want two listeners", ls, err)
	}
	if got := clock.Now().Sub(start); got != 4*retryEvery {
		t.Errorf("the gateway waited %v, want %v", got, 4*retryEvery)
	}

	// An address that stays in use gives port_in_use after one second.
	s = &scripted{fail: func(address string, call int) error {
		if address == "[::1]:7775" {
			return inUse(address)
		}
		return nil
	}}
	b, clock, _ = newBinder(s)
	start = clock.Now()
	ls, err = b.listen(context.Background(), "::1", 7775)
	var ge *Error
	if ls != nil || !errors.As(err, &ge) || ge.Code != CodePortInUse {
		t.Fatalf("listen = %v, %v; want port_in_use", ls, err)
	}
	if !strings.Contains(ge.Message, "[::1]:7775") {
		t.Errorf("the message %q does not name the address", ge.Message)
	}
	if got := clock.Now().Sub(start); got != retryFor {
		t.Errorf("the gateway waited %v, want %v", got, retryFor)
	}
	for _, l := range s.opened {
		if !l.closed {
			t.Error("a listener stayed open after the failure")
		}
	}
}

func TestListenWithoutIPv6HoldsIPv4Alone(t *testing.T) {
	s := &scripted{fail: func(address string, call int) error {
		if strings.HasPrefix(address, "[::1]") {
			return &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRNOTAVAIL)}
		}
		return nil
	}}
	b, _, logs := newBinder(s)
	for _, port := range []int{7775, 0} {
		ls, err := b.listen(context.Background(), "127.0.0.1", port)
		if err != nil || len(ls) != 1 || ls[0].(*tracked).closed {
			t.Fatalf("port %d: listen = %v, %v; want the IPv4 listener alone", port, ls, err)
		}
	}
	if got := strings.Count(logs.String(), "no IPv6 loopback"); got != 2 {
		t.Errorf("the log has %d notes, want one for each start", got)
	}
}

func TestListenWithPortZeroStartsAgainWhenTheSecondAddressIsTaken(t *testing.T) {
	v6 := 0
	s := &scripted{fail: func(address string, _ int) error {
		if strings.HasPrefix(address, "[::1]") {
			if v6++; v6 <= 2 {
				return inUse(address)
			}
		}
		return nil
	}}
	b, _, _ := newBinder(s)
	ls, err := b.listen(context.Background(), "::1", 0)
	if err != nil || len(ls) != 2 {
		t.Fatalf("listen = %v, %v", ls, err)
	}
	// Two IPv4 listeners were dropped on the way.
	closed := 0
	for _, l := range s.opened {
		if l.closed {
			closed++
		}
	}
	if closed != 2 {
		t.Errorf("%d listeners were closed, want 2", closed)
	}

	always := &scripted{fail: func(address string, _ int) error {
		if strings.HasPrefix(address, "[::1]") {
			return inUse(address)
		}
		return nil
	}}
	b, _, _ = newBinder(always)
	_, err = b.listen(context.Background(), "127.0.0.1", 0)
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != CodePortInUse {
		t.Fatalf("err = %v, want port_in_use", err)
	}
	if len(always.opened) != anyPortTries {
		t.Errorf("%d tries, want %d", len(always.opened), anyPortTries)
	}
	for _, l := range always.opened {
		if !l.closed {
			t.Error("a listener stayed open")
		}
	}
}

func TestListenRefusesWhatIsNotLoopback(t *testing.T) {
	for _, host := range []string{
		"0.0.0.0", "::", "192.168.1.20", "10.0.0.1", "8.8.8.8", "fe80::1", "::ffff:10.0.0.1",
		"::1%lo", "localhost", "example.com", "", " 127.0.0.1", "127.0.0.1:7775", "[::1]",
		"127.0.0.2", "127.8.9.10", "::ffff:127.0.0.2",
	} {
		s := &scripted{}
		b, _, _ := newBinder(s)
		ls, err := b.listen(context.Background(), host, 7775)
		var ge *Error
		if ls != nil || !errors.As(err, &ge) || ge.Code != CodeHostRefused {
			t.Errorf("host %q: listen = %v, %v; want gateway_host_refused", host, ls, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("host %q: the gateway tried to bind %v", host, s.calls)
		}
	}
	// With gateway.lan, another loopback address is still refused, and the
	// message names the setting.
	for _, host := range []string{"127.0.0.2", "127.8.9.10"} {
		s := &scripted{}
		b, _, _ := newBinder(s)
		b.lan = true
		_, err := b.listen(context.Background(), host, 7775)
		var ge *Error
		if !errors.As(err, &ge) || ge.Code != CodeHostRefused || !strings.Contains(ge.Message, "gateway.host") {
			t.Errorf("lan, host %q: err = %v; want gateway_host_refused that names gateway.host", host, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("lan, host %q: the gateway tried to bind %v", host, s.calls)
		}
	}
	for _, port := range []int{-1, 65536} {
		_, err := (&binder{bind: (&scripted{}).bind}).listen(context.Background(), "127.0.0.1", port)
		var ge *Error
		if !errors.As(err, &ge) || ge.Code != CodePortInvalid {
			t.Errorf("port %d: err = %v", port, err)
		}
	}
}

// TestTheSettingAndTheBindRefuseTheSameHosts: a gateway.host that the setting
// refuses is a host that the bind refuses, and the other way round. The bind
// is scripted, so the test takes the ports of the system and binds none of
// its own.
func TestTheSettingAndTheBindRefuseTheSameHosts(t *testing.T) {
	hosts := []string{
		"127.0.0.1", "::1", "::ffff:127.0.0.1", "127.0.0.2", "::ffff:127.0.0.2",
		"::1%eth0", "::ffff:127.0.0.1%eth0", "0.0.0.0", "::", "::%eth0",
		"192.0.2.10", "::ffff:192.0.2.10", "::ffff:192.0.2.10%eth0",
		"2001:db8::5", "2001:db8::5%eth0", "fe80::1", "fe80::1%eth0",
		"localhost", "", "127.0.0.1:7775", "[::1]",
	}
	for _, host := range hosts {
		for _, lan := range []bool{false, true} {
			cfg := config.Default()
			cfg.Gateway.Host, cfg.Gateway.LAN = host, lan
			settingRefuses := false
			for _, p := range cfg.Validate() {
				if p.Key == "gateway.host" {
					settingRefuses = true
				}
			}

			s := &scripted{}
			b, _, _ := newBinder(s)
			b.lan = lan
			ls, err := b.listen(context.Background(), host, 7775)
			for _, l := range ls {
				_ = l.Close()
			}
			var ge *Error
			bindRefuses := false
			if err != nil {
				if !errors.As(err, &ge) || ge.Code != CodeHostRefused {
					t.Fatalf("host %q, lan %v: bind err = %v, want gateway_host_refused", host, lan, err)
				}
				bindRefuses = true
			}
			if settingRefuses != bindRefuses {
				t.Errorf("host %q, lan %v: the setting refuses = %v and the bind refuses = %v; they must agree",
					host, lan, settingRefuses, bindRefuses)
			}
		}
	}
}

// The real thing, with the system's listeners: accepts both loopback
// addresses, returns the IPv4 listener first, with one port.
func TestListenOnLoopback(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1"} {
		t.Run(host, func(t *testing.T) {
			ls, err := ListenWith(ListenOptions{Clock: fake.NewManualClock(time.Now())}, host, 0)
			if err != nil {
				t.Fatalf("Listen: %v", err)
			}
			defer func() {
				for _, l := range ls {
					l.Close()
				}
			}()
			if len(ls) == 0 || ls[0].Addr().String()[:10] != "127.0.0.1:" {
				t.Fatalf("the first listener is %v, want 127.0.0.1", ls)
			}
			if len(ls) == 2 {
				a, b := ls[0].Addr().(*net.TCPAddr), ls[1].Addr().(*net.TCPAddr)
				if a.Port != b.Port || !b.IP.Equal(net.IPv6loopback) {
					t.Errorf("addresses %v and %v: want one port on 127.0.0.1 and [::1]", a, b)
				}
			}
		})
	}
}

// bothFamilies returns a listener on 127.0.0.1 and one on [::1] that share a
// port. Another program can hold that port on either family, so the helper
// tries a new port when the [::1] bind fails. It skips the test when this
// machine has no IPv6 loopback.
func bothFamilies(t *testing.T) (v4, v6 net.Listener, port int) {
	t.Helper()
	probe, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("this machine cannot bind [::1]: %v", err)
	}
	probe.Close()
	var last error
	for range 50 {
		l4, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen on 127.0.0.1: %v", err)
		}
		p := l4.Addr().(*net.TCPAddr).Port
		l6, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(p))
		if err == nil {
			return l4, l6, p
		}
		last = err
		l4.Close()
	}
	t.Fatalf("no port is free on both 127.0.0.1 and [::1] after 50 tries: %v", last)
	return nil, nil, 0
}

// When another program holds [::1] with the port, the gateway does not start
// and holds nothing.
func TestListenFailsWhenAnotherProgramHoldsTheIPv6Address(t *testing.T) {
	const attempts = 5
	var raced string
	for range attempts {
		v4, other, port := bothFamilies(t)
		// The gateway must bind 127.0.0.1 itself, so the test closes its
		// listener there. Another program can take the port in this gap.
		v4.Close()
		clock := fake.NewManualClock(time.Now())
		ls, err := ListenWith(ListenOptions{Clock: clock}, "127.0.0.1", port)
		var ge *Error
		if ls != nil || !errors.As(err, &ge) || ge.Code != CodePortInUse {
			other.Close()
			t.Fatalf("Listen = %v, %v; want port_in_use", ls, err)
		}
		if !strings.Contains(ge.Message, "[::1]:"+strconv.Itoa(port)) &&
			strings.Contains(ge.Message, "127.0.0.1:"+strconv.Itoa(port)) {
			// Another program took 127.0.0.1 in the gap. Try a new port.
			other.Close()
			raced = ge.Message
			continue
		}
		other.Close()
		if !strings.Contains(ge.Message, "[::1]:"+strconv.Itoa(port)) {
			t.Errorf("the message %q does not name the address", ge.Message)
		}
		// Nothing is left on 127.0.0.1: the port can be bound again.
		again, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			t.Fatalf("the failed start left 127.0.0.1:%d held: %v", port, err)
		}
		again.Close()
		return
	}
	t.Fatalf("all %d attempts raced for 127.0.0.1; last message %q", attempts, raced)
}

// The same with 127.0.0.1 held by another program.
func TestListenFailsWhenAnotherProgramHoldsTheIPv4Address(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := other.Addr().(*net.TCPAddr).Port
	ls, err := ListenWith(ListenOptions{Clock: fake.NewManualClock(time.Now())}, "::1", port)
	var ge *Error
	if ls != nil || !errors.As(err, &ge) || ge.Code != CodePortInUse {
		t.Fatalf("Listen = %v, %v; want port_in_use", ls, err)
	}
}

// Both listeners answer, and the Host list names only what is held.
func TestHoldOf(t *testing.T) {
	a, _ := net.Listen("tcp", "127.0.0.1:0")
	defer a.Close()
	h := holdOf([]net.Listener{a}, nil, nil)
	port := strconv.Itoa(a.Addr().(*net.TCPAddr).Port)
	if got, want := strings.Join(h.hosts, ","), "127.0.0.1:"+port+",localhost:"+port; got != want {
		t.Errorf("hosts = %s, want %s", got, want)
	}
	if got, want := strings.Join(h.origins, ","), "http://127.0.0.1:"+port+",http://localhost:"+port; got != want {
		t.Errorf("origins = %s, want %s", got, want)
	}
}

// reported is a listener whose Addr is a test value, so that a listener on
// every address can be tested without binding 0.0.0.0.
type reported struct {
	net.Listener
	addr net.Addr
}

func (l reported) Addr() net.Addr { return l.addr }

func TestListenWithLANBindsTheAddressThatTheHostNames(t *testing.T) {
	cases := []struct {
		host string
		want []string
	}{
		{"0.0.0.0", []string{"0.0.0.0:7775", "[::1]:7775"}},
		{"192.168.1.20", []string{"192.168.1.20:7775"}},
		{"2001:db8::5", []string{"[2001:db8::5]:7775"}},
		{"::ffff:192.168.1.20", []string{"192.168.1.20:7775"}},
		{"127.0.0.1", []string{"127.0.0.1:7775", "[::1]:7775"}},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			s := &scripted{}
			b, _, _ := newBinder(s)
			b.lan = true
			ls, err := b.listen(context.Background(), tc.host, 7775)
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			for _, l := range ls {
				_ = l.Close()
			}
			if got := strings.Join(s.calls, ","); got != strings.Join(tc.want, ",") {
				t.Errorf("binds = %s, want %s", got, strings.Join(tc.want, ","))
			}
		})
	}
}

// An address that no interface holds fails the bind with EADDRNOTAVAIL. The
// error must have the code host_refused, so that the API answers for the
// field of the host, and not a failure of the daemon.
func TestListenWithLANReportsAnAddressThatIsNotOfThisMachine(t *testing.T) {
	s := &scripted{fail: func(address string, call int) error {
		return &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EADDRNOTAVAIL)}
	}}
	b, _, _ := newBinder(s)
	b.lan = true
	ls, err := b.listen(context.Background(), "192.0.2.10", 7775)
	var ge *Error
	if ls != nil || !errors.As(err, &ge) || ge.Code != CodeHostRefused {
		t.Fatalf("listen = %v, %v; want gateway_host_refused", ls, err)
	}
	if want := []string{"192.0.2.10:7775"}; strings.Join(s.calls, ",") != strings.Join(want, ",") {
		t.Errorf("binds = %v, want %v", s.calls, want)
	}
}

func TestListenWithLANRefusesWhatIsNoIPAddress(t *testing.T) {
	for _, host := range []string{"fe80::1%eth0", "localhost", ""} {
		s := &scripted{}
		b, _, _ := newBinder(s)
		b.lan = true
		ls, err := b.listen(context.Background(), host, 7775)
		var ge *Error
		if ls != nil || !errors.As(err, &ge) || ge.Code != CodeHostRefused {
			t.Errorf("host %q: listen = %v, %v; want gateway_host_refused", host, ls, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("host %q: binds = %v, want none", host, s.calls)
		}
	}
}

// TestHoldOfOnEveryAddress checks the hosts of a listener on every address.
// The listener reports 0.0.0.0 and holds a real loopback socket.
func TestHoldOfOnEveryAddress(t *testing.T) {
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer real.Close()
	p := real.Addr().(*net.TCPAddr).Port
	every := reported{Listener: real, addr: &net.TCPAddr{IP: net.IPv4zero, Port: p}}
	machine := []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}
	h := holdOf([]net.Listener{every}, machine, nil)
	port := strconv.Itoa(p)
	// The listener reports IPv4 0.0.0.0, so it holds no [::1]: the second
	// listener of a bind on every address does that.
	want := strings.Join([]string{
		"127.0.0.1:" + port, "192.0.2.10:" + port, "[2001:db8::10]:" + port, "localhost:" + port,
	}, ",")
	if got := strings.Join(h.hosts, ","); got != want {
		t.Errorf("hosts = %s, want %s", got, want)
	}
	for _, host := range h.hosts {
		if got, want := h.origins[slices.Index(h.hosts, host)], "http://"+host; got != want {
			t.Errorf("origin of %s = %s, want %s", host, got, want)
		}
	}
	only := reported{Listener: real, addr: &net.TCPAddr{IP: netip.MustParseAddr("192.0.2.10").AsSlice(), Port: p}}
	if got, want := strings.Join(holdOf([]net.Listener{only}, nil, nil).hosts, ","), "192.0.2.10:"+port; got != want {
		t.Errorf("hosts of one address = %s, want %s", got, want)
	}
}

func TestHostMessageWithoutLocalhost(t *testing.T) {
	got := hostMessage(&held{hosts: []string{"192.0.2.10:7775"}})
	want := "Spork does not answer under this address. Use http://192.0.2.10:7775."
	if got != want {
		t.Errorf("hostMessage = %q, want %q", got, want)
	}
}

func TestRefuseUpgrade(t *testing.T) {
	if refuseUpgrade(&http.Response{StatusCode: http.StatusSwitchingProtocols}) == nil {
		t.Error("a 101 is not refused")
	}
	if refuseUpgrade(&http.Response{StatusCode: http.StatusOK}) != nil {
		t.Error("a 200 is refused")
	}
}

func TestUpstreamOfNeedsALoopbackIPLiteral(t *testing.T) {
	key := engine.NewSecret("k-0123456789")
	for url, ok := range map[string]bool{
		"http://127.0.0.1:8123": true, "http://[::1]:8123": true, "http://127.0.0.1:8123/": true,
		"http://localhost:8123": false, "http://127.0.0.1": false, "http://192.0.2.1:80": false,
		"http://0.0.0.0:80": false, "https://127.0.0.1:80": false, "http://127.0.0.1:80/x": false,
		"http://u:p@127.0.0.1:80": false, "http://example.com:80": false, "": false,
	} {
		_, err := upstreamOf(Target{Endpoint: engine.Endpoint{BaseURL: url, Key: key}})
		if (err == nil) != ok {
			t.Errorf("%q: err = %v, want usable: %v", url, err, ok)
		}
	}
}

func TestNetworkOf(t *testing.T) {
	tests := []struct {
		address, want string
	}{
		{"127.0.0.1:7775", "tcp4"},
		{"0.0.0.0:7775", "tcp4"},
		{"192.0.2.10:0", "tcp4"},
		{"[::1]:7775", "tcp6"},
		{"[::]:7775", "tcp6"},
		{"[::ffff:192.0.2.10]:7775", "tcp4"},
		{"localhost:7775", "tcp"},
		{"no port", "tcp"},
	}
	for _, tt := range tests {
		if got := networkOf(tt.address); got != tt.want {
			t.Errorf("networkOf(%q) = %q, want %q", tt.address, got, tt.want)
		}
	}
}

// TestRetryAfterOf: a load that a model conversion refuses gets the longer
// retry; every other answer keeps the short one, and so does no failure.
func TestRetryAfterOf(t *testing.T) {
	tests := []struct {
		name string
		f    *LoadFailure
		want string
	}{
		{"no failure", nil, "10"},
		{"refused setting", &LoadFailure{Class: "refused_setting"}, "10"},
		{"prep running", &LoadFailure{Class: prepRunningClass}, "60"},
	}
	for _, tt := range tests {
		if got := retryAfterOf(tt.f); got != tt.want {
			t.Errorf("%s: retryAfterOf = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestTheKeyCheckOfARequestDoesNotWait: a check makes one try to read the key
// file, and the other methods keep the wait.
func TestTheKeyCheckOfARequestDoesNotWait(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, keysFileName), []byte(`{"version": 1, "keys": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	k := NewKeys(KeysOptions{Dir: dir, Logger: slog.New(slog.DiscardHandler)})
	onces, waits := 0, 0
	k.readOnce = func(string, any) error {
		onces++
		return errors.New("held")
	}
	k.readWait = func(string, any) error {
		waits++
		return errors.New("held")
	}
	for range 3 {
		_, verdict, err := k.Check("spork_value")
		if err == nil || verdict != KeyRefused {
			t.Fatalf("Check = %v, %v; want an error and KeyRefused", verdict, err)
		}
	}
	if onces != 3 || waits != 0 {
		t.Errorf("reads with one try = %d and with the wait = %d, want 3 and 0", onces, waits)
	}
	if _, err := k.List(); err == nil {
		t.Fatal("List on a file that cannot be read gave no error")
	}
	if waits != 1 {
		t.Errorf("List made %d reads with the wait, want 1", waits)
	}
}

// TestAChangedKeyFileThatCannotBeReadRefusesTheOldKeys: while a changed key
// file cannot be read, the keys in memory are not used, so a revoked key does
// not work. When the file reads again, the key matches.
func TestAChangedKeyFileThatCannotBeReadRefusesTheOldKeys(t *testing.T) {
	dir := t.TempDir()
	k := NewKeys(KeysOptions{Dir: dir, Logger: slog.New(slog.DiscardHandler)})
	_, value, err := k.Create("laptop", ScopeInference)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check before the change = %v, %v; want KeyMatched", verdict, err)
	}

	// Changing the size makes the next check read the file again.
	path := filepath.Join(dir, keysFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	good := k.readOnce
	k.readOnce = func(string, any) error { return errors.New("held") }
	_, verdict, err := k.Check(value)
	if err == nil {
		t.Fatal("Check of a changed file that cannot be read gave no error")
	}
	if verdict == KeyMatched {
		t.Fatal("the old key matched while the changed file cannot be read")
	}

	k.readOnce = good
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Errorf("Check after the file reads again = %v, %v; want KeyMatched", verdict, err)
	}
}

// The further addresses join the names of a listener that is not on loopback,
// after the addresses of the machine and before localhost, once each.
func TestHoldOfFurtherAddresses(t *testing.T) {
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer real.Close()
	p := real.Addr().(*net.TCPAddr).Port
	port := strconv.Itoa(p)
	further := []netip.Addr{netip.MustParseAddr("192.168.1.30"), netip.MustParseAddr("10.0.0.5")}

	every := reported{Listener: real, addr: &net.TCPAddr{IP: net.IPv4zero, Port: p}}
	machine := []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	t.Run("every address", func(t *testing.T) {
		h := holdOf([]net.Listener{every}, machine, further)
		want := strings.Join([]string{
			"127.0.0.1:" + port, "192.0.2.10:" + port, "192.168.1.30:" + port, "10.0.0.5:" + port, "localhost:" + port,
		}, ",")
		if got := strings.Join(h.hosts, ","); got != want {
			t.Errorf("hosts = %s, want %s", got, want)
		}
		for i, host := range h.hosts {
			if h.origins[i] != "http://"+host {
				t.Errorf("origin of %s = %s", host, h.origins[i])
			}
		}
	})
	t.Run("one address", func(t *testing.T) {
		one := reported{Listener: real, addr: &net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: p}}
		h := holdOf([]net.Listener{one}, nil, further)
		want := "192.168.1.20:" + port + ",192.168.1.30:" + port + ",10.0.0.5:" + port
		if got := strings.Join(h.hosts, ","); got != want {
			t.Errorf("hosts = %s, want %s", got, want)
		}
	})
	t.Run("loopback only does not join", func(t *testing.T) {
		h := holdOf([]net.Listener{real}, machine, further)
		want := "127.0.0.1:" + port + ",localhost:" + port
		if got := strings.Join(h.hosts, ","); got != want {
			t.Errorf("hosts = %s, want %s", got, want)
		}
	})
	t.Run("an address that is also an interface address comes once", func(t *testing.T) {
		h := holdOf([]net.Listener{every}, []netip.Addr{netip.MustParseAddr("192.168.1.30")}, further)
		if n := strings.Count(strings.Join(h.hosts, ","), "192.168.1.30:"+port); n != 1 {
			t.Errorf("192.168.1.30 is held %d times, want once: %v", n, h.hosts)
		}
	})
}

// On the network, a refused Host gets the text that names the setting and no
// address. The loopback message names 127.0.0.1 and localhost, and no setting.
func TestHostMessageOnTheNetwork(t *testing.T) {
	network := &held{
		hosts:   []string{"192.168.1.20:7775", "10.0.0.5:7775", "127.0.0.1:7775", "localhost:7775"},
		network: true,
	}
	got := hostMessage(network)
	want := "Spork does not answer under this address. Use an IP address of the machine that runs Spork, " +
		"with the port of the gateway, not a host name. The Settings page lists the addresses under Base URL for clients. " +
		"An address that forwards to that machine must be in network.addresses."
	if got != want {
		t.Errorf("hostMessage = %q, want %q", got, want)
	}
	for _, part := range []string{"192.168.1.20", "10.0.0.5", "127.0.0.1", "localhost", "7775"} {
		if strings.Contains(got, part) {
			t.Errorf("the message holds %q, which names an address", part)
		}
	}
	loopback := &held{hosts: []string{"127.0.0.1:7775", "localhost:7775"}}
	if got, want := hostMessage(loopback), "Spork does not answer under this address. Use http://127.0.0.1:7775 or http://localhost:7775."; got != want {
		t.Errorf("loopback hostMessage = %q, want %q", got, want)
	}
}
