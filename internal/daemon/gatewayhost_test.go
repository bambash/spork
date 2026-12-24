package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/gateway"
)

// noTargets is a fleet with no instance.
type noTargets struct{}

func (noTargets) Targets() []gateway.Target { return nil }

// scriptedListen replaces the bind of the gateway. It records each call, and
// fails the calls that the test names. A call that works binds a real socket
// on 127.0.0.1 with a port that the system chooses.
type scriptedListen struct {
	mu    sync.Mutex
	calls []string
	fail  map[int]error
	// named makes each listener report the address that the call asked for,
	// so a test can compare addresses. No released port is bound again: the
	// system can give it to another program in between. An address that has an
	// open listener is in use. A named address is never dialed: 7775 is the
	// default gateway port, so a request to it could reach a program that is
	// not part of the test.
	named bool
	open  map[string]bool
}

func (s *scriptedListen) listen(host string, port int, _ bool) ([]net.Listener, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := net.JoinHostPort(host, strconv.Itoa(port))
	s.calls = append(s.calls, asked)
	if err := s.fail[len(s.calls)]; err != nil {
		return nil, err
	}
	if s.named && s.open[asked] {
		return nil, inUseErr()
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if !s.named {
		return []net.Listener{l}, nil
	}
	addr, err := netip.ParseAddrPort(asked)
	if err != nil {
		_ = l.Close()
		return nil, err
	}
	if s.open == nil {
		s.open = map[string]bool{}
	}
	s.open[asked] = true
	return []net.Listener{&namedListener{Listener: l, addr: net.TCPAddrFromAddrPort(addr), closed: func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.open, asked)
	}}}, nil
}

// namedListener reports the address that it was asked for, not the address of
// its socket.
type namedListener struct {
	net.Listener
	addr   net.Addr
	once   sync.Once
	closed func()
}

// Addr returns the address that the call asked for.
func (l *namedListener) Addr() net.Addr { return l.addr }

// Close closes the socket and frees the address. Only the first call frees it,
// because a later listener can have the address by then.
func (l *namedListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(l.closed)
	return err
}

func (s *scriptedListen) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

// openNames returns the addresses that have an open named listener, sorted.
func (s *scriptedListen) openNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for name := range s.open {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// inUseErr is the bind error of an address that another program holds.
func inUseErr() error {
	return &gateway.Error{Code: gateway.CodePortInUse, Message: "held"}
}

// newTestHost builds a gateway host on a temporary home. Its bind is
// scripted, and its first gateway listens on 127.0.0.1:7775 in the record.
func newTestHost(t *testing.T, s *scriptedListen) *gatewayHost {
	t.Helper()
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	h := &gatewayHost{
		layout:  layout,
		targets: noTargets{},
		keys:    gateway.NewKeys(gateway.KeysOptions{Dir: layout.StateDir(), Logger: slog.New(slog.DiscardHandler)}),
		log:     slog.New(slog.DiscardHandler),
		addrs:   func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil },
		listen:  s.listen,
		pid:     os.Getpid(),
	}
	first, err := h.bind("127.0.0.1", 7775, false)
	if err != nil {
		t.Fatal(err)
	}
	h.cur.Store(first)
	t.Cleanup(func() { _ = h.shutdown(context.Background()) })
	return h
}

