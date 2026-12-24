package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
)

// stubGatewaySettings is the gateway settings service of a test. It records
// the requests of the workbench, and gives the answers that the test sets.
type stubGatewaySettings struct {
	mu   sync.Mutex
	out  apitypes.GatewaySettings
	err  error
	got  []apitypes.GatewaySettingsRequest
	port int
}

var _ GatewaySettings = (*stubGatewaySettings)(nil)

func (s *stubGatewaySettings) GatewaySettings(context.Context) (apitypes.GatewaySettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out, s.err
}

func (s *stubGatewaySettings) ApplyGateway(_ context.Context, req apitypes.GatewaySettingsRequest) (apitypes.GatewaySettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, req)
	return s.out, s.err
}

func (s *stubGatewaySettings) GatewayPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// requests returns a copy of the requests that the service got.
func (s *stubGatewaySettings) requests() []apitypes.GatewaySettingsRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]apitypes.GatewaySettingsRequest(nil), s.got...)
}

// newSettingsHarness builds a server whose gateway settings service is a stub.
func newSettingsHarness(t *testing.T) (*harness, *stubGatewaySettings) {
	t.Helper()
	stub := &stubGatewaySettings{
		out: apitypes.GatewaySettings{
			Host:       "127.0.0.1",
			Port:       7775,
			BoundAddr:  "127.0.0.1:7775",
			ClientURLs: []string{"http://127.0.0.1:7775/v1"},
		},
		port: 4242,
	}
	h := newHarness(t, func(o *Options) { o.Services.GatewaySettings = stub })
	return h, stub
}

func TestGatewaySettingsRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host),
			withJSON(`{"host":"127.0.0.1","port":7775}`)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "gateway_settings" {
			t.Errorf("detail = %v, want the feature gateway_settings", info.Detail)
		}
	}
}

func TestGatewaySettingsRoutesNeedASignIn(t *testing.T) {
	h, stub := newSettingsHarness(t)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := h.serve(request(method, "/api/v1/settings/gateway", withHost(h.host),
			withJSON(`{"host":"127.0.0.1","port":7775}`)))
		wantError(t, rec, http.StatusUnauthorized, "unauthorized")
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("the service got %v, want no request", got)
	}
}

func TestGatewaySettingsTakeTheSessionOfAWorkbench(t *testing.T) {
	h, _ := newSettingsHarness(t)
	session := h.signIn()
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/gateway", withBearer(session), withHeader("Origin", testOrigin)))
	wantStatus(t, rec, http.StatusOK)
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(session), withHeader("Origin", testOrigin),
		withJSON(`{"host":"127.0.0.1","port":7775}`)))
	wantStatus(t, rec, http.StatusOK)
}

func TestGatewaySettingsGet(t *testing.T) {
	h, stub := newSettingsHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.GatewaySettings](t, rec); !reflect.DeepEqual(got, stub.out) {
		t.Errorf("settings = %+v, want %+v", got, stub.out)
	}
}

func TestGatewaySettingsPutPassesTheBody(t *testing.T) {
	h, stub := newSettingsHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host),
		withJSON(`{"host":"0.0.0.0","port":7790}`)))
	wantStatus(t, rec, http.StatusOK)
	want := []apitypes.GatewaySettingsRequest{{Host: "0.0.0.0", Port: 7790}}
	if got := stub.requests(); !reflect.DeepEqual(got, want) {
		t.Errorf("the service got %v, want %v", got, want)
	}

	// The server sets the LAN switch from the host, so a body that sends it
	// is refused.
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host),
		withJSON(`{"host":"0.0.0.0","port":7790,"lan":true}`)))
	wantError(t, rec, http.StatusBadRequest, "invalid_json")
	if got := stub.requests(); len(got) != 1 {
		t.Errorf("the service got %d requests, want 1", len(got))
	}
}

