package api

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
)

// The machine of the network tests. Invented values from the documentation
// ranges.
const (
	testMachineAddr  = "192.0.2.10"
	testMachineAddr2 = "198.51.100.7"
	testHostName     = "Workbench-Host"
	testRemote       = "192.0.2.50:4000"
)

// networkMachine is the list of addresses that a network harness reads.
type networkMachine struct {
	mu    sync.Mutex
	addrs []netip.Addr
	err   error
}

func (m *networkMachine) Addrs() ([]netip.Addr, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.addrs), m.err
}

func (m *networkMachine) set(addrs ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addrs = nil
	for _, a := range addrs {
		m.addrs = append(m.addrs, netip.MustParseAddr(a))
	}
}

func newNetworkMachine() *networkMachine {
	m := &networkMachine{}
	m.set(testMachineAddr, testMachineAddr2, "2001:db8::5")
	return m
}

// onEveryAddress makes a harness whose listener holds every address of the
// fake machine.
func onEveryAddress(m *networkMachine) func(*Options) {
	return func(o *Options) {
		o.ControlHost = "0.0.0.0"
		o.Addrs = m.Addrs
		o.HostName = func() (string, error) { return testHostName, nil }
	}
}

func newNetworkHarness(t *testing.T) (*harness, *networkMachine) {
	t.Helper()
	m := newNetworkMachine()
	return newHarness(t, onEveryAddress(m)), m
}

func withRemote(addr string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = addr }
}

// signInFrom signs a workbench in with a login code, from the remote address.
func (h *harness) signInFrom(remote string) string {
	h.t.Helper()
	rec := h.serve(tradeRequest(h.nonce().Nonce, withRemote(remote)))
	wantStatus(h.t, rec, http.StatusOK)
	var session apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		h.t.Fatal(err)
	}
	return session.Token
}

func TestHostsOnLoopbackAreTheHostsOfToday(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, func(o *Options) {
		o.Addrs = m.Addrs
		o.HostName = func() (string, error) { return testHostName, nil }
	})
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:7776"))), http.StatusOK)
	for _, host := range []string{testMachineAddr + ":7776", "workbench-host:7776"} {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	}
}

func TestHostsOnEveryAddress(t *testing.T) {
	h, _ := newNetworkHarness(t)
	allowed := []string{
		"127.0.0.1:7776",
		"192.0.2.10:7776",
		"198.51.100.7:7776",
		"workbench-host:7776",
		"WORKBENCH-HOST:7776",
	}
	refused := []string{
		"192.0.2.10:7777",
		"192.0.2.10",
		"[2001:db8::5]:7776",
		"192.0.2.99:7776",
		"0.0.0.0:7776",
		"workbench-host.attacker.example:7776",
		"attacker.example:7776",
		"[::1]:7776",
		"localhost:7776",
	}
	for _, host := range allowed {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host)))
		if rec.Code != http.StatusOK {
			t.Errorf("Host %q: status %d, want 200", host, rec.Code)
		}
	}
	for _, host := range refused {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	}
}

func TestOriginsOnEveryAddress(t *testing.T) {
	h, _ := newNetworkHarness(t)
	for _, origin := range []string{"http://192.0.2.10:7776", "http://workbench-host:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin)))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	}
	for _, origin := range []string{"http://192.0.2.99:7776", "http://192.0.2.10:7777", "https://192.0.2.10:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	}
}

func TestOriginOfAnotherAddressIsRefusedOnLoopback(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", "http://192.0.2.10:7776")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

func TestTheAddressesAreReadAgainAfterAFewSeconds(t *testing.T) {
	h, m := newNetworkHarness(t)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.0.2.10:7776"))), http.StatusOK)

	m.set("192.0.2.11")
	h.clock.Advance(4 * time.Second)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.0.2.11:7776"))), http.StatusForbidden, apitypes.CodeForbiddenHost)

	h.clock.Advance(2 * time.Second)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.0.2.11:7776"))), http.StatusOK)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.0.2.10:7776"))), http.StatusForbidden, apitypes.CodeForbiddenHost)
}

func TestAnAddressListThatCannotBeReadLeavesLoopback(t *testing.T) {
	h, m := newNetworkHarness(t)
	m.mu.Lock()
	m.err = errors.New("no interfaces")
	m.mu.Unlock()

	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:7776"))), http.StatusOK)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.0.2.10:7776"))), http.StatusForbidden, apitypes.CodeForbiddenHost)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("workbench-host:7776"))), http.StatusOK)
}