// createKey makes an API key in the store of the host, so that an address
// that other machines reach can be saved. It returns the ID.
func createKey(t *testing.T, h *gatewayHost) string {
	t.Helper()
	info, _, err := h.keys.Create("test-runner", gateway.ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}

// dials reports whether a TCP connection opens to addr.
func dials(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// codesOf returns the codes of the problems in err, in order.
func codesOf(err error) []string {
	var out []string
	if err == nil {
		return out
	}
	errs := []error{err}
	if list, ok := err.(interface{ Unwrap() []error }); ok {
		errs = list.Unwrap()
	}
	for _, e := range errs {
		var p config.Problem
		if errors.As(e, &p) {
			out = append(out, p.Code)
		}
	}
	return out
}

func TestGatewayProblems(t *testing.T) {
	with := func(host string, port int, lan bool) config.Config {
		cfg := config.Default()
		cfg.Gateway = config.Gateway{Host: host, Port: port, LAN: lan}
		return cfg
	}
	noLogs := with("127.0.0.1", 7750, false)
	noLogs.Logs.MaxFiles = 0
	tests := []struct {
		name    string
		cfg     config.Config
		control int
		want    []string
	}{
		{"a loopback address on a free port", with("127.0.0.1", 7750, false), 0, nil},
		{"a host name", with("localhost", 7750, false), 0, []string{config.CodeInvalidHost}},
		{"port 0", with("127.0.0.1", 0, false), 0, []string{config.CodePortOutOfRange}},
		{"the port of the control listener in the file", with("127.0.0.1", 8765, false), 0, []string{config.CodePortsEqual}},
		{"the port of the control listener that runs", with("127.0.0.1", 45678, false), 45678, []string{config.CodePortsEqual}},
		{"an address for other machines without the switch", with("192.0.2.10", 7750, false), 0, []string{config.CodeLANRequiredForHost}},
		{"a problem of another setting does not count", noLogs, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := gatewayProblems(tt.cfg, tt.control)
			got := codesOf(err)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("codes = %v, want %v (error: %v)", got, tt.want, err)
			}
		})
	}
}

func TestLanFor(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": false, "::1": false, "::ffff:127.0.0.1": false, "localhost": false,
		"0.0.0.0": true, "192.0.2.10": true, "2001:db8::5": true,
	} {
		if got := lanFor(host); got != want {
			t.Errorf("lanFor(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestAnOverlappingAddressOnTheSamePortIsBoundAfterTheOldListenerCloses(t *testing.T) {
	s := &scriptedListen{fail: map[int]error{2: inUseErr()}}
	h := newTestHost(t, s)
	createKey(t, h)
	old := h.cur.Load()
	got, err := h.ApplyGateway(context.Background(), apitypes.GatewaySettingsRequest{Host: "0.0.0.0", Port: old.port})
	if err != nil {
		t.Fatalf("ApplyGateway: %v", err)
	}
	calls := s.called()
	want := []string{"127.0.0.1:7775", net.JoinHostPort("0.0.0.0", strconv.Itoa(old.port)), net.JoinHostPort("0.0.0.0", strconv.Itoa(old.port))}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Errorf("binds = %v, want %v", calls, want)
	}
	cur := h.cur.Load()
	if dials(old.addr) {
		t.Errorf("the old address %s still accepts", old.addr)
	}
	if cur.host != "0.0.0.0" || !dials(cur.addr) {
		t.Errorf("the gateway = %s on %q, want 0.0.0.0 and an address that dials", cur.host, cur.addr)
	}
	if !got.LAN || !containsText(got.ClientURLs, "http://192.0.2.10:"+strconv.Itoa(cur.port)+"/v1") {
		t.Errorf("settings = %+v, want LAN and the URL of the machine address", got)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Gateway{Host: "0.0.0.0", Port: old.port, LAN: true, LoadOnDemand: true, OnDemandEngines: []string{"basalt"}}); !reflect.DeepEqual(cfg.Gateway, want) {
		t.Errorf("saved gateway = %+v, want %+v", cfg.Gateway, want)
	}
}

func TestAFailedOverlappingBindBindsTheOldAddressAgain(t *testing.T) {
	s := &scriptedListen{fail: map[int]error{2: inUseErr(), 3: inUseErr()}}
	h := newTestHost(t, s)
	createKey(t, h)
	old := h.cur.Load()
	_, err := h.ApplyGateway(context.Background(), apitypes.GatewaySettingsRequest{Host: "0.0.0.0", Port: old.port})
	if got := codeOf(err); got != "port_in_use" {
		t.Fatalf("error = %v, want port_in_use", err)
	}
	calls := s.called()
	if last := calls[len(calls)-1]; last != net.JoinHostPort("127.0.0.1", strconv.Itoa(old.port)) {
		t.Errorf("the last bind = %s, want the old address", last)
	}
	cur := h.cur.Load()
	if cur.host != "127.0.0.1" || !dials(cur.addr) {
		t.Errorf("the gateway = %s on %q, want the old address that dials", cur.host, cur.addr)
	}
	if _, err := os.Stat(h.layout.ConfigFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the config file exists after a failed bind: %v", err)
	}
}

func TestWhenNoBindWorksTheGatewayListensOnNothingAndTheChatStillWorks(t *testing.T) {
	s := &scriptedListen{fail: map[int]error{2: inUseErr(), 3: inUseErr(), 4: inUseErr()}}
	h := newTestHost(t, s)
	createKey(t, h)
	old := h.cur.Load()
	ctx := context.Background()
	_, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "0.0.0.0", Port: old.port})
	if got := codeOf(err); got != "port_in_use" {
		t.Fatalf("error = %v, want port_in_use", err)
	}
	if h.GatewayPort() != 0 {
		t.Errorf("GatewayPort = %d, want 0 while the gateway listens on nothing", h.GatewayPort())
	}
	settings, err := h.GatewaySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings.BoundAddr != "" || len(settings.ClientURLs) != 0 {
		t.Errorf("settings = %+v, want no bound address and no client URL", settings)
	}
	rec := httptest.NewRecorder()
	h.Internal().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("the chat route answered %d, want 200", rec.Code)
	}
	if _, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: old.port}); err != nil {
		t.Fatalf("a later change: %v", err)
	}
	if h.GatewayPort() == 0 {
		t.Error("GatewayPort = 0 after a change that bound")
	}
}