func TestGatewaySettingsPutPassesTheEngines(t *testing.T) {
	h, stub := newSettingsHarness(t)
	for _, body := range []string{
		`{"host":"127.0.0.1","port":7775,"on_demand_engines":["basalt","vllm"]}`,
		`{"host":"127.0.0.1","port":7775,"on_demand_engines":[]}`,
	} {
		rec := h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host), withJSON(body)))
		wantStatus(t, rec, http.StatusOK)
	}
	got := stub.requests()
	if len(got) != 2 || got[0].OnDemandEngines == nil || got[1].OnDemandEngines == nil {
		t.Fatalf("the service got %+v, want two requests with a list", got)
	}
	if list := *got[0].OnDemandEngines; !reflect.DeepEqual(list, []string{"basalt", "vllm"}) {
		t.Errorf("the first list = %q, want basalt and vllm", list)
	}
	if list := *got[1].OnDemandEngines; len(list) != 0 {
		t.Errorf("the second list = %q, want the empty list", list)
	}
}

func TestGatewaySettingsErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		field  string
	}{
		{
			"an invalid host",
			config.Problem{Code: config.CodeInvalidHost, Key: "gateway.host", Message: "m"},
			http.StatusBadRequest, "invalid_host", "host",
		},
		{
			"a port out of range, with a host problem beside it",
			errors.Join(
				config.Problem{Code: config.CodePortOutOfRange, Key: "gateway.port", Message: "m"},
				config.Problem{Code: config.CodeInvalidHost, Key: "gateway.host", Message: "m"},
			),
			http.StatusBadRequest, "port_out_of_range", "port",
		},
		{
			"an engine that the load on demand does not take",
			config.Problem{Code: config.CodeInvalidChoice, Key: "gateway.on_demand_engines", Message: "m"},
			http.StatusBadRequest, "invalid_choice", "on_demand_engines",
		},
		{
			"a port in use",
			&gateway.Error{Code: gateway.CodePortInUse, Message: "m"},
			http.StatusConflict, "port_in_use", "port",
		},
		{
			"a host that the gateway refuses",
			&gateway.Error{Code: gateway.CodeHostRefused, Message: "m"},
			http.StatusBadRequest, "gateway_host_refused", "host",
		},
		{
			"an address that is not on this machine",
			&gateway.Error{
				Code:    gateway.CodeHostRefused,
				Message: "The gateway host 10.9.9.9 is not an address of this machine. Set gateway.host to 127.0.0.1, to 0.0.0.0 or to an IP address that this machine has.",
			},
			http.StatusBadRequest, "gateway_host_refused", "host",
		},
		{
			"a file that cannot be written",
			fmt.Errorf("save: %w", config.Problem{Code: config.CodeFileUnwritable, Message: "m"}),
			http.StatusInternalServerError, "file_unwritable", "",
		},
		{
			"a failure of the daemon",
			errors.New("boom"),
			http.StatusInternalServerError, "internal_error", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newSettingsHarness(t)
			stub.mu.Lock()
			stub.err = tt.err
			stub.mu.Unlock()
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host),
				withJSON(`{"host":"127.0.0.1","port":7790}`)))
			info := wantError(t, rec, tt.status, tt.code)
			field, has := info.Detail["field"]
			switch {
			case tt.field != "" && field != tt.field:
				t.Errorf("detail.field = %v, want %s", field, tt.field)
			case tt.field == "" && has:
				t.Errorf("detail.field = %v, want no field", field)
			}
		})
	}
}

// TestTheSwitchForOtherMachinesFollowsTheHost shows why no settings route
// lists lan_required_for_host: the routes set the switch from the host, and
// the rules then never miss it. The command line sets the two apart.
func TestTheSwitchForOtherMachinesFollowsTheHost(t *testing.T) {
	missesSwitch := func(cfg config.Config) bool {
		for _, p := range cfg.Validate() {
			if p.Code == config.CodeLANRequiredForHost {
				return true
			}
		}
		return false
	}
	apart := config.Default()
	apart.Gateway.Host, apart.Gateway.LAN = "0.0.0.0", false
	if !missesSwitch(apart) {
		t.Fatal("the rules take 0.0.0.0 without the switch, so the test proves nothing")
	}
	h := newHarness(t)
	for _, host := range []string{
		"127.0.0.1", "::1", "0.0.0.0", "::", "192.0.2.10", "2001:db8::5",
		"::ffff:127.0.0.1", "::ffff:192.0.2.10", "fe80::1%eth0", "localhost", "",
	} {
		cfg := config.Default()
		cfg.Gateway.Host, cfg.Gateway.LAN = host, gateway.IsLANHost(host)
		cfg.Control.Host, cfg.Control.LAN = host, gateway.IsLANHost(host)
		if missesSwitch(cfg) {
			t.Errorf("the host %q misses its switch", host)
		}
		// The harness checks the code of the answer against the record.
		h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withHost(h.host),
			withJSON(fmt.Sprintf(`{"host":%q,"port":7780}`, host))))
	}
}