func TestFromThisMachine(t *testing.T) {
	m := newNetworkMachine()
	name := func() (string, error) { return testHostName, nil }
	network := newHostRules(7776, true, m.Addrs, name, time.Now, slog.Default())
	loopback := newHostRules(7776, false, m.Addrs, name, time.Now, slog.Default())
	tests := []struct {
		name   string
		rules  *hostRules
		remote string
		want   bool
	}{
		{"loopback address", network, "127.0.0.1:5000", true},
		{"another loopback address", network, "127.0.0.9:5000", true},
		{"IPv6 loopback", network, "[::1]:5000", true},
		{"address of the machine", network, "192.0.2.10:5000", true},
		{"address of the network", network, "192.0.2.50:5000", false},
		{"not an address", network, "not an address", false},
		{"network address on loopback", loopback, "192.0.2.50:5000", true},
		{"IPv4-mapped loopback address", network, "[::ffff:127.0.0.1]:5000", true},
		{"IPv6 link-local address with a zone", network, "[fe80::1%eth0]:5000", false},
		{"IPv6 link-local address without a zone", network, "[fe80::1]:5000", false},
		{"IPv4 link-local address that is not the machine's", network, "169.254.20.30:5000", false},
		{"empty address", network, "", false},
		{"text that is no address", network, "not an address", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rules.fromThisMachine(tt.remote); got != tt.want {
				t.Errorf("fromThisMachine(%q) = %v, want %v", tt.remote, got, tt.want)
			}
		})
	}
}

func TestValidHostName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"workbench-host", true},
		{"host.example", true},
		{"", false},
		{"192.0.2.10", false},
		{"bad name", false},
		{"bad_name", false},
		{"\u212aitchen", false},
		{"localhost", false},
		{"LocalHost", false},
		{"printer.localhost", false},
		{"PRINTER.LOCALHOST", false},
		{"localhost.example", true},
		{strings.Repeat("a", 254), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validHostName(tt.name); got != tt.want {
				t.Errorf("validHostName(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestTheProofsCoverTheHostOfEachName(t *testing.T) {
	h, _ := newNetworkHarness(t)
	token := h.signInFrom(testRemote)
	digest := proof.SessionDigest(token)
	key, err := proof.SessionKey(digest)
	if err != nil {
		t.Fatal(err)
	}
	id := proof.SessionID(digest)
	server, err := proof.ServerKey(h.token)
	if err != nil {
		t.Fatal(err)
	}
	challenge := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))

	for _, host := range []string{"127.0.0.1:7776", "192.0.2.10:7776", "workbench-host:7776"} {
		target := "/api/v1/ping?challenge=" + challenge + "&session=" + id
		rec := h.serve(request(http.MethodGet, target, withHost(host)))
		wantStatus(t, rec, http.StatusOK)
		var ping apitypes.Ping
		if err := json.Unmarshal(rec.Body.Bytes(), &ping); err != nil {
			t.Fatal(err)
		}
		if !key.Check(challenge, host, ping.SessionProof) {
			t.Errorf("the session proof does not cover the host %q", host)
		}
		if !server.Check(challenge, host, ping.Proof) {
			t.Errorf("the server proof does not cover the host %q", host)
		}
		if key.Check(challenge, "192.0.2.10:7777", ping.SessionProof) || server.Check(challenge, "192.0.2.10:7777", ping.Proof) {
			t.Errorf("a proof of the host %q also covers another port", host)
		}
	}
}

// withTLS marks the request as one that came over TLS.
func withTLS() func(*http.Request) {
	return func(r *http.Request) {
		r.TLS = &tls.ConnectionState{HandshakeComplete: true, Version: tls.VersionTLS13}
	}
}

// signInOverTLSFrom signs a workbench in over TLS, from the remote address.
func (h *harness) signInOverTLSFrom(remote string) string {
	h.t.Helper()
	rec := h.serve(tradeRequest(h.nonce().Nonce, withRemote(remote), withTLS()))
	wantStatus(h.t, rec, http.StatusOK)
	var session apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		h.t.Fatal(err)
	}
	return session.Token
}