// codeOf returns the code of a gateway or config error, or an empty text.
func codeOf(err error) string {
	var ge *gateway.Error
	if errors.As(err, &ge) {
		return string(ge.Code)
	}
	var p config.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func containsText(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// newControl returns the control client of a running daemon.
func newControl(t *testing.T, r *running) *control {
	t.Helper()
	tokenFile, err := os.ReadFile(r.opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	return &control{
		t:     t,
		base:  "http://" + r.info.ControlAddr,
		host:  r.info.ControlAddr,
		token: strings.TrimSpace(string(tokenFile)),
		http:  &http.Client{Transport: &http.Transport{Proxy: nil}},
	}
}

// putGateway sends a PUT of the gateway settings. It returns the status, the
// answer and the error of the answer.
func putGateway(a *control, host string, port int) (int, apitypes.GatewaySettings, apitypes.ErrorInfo) {
	a.t.Helper()
	status, data := a.do(http.MethodPut, "/api/v1/settings/gateway", fmt.Sprintf(`{"host":%q,"port":%d}`, host, port), a.token)
	var settings apitypes.GatewaySettings
	var body apitypes.ErrorBody
	if status == http.StatusOK {
		_ = json.Unmarshal([]byte(data), &settings)
	} else {
		_ = json.Unmarshal([]byte(data), &body)
	}
	return status, settings, body.Error
}

// answers reports whether a gateway at addr answers its health route.
func answers(addr string) bool {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Get("http://" + addr + "/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// startReady starts a demo model, waits for it to be ready, and kills its
// engine at the end of the test when the test failed.
func startReady(t *testing.T, a *control) apitypes.Instance {
	t.Helper()
	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) == 0 {
		t.Fatal("no demo model")
	}
	var started apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", fmt.Sprintf(`{"model":%q}`, models.Models[0].ID), http.StatusAccepted, &started)
	deadline := time.Now().Add(60 * time.Second)
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		for _, in := range list.Instances {
			if in.ID != started.ID {
				continue
			}
			if in.State == apitypes.InstanceReady {
				t.Cleanup(func() {
					if p, err := os.FindProcess(in.PID); err == nil && processExists(in.PID) {
						_ = p.Kill()
					}
				})
				return in
			}
			if in.State == apitypes.InstanceFailed {
				t.Fatalf("the instance failed: %+v", in)
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the instance did not get ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// demoDaemon starts a demo daemon whose engines take one free port.
func demoDaemon(t *testing.T) (*running, *control) {
	t.Helper()
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	return r, newControl(t, r)
}

// Acceptance 1: a PUT moves the gateway to a new port while a model is
// ready. The model keeps running and answers on the new port.
func TestAPutMovesTheGatewayToANewPortWhileAModelIsReady(t *testing.T) {
	r, a := demoDaemon(t)
	in := startReady(t, a)
	old := r.info.GatewayAddr
	newPort := freePort(t)
	newAddr := "127.0.0.1:" + strconv.Itoa(newPort)

	status, settings, _ := putGateway(a, "127.0.0.1", newPort)
	if status != http.StatusOK {
		t.Fatalf("PUT status = %d", status)
	}
	if settings.BoundAddr != newAddr || !reflect.DeepEqual(settings.ClientURLs, []string{"http://" + newAddr + "/v1"}) {
		t.Errorf("settings = %+v, want %s", settings, newAddr)
	}
	chatBody := fmt.Sprintf(`{"model":%q,"stream":false,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`, in.ServedName)
	if status, body := chat(t, "http://"+newAddr+"/v1/chat/completions", "", chatBody); status != http.StatusOK {
		t.Errorf("chat on the new port: status = %d: %s", status, body)
	}
	if answers(old) {
		t.Errorf("the old address %s still answers", old)
	}
	var list apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	found := false
	for _, got := range list.Instances {
		if got.ID == in.ID {
			found = got.State == apitypes.InstanceReady && got.PID == in.PID
		}
	}
	if !found {
		t.Errorf("the fleet lost the ready instance %s", in.ID)
	}
	info, err := client.ReadRunInfo(r.opts.Layout)
	if err != nil || info.GatewayAddr != newAddr {
		t.Errorf("run file gateway = %q, %v; want %s", info.GatewayAddr, err, newAddr)
	}
	var meta apitypes.Meta
	a.json(http.MethodGet, "/api/v1/meta", "", http.StatusOK, &meta)
	if meta.GatewayPort != newPort {
		t.Errorf("meta gateway_port = %d, want %d", meta.GatewayPort, newPort)
	}
	cfg, err := config.Load(r.opts.Layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Gateway{Host: "127.0.0.1", Port: newPort, LAN: false, LoadOnDemand: true, OnDemandEngines: []string{"basalt"}}); !reflect.DeepEqual(cfg.Gateway, want) {
		t.Errorf("saved gateway = %+v, want %+v", cfg.Gateway, want)
	}
	if err := r.stopThroughRoute(t, a); err != nil {
		t.Fatal(err)
	}
	for processExists(in.PID) {
		time.Sleep(50 * time.Millisecond)
	}
}

// stopThroughRoute asks the daemon to stop, and waits for Run to end.
func (r *running) stopThroughRoute(t *testing.T, a *control) error {
	t.Helper()
	a.json(http.MethodPost, "/api/v1/daemon/stop", "", http.StatusAccepted, nil)
	return r.wait(t)
}

// Acceptance 2: a port that another program holds keeps the old address.
func TestAPutOnAPortThatIsHeldKeepsTheOldAddress(t *testing.T) {
	opts := testOptions(t)
	r := start(t, opts)
	a := newControl(t, r)
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	port := held.Addr().(*net.TCPAddr).Port
	old := r.info.GatewayAddr

	status, _, info := putGateway(a, "127.0.0.1", port)
	if status != http.StatusConflict || info.Code != "port_in_use" || info.Detail["field"] != "port" {
		t.Fatalf("PUT = %d %+v, want 409 port_in_use with the field port", status, info)
	}
	if !answers(old) {
		t.Errorf("the old address %s does not answer", old)
	}
	if _, err := os.Stat(opts.Layout.ConfigFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the config file was written: %v", err)
	}
	if got, _ := client.ReadRunInfo(opts.Layout); got.GatewayAddr != old {
		t.Errorf("run file gateway = %q, want %q", got.GatewayAddr, old)
	}
}

// Acceptance 3: values that the config refuses change nothing.
func TestAPutWithValuesThatTheConfigRefusesSavesNothing(t *testing.T) {
	opts := testOptions(t)
	r := start(t, opts)
	a := newControl(t, r)
	old := r.info.GatewayAddr
	tests := []struct {
		name  string
		host  string
		port  int
		code  string
		field string
	}{
		{"a host name", "localhost", 7790, "invalid_host", "host"},
		{"a name of a machine", "gateway.example", 7790, "invalid_host", "host"},
		{"another loopback address", "127.0.0.2", 7790, "invalid_host", "host"},
		{"an address with a zone", "fe80::1%eth0", 7790, "invalid_host", "host"},
		{"port 0", "127.0.0.1", 0, "port_out_of_range", "port"},
		{"the control port", "127.0.0.1", portOf(r.info.ControlAddr), "ports_equal", "port"},
		{"port 80", "127.0.0.1", 80, "port_http_default", "port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, _, info := putGateway(a, tt.host, tt.port)
			if status != http.StatusBadRequest || info.Code != tt.code || info.Detail["field"] != tt.field {
				t.Errorf("PUT = %d %+v, want 400 %s with the field %s", status, info, tt.code, tt.field)
			}
		})
	}
	if _, err := os.Stat(opts.Layout.ConfigFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the config file was written: %v", err)
	}
	if !answers(old) {
		t.Errorf("the old address %s does not answer", old)
	}
}

// A PUT of the address that is bound now changes nothing.
func TestAPutWithTheBoundAddressChangesNothing(t *testing.T) {
	opts := testOptions(t)
	r := start(t, opts)
	a := newControl(t, r)
	status, settings, _ := putGateway(a, "127.0.0.1", portOf(r.info.GatewayAddr))
	if status != http.StatusOK || settings.BoundAddr != r.info.GatewayAddr {
		t.Errorf("PUT = %d %+v, want 200 with the bound address %s", status, settings, r.info.GatewayAddr)
	}
	if _, err := os.Stat(opts.Layout.ConfigFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the config file was written: %v", err)
	}
}

// Acceptance 5: the saved address is the one that the next start binds.
func TestSavedGatewaySettingsAreBoundAtTheNextStart(t *testing.T) {
	opts := testOptions(t)
	r := start(t, opts)
	a := newControl(t, r)
	newPort := freePort(t)
	if status, _, _ := putGateway(a, "127.0.0.1", newPort); status != http.StatusOK {
		t.Fatalf("PUT status = %d", status)
	}
	if err := r.stop(t); err != nil {
		t.Fatalf("stop: %v", err)
	}
	saved, err := config.Load(opts.Layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Gateway{Host: "127.0.0.1", Port: newPort, LAN: false, LoadOnDemand: true, OnDemandEngines: []string{"basalt"}}); !reflect.DeepEqual(saved.Gateway, want) {
		t.Fatalf("saved gateway = %+v, want %+v", saved.Gateway, want)
	}
	next := opts
	next.Config = saved
	next.GatewayPort = nil
	again := start(t, next)
	if want := "127.0.0.1:" + strconv.Itoa(newPort); again.info.GatewayAddr != want {
		t.Errorf("gateway at the next start = %q, want %q", again.info.GatewayAddr, want)
	}
}

func TestALANAddressWithoutAKeyIsRefusedBeforeAnyBind(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	ctx := context.Background()
	for _, host := range []string{"0.0.0.0", "192.0.2.10"} {
		_, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: host, Port: 7750})
		if got := codeOf(err); got != "key_required" {
			t.Errorf("save of %s: code %q (error %v), want key_required", host, got, err)
		}
	}
	if got := strings.Join(s.called(), ","); got != "127.0.0.1:7775" {
		t.Errorf("binds = %s, want only the first gateway", got)
	}
	if _, err := os.Stat(h.layout.ConfigFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the config file was written after a refused save: %v", err)
	}
	if _, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: 7750}); err != nil {
		t.Errorf("save of 127.0.0.1: %v", err)
	}
}

func TestAStartWithALANAddressAndNoKeyBindsLoopback(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	got, err := h.bindAtStart(context.Background(), config.Gateway{Host: "0.0.0.0", Port: 7790, LAN: true})
	if err != nil {
		t.Fatalf("bindAtStart: %v", err)
	}
	t.Cleanup(func() { _ = got.stop(context.Background()) })
	calls := s.called()
	if calls[len(calls)-1] != "127.0.0.1:7790" {
		t.Errorf("last bind = %s, want 127.0.0.1:7790", calls[len(calls)-1])
	}
	if !got.fallback || got.lan {
		t.Errorf("fallback = %v, lan = %v; want fallback and no LAN", got.fallback, got.lan)
	}
	old := h.cur.Swap(got)
	h.retire(old)
	settings := h.settingsOf(config.Gateway{Host: "0.0.0.0", Port: 7790, LAN: true})
	if !settings.LANFallback || settings.Host != "0.0.0.0" {
		t.Errorf("settings = %+v, want the saved host and lan_fallback", settings)
	}
}

func TestAStartWithALANAddressAndAKeyBindsIt(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	createKey(t, h)
	got, err := h.bindAtStart(context.Background(), config.Gateway{Host: "0.0.0.0", Port: 7791, LAN: true})
	if err != nil {
		t.Fatalf("bindAtStart: %v", err)
	}
	t.Cleanup(func() { _ = got.stop(context.Background()) })
	calls := s.called()
	if calls[len(calls)-1] != "0.0.0.0:7791" {
		t.Errorf("last bind = %s, want 0.0.0.0:7791", calls[len(calls)-1])
	}
	if got.fallback || !got.lan {
		t.Errorf("fallback = %v, lan = %v; want no fallback and LAN", got.fallback, got.lan)
	}
}

func TestTheLastKeyIsKeptWhileTheSavedAddressIsALANAddress(t *testing.T) {
	h := newTestHost(t, &scriptedListen{})
	cfg := config.Default()
	cfg.Gateway.Host, cfg.Gateway.LAN = "0.0.0.0", true
	if err := config.Save(h.layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := createKey(t, h)
	if _, err := h.RevokeKey(ctx, id); codeOf(err) != "key_last_on_lan" {
		t.Fatalf("revoke of the last key: %v, want key_last_on_lan", err)
	}
	createKey(t, h)
	got, err := h.RevokeKey(ctx, id)
	if err != nil || got.ID != id {
		t.Fatalf("revoke with another key left: %+v, %v", got, err)
	}
}

func TestCreateKeyAnswersTheValueOnceAndTheListNeverHasIt(t *testing.T) {
	h := newTestHost(t, &scriptedListen{})
	ctx := context.Background()
	created, err := h.CreateKey(ctx, apitypes.GatewayKeyCreateRequest{Name: "ci-runner", Scope: "inference+models"})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if !strings.HasPrefix(created.Value, gateway.KeyPrefix) {
		t.Fatalf("value %q does not start with the prefix", created.Value)
	}
	list, err := h.ListKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "ci-runner" || list[0].Scope != "inference+models" || list[0].LastUsedAt != nil {
		t.Fatalf("list = %+v, want the one key with no last use", list)
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), created.Value) {
		t.Fatalf("the list holds the value of the key: %s", raw)
	}
}

func TestTheChatNeedsNoKeyWhenKeysExist(t *testing.T) {
	h := newTestHost(t, &scriptedListen{})
	createKey(t, h)
	rec := httptest.NewRecorder()
	h.Internal().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("the chat route answered %d, want 200", rec.Code)
	}
}

func TestApplyGatewayKeepsTheOtherSettings(t *testing.T) {
	h := newTestHost(t, &scriptedListen{})
	dir := t.TempDir()
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Models.Dir = dir
	if err := config.Save(h.layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	// ready closes once ApplyGateway has read the file, so the other change
	// lands after that read.
	ready := make(chan struct{})
	h.beforeWrite = func() { close(ready) }
	release := holdConfigLock(t, h.layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })
	result := make(chan error, 1)
	go func() {
		_, err := h.ApplyGateway(t.Context(), apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: port})
		result <- err
	}()
	<-ready
	release()
	if err := <-result; err != nil {
		t.Fatalf("ApplyGateway: %v", err)
	}
	cfg, err = config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Gateway.Port != port {
		t.Errorf("gateway.port = %d, want %d", cfg.Gateway.Port, port)
	}
	if cfg.Models.Dir != dir {
		t.Errorf("models.dir = %q, want %q", cfg.Models.Dir, dir)
	}
	if cfg.Updates.Check {
		t.Error("updates.check = true, want the false that the other change saved")
	}
}