// The meta route reports the port that the gateway listens on now, not the
// port of the start.
func TestMetaReportsTheLivePortOfTheGateway(t *testing.T) {
	h, _ := newSettingsHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	meta := decode[apitypes.Meta](t, rec)
	if meta.GatewayPort != 4242 {
		t.Errorf("gateway_port = %d, want 4242", meta.GatewayPort)
	}
	want := []string{"daemon", "gateway_settings", "events"}
	if !reflect.DeepEqual(meta.Features, want) {
		t.Errorf("features = %v, want %v", meta.Features, want)
	}
}

// TestANetworkSessionCannotMoveTheGateway: the address of the gateway says who
// can connect to Spork, so only this machine moves it. A network session may
// read the address.
func TestANetworkSessionCannotMoveTheGateway(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubGatewaySettings{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.GatewaySettings = stub })
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	routes := []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/settings/gateway", `{"host":"0.0.0.0","port":7790}`},
	}
	for _, tt := range routes {
		rec := h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(network), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("ApplyGateway got %d requests, want none", len(got))
	}
	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/settings/gateway", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)

	for _, tt := range routes {
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(h.token), withHost(h.host))))
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(local), withRemote("127.0.0.1:4000"))))
	}
}

// fakePortHolders is a gateway.PortHolders that returns what a test sets.
type fakePortHolders struct {
	found []gateway.PortHolder
	err   error
}

func (f fakePortHolders) Holders(context.Context, netip.Addr, int) ([]gateway.PortHolder, error) {
	return f.found, f.err
}

// TestGatewaySettingsPortInUseNamesTheHolders: a settings change to an
// address that another program holds answers 409 with the holders in the
// detail. The entries hold "pid", and "image" when the system knows it, and
// nothing else. A change with no known holder has no "holders" key.
func TestGatewaySettingsPortInUseNamesTheHolders(t *testing.T) {
	bind := errors.New("bind: address already in use")
	tests := []struct {
		name   string
		holder fakePortHolders
		want   any // the decoded "holders" value; nil means no key
	}{
		{
			"a named program",
			fakePortHolders{found: []gateway.PortHolder{{PID: 4120, Image: "node.exe"}}},
			[]any{map[string]any{"pid": float64(4120), "image": "node.exe"}},
		},
		{
			"an unnamed program",
			fakePortHolders{found: []gateway.PortHolder{{PID: 4120}}},
			[]any{map[string]any{"pid": float64(4120)}},
		},
		{
			"two programs, the first is the likeliest",
			fakePortHolders{found: []gateway.PortHolder{{PID: 10, Image: "a.exe"}, {PID: 11, Image: "b.exe"}}},
			[]any{map[string]any{"pid": float64(10), "image": "a.exe"}, map[string]any{"pid": float64(11), "image": "b.exe"}},
		},
		{
			"no program is known",
			fakePortHolders{},
			nil,
		},
		{
			"the lookup fails",
			fakePortHolders{err: errors.New("snapshot closed")},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newSettingsHarness(t)
			addr := netip.MustParseAddr("127.0.0.1")
			stub.mu.Lock()
			stub.err = &gateway.Error{
				Code:    gateway.CodePortInUse,
				Message: "The address 127.0.0.1:7790 is in use.",
				Err:     gateway.HeldBy(context.Background(), tt.holder, addr, 7790, bind),
			}
			stub.mu.Unlock()
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/gateway", withBearer(h.token), withHost(h.host),
				withJSON(`{"host":"127.0.0.1","port":7790}`)))
			wantError(t, rec, http.StatusConflict, "port_in_use")
			var raw struct {
				Error struct {
					Detail map[string]any `json:"detail"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			got, has := raw.Error.Detail["holders"]
			switch {
			case tt.want == nil && has:
				t.Errorf("detail holders = %v, want no key", got)
			case tt.want != nil && !reflect.DeepEqual(got, tt.want):
				t.Errorf("detail holders = %v, want %v", got, tt.want)
			}
			if raw.Error.Detail["field"] != "port" {
				t.Errorf("detail field = %v, want port", raw.Error.Detail["field"])
			}
		})
	}
}