func TestApplyGatewayWritesAfterAContextEndsDuringTheRebind(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	h.listen = func(host string, port int, lan bool) ([]net.Listener, error) {
		cancel()
		return s.listen(host, port, lan)
	}
	port := freePort(t)

	if _, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: port}); err != nil {
		t.Fatalf("ApplyGateway: %v", err)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil || cfg.Gateway.Port != port {
		t.Errorf("saved gateway.port = %d, %v; want %d", cfg.Gateway.Port, err, port)
	}
}

func TestApplyGatewayHeldLockPutsTheListenerBack(t *testing.T) {
	s := &scriptedListen{named: true}
	h := newTestHost(t, s)
	before := h.cur.Load().addr
	const port = 7750
	release := holdConfigLock(t, h.layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })

	// The write waits for the held lock past its bound, then fails.
	_, err := h.ApplyGateway(t.Context(), apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: port})
	release()
	var p config.Problem
	if !errors.As(err, &p) || p.Code != config.CodeFileBusy {
		t.Fatalf("ApplyGateway = %v, want file_busy", err)
	}
	if got := h.cur.Load().addr; got != before {
		t.Errorf("the listener is on %s, want the old address %s", got, before)
	}
	// The gateway moved, and then came back.
	if got, want := s.called(), []string{"127.0.0.1:7775", "127.0.0.1:7750", "127.0.0.1:7775"}; !slices.Equal(got, want) {
		t.Errorf("binds = %v, want %v", got, want)
	}
	// Only the old address is open: a listener that the undo left open fails here.
	if got, want := s.openNames(), []string{before}; !slices.Equal(got, want) {
		t.Errorf("open addresses = %v, want %v", got, want)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil || cfg.Gateway.Port == port {
		t.Errorf("saved gateway.port = %d, %v; want the old port", cfg.Gateway.Port, err)
	}
}

func TestApplyGatewayRefusesAControlPortThatChanged(t *testing.T) {
	s := &scriptedListen{named: true}
	h := newTestHost(t, s)
	before := h.cur.Load().addr
	const port = 7750
	// ready closes once ApplyGateway has checked the file. The other change
	// then makes the control port the wanted gateway port.
	ready := make(chan struct{})
	h.beforeWrite = func() { close(ready) }
	release := holdConfigLock(t, h.layout.ConfigFile(), func(c *config.Config) { c.Control.Port = port })
	result := make(chan error, 1)
	go func() {
		_, err := h.ApplyGateway(t.Context(), apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: port})
		result <- err
	}()
	<-ready
	release()

	err := <-result
	var p config.Problem
	if !errors.As(err, &p) || p.Code != config.CodePortsEqual {
		t.Fatalf("ApplyGateway = %v, want ports_equal", err)
	}
	if got := h.cur.Load().addr; got != before {
		t.Errorf("the listener is on %s, want the old address %s", got, before)
	}
	// The gateway moved, and then came back.
	if got, want := s.called(), []string{"127.0.0.1:7775", "127.0.0.1:7750", "127.0.0.1:7775"}; !slices.Equal(got, want) {
		t.Errorf("binds = %v, want %v", got, want)
	}
	// Only the old address is open: a listener that the undo left open fails here.
	if got, want := s.openNames(), []string{before}; !slices.Equal(got, want) {
		t.Errorf("open addresses = %v, want %v", got, want)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil || cfg.Gateway.Port == port {
		t.Errorf("saved gateway.port = %d, %v; want the old port", cfg.Gateway.Port, err)
	}
}

func TestApplyGatewaySavesTheOnDemandEngines(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	var given []string
	h.setOnDemand = func(ids []string) { given = ids }
	cur := h.cur.Load()
	// The default list is basalt, so this list differs from it and is saved.
	list := []string{config.EngineLlamaCpp}
	bound := len(s.called())

	// The address stays, so nothing binds. Only the list changes.
	got, err := h.ApplyGateway(t.Context(), apitypes.GatewaySettingsRequest{Host: cur.host, Port: cur.port, OnDemandEngines: &list})
	if err != nil {
		t.Fatalf("ApplyGateway: %v", err)
	}
	if n := len(s.called()); n != bound {
		t.Errorf("the gateway bound %d more times, want none", n-bound)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Gateway.OnDemandEngines, list) {
		t.Errorf("saved on_demand_engines = %q, %v; want %q", cfg.Gateway.OnDemandEngines, err, list)
	}
	if !slices.Equal(given, list) {
		t.Errorf("the running gateway got %q, want %q", given, list)
	}
	if !slices.Equal(got.OnDemandEngines, list) {
		t.Errorf("answer = %q, want %q", got.OnDemandEngines, list)
	}
}

// The client URLs of a listener on the network end with the further
// addresses, in their order, once each. The first URL is the same as without
// them. A listener on loopback names none.
func TestClientURLsHoldTheFurtherAddresses(t *testing.T) {
	further := []netip.Addr{netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("10.0.0.5")}
	h := &gatewayHost{
		log:     slog.New(slog.DiscardHandler),
		addrs:   func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil },
		further: further,
	}
	bare := &gatewayHost{log: h.log, addrs: h.addrs}

	every := &servedGateway{host: "0.0.0.0", port: 7775, addr: "0.0.0.0:7775", lan: true}
	want := []string{"http://127.0.0.1:7775/v1", "http://192.0.2.10:7775/v1", "http://192.168.1.20:7775/v1", "http://10.0.0.5:7775/v1"}
	if got := h.clientURLs(every); !reflect.DeepEqual(got, want) {
		t.Errorf("every address: client URLs = %q, want %q", got, want)
	}
	if got := bare.clientURLs(every); got[0] != want[0] || !reflect.DeepEqual(got, want[:2]) {
		t.Errorf("without further addresses: client URLs = %q, want the first two", got)
	}

	// The address that the host names comes first, and the further address
	// that is the same address is not repeated.
	one := &servedGateway{host: "192.168.1.20", port: 7775, addr: "192.168.1.20:7775", lan: true}
	wantOne := []string{"http://192.168.1.20:7775/v1", "http://10.0.0.5:7775/v1"}
	if got := h.clientURLs(one); !reflect.DeepEqual(got, wantOne) {
		t.Errorf("one address: client URLs = %q, want %q", got, wantOne)
	}

	// A listener on loopback names no further address, also when a fallback
	// holds it.
	loopback := &servedGateway{host: "127.0.0.1", port: 7775, addr: "127.0.0.1:7775"}
	if got := h.clientURLs(loopback); !reflect.DeepEqual(got, []string{"http://127.0.0.1:7775/v1"}) {
		t.Errorf("loopback: client URLs = %q, want the loopback URL alone", got)
	}
}
