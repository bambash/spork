package api

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
)

// The machine of the network tests. Invented values from the documentation
// ranges.
const (
	testMachineAddr  = "192.168.1.20"
	testMachineAddr2 = "198.51.100.7"
	testRemote       = "192.0.2.50:4000"
	// testLocal is a request of this machine: plain HTTP from loopback.
	testLocal = "127.0.0.1:4000"
	// The fingerprints of the fake certificate: invented, in the shape that
	// Fingerprint gives.
	testFingerprint          = "11:22:33"
	testAuthorityFingerprint = "AA:BB:CC"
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

// fakeCertificates is the certificate of a network harness: the listener
// serves TLS, as it does when the daemon made its certificate.
type fakeCertificates struct{}

func (fakeCertificates) WorkbenchCertificate() apitypes.WorkbenchCertificate {
	return apitypes.WorkbenchCertificate{
		Fingerprint:          testFingerprint,
		AuthorityFingerprint: testAuthorityFingerprint,
		AuthorityPEM:         "-----BEGIN CERTIFICATE-----\ninvented\n-----END CERTIFICATE-----\n",
		Addresses:            []string{"127.0.0.1", testMachineAddr},
	}
}

// onEveryAddress makes a harness whose listener holds every address of the
// fake machine, and serves TLS.
func onEveryAddress(m *networkMachine) func(*Options) {
	return func(o *Options) {
		o.ControlHost = "0.0.0.0"
		o.Addrs = m.Addrs
		o.Certificates = fakeCertificates{}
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

// signInFrom signs a workbench in with a login code, from the remote address,
// over HTTPS: a device of the network signs in only over HTTPS.
func (h *harness) signInFrom(remote string) string {
	h.t.Helper()
	return h.credential(h.signInTokenFrom(remote), h.host)
}

// signInTokenFrom is signInFrom for a test that needs the session token
// itself, for example to sign in again on a new run of the daemon.
func (h *harness) signInTokenFrom(remote string) string {
	h.t.Helper()
	rec := h.serve(tradeRequest(h.nonce().Nonce, withRemote(remote), withTLS()))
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
	})
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:7776"), withRemote(testLocal))), http.StatusOK)
	for _, host := range []string{testMachineAddr + ":7776", "workbench-host:7776"} {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host), withRemote(testLocal)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	}
}

func TestHostsOnEveryAddress(t *testing.T) {
	h, _ := newNetworkHarness(t)
	allowed := []string{
		"127.0.0.1:7776",
		"192.168.1.20:7776",
	}
	refused := []string{
		"198.51.100.7:7776",
		"192.168.1.20:7777",
		"192.168.1.20",
		"[2001:db8::5]:7776",
		"192.0.2.99:7776",
		"0.0.0.0:7776",
		"workbench-host.attacker.example:7776",
		"attacker.example:7776",
		"[::1]:7776",
		"localhost:7776",
		// The host name of the machine is not a host of the server in
		// network mode: no certificate names it.
		"workbench-host:7776",
		"WORKBENCH-HOST:7776",
	}
	for _, host := range allowed {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host), withRemote(testLocal)))
		if rec.Code != http.StatusOK {
			t.Errorf("Host %q: status %d, want 200", host, rec.Code)
		}
	}
	for _, host := range refused {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host), withRemote(testLocal)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	}
}

func TestOriginsOnEveryAddress(t *testing.T) {
	h, _ := newNetworkHarness(t)
	// A plain request takes the http origin, and a request over TLS the https origin.
	for _, origin := range []string{"http://192.168.1.20:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin), withRemote(testLocal)))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	}
	for _, origin := range []string{"https://192.168.1.20:7776", "http://192.168.1.99:7776", "http://192.168.1.20:7777", "http://workbench-host:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin), withRemote(testLocal)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	}
	for _, origin := range []string{"https://192.168.1.20:7776", "https://127.0.0.1:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin), withRemote(testLocal), withTLS()))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	}
	rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", "http://192.168.1.20:7776"), withRemote(testLocal), withTLS()))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

func TestOriginOfAnotherAddressIsRefusedOnLoopback(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", "http://192.168.1.20:7776"), withRemote(testLocal)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

func TestTheAddressesAreReadAgainAfterAFewSeconds(t *testing.T) {
	h, m := newNetworkHarness(t)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.20:7776"), withRemote(testLocal))), http.StatusOK)

	m.set("192.168.1.21")
	h.clock.Advance(4 * time.Second)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.21:7776"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)

	h.clock.Advance(2 * time.Second)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.21:7776"), withRemote(testLocal))), http.StatusOK)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.20:7776"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)
}

func TestAnAddressListThatCannotBeReadLeavesLoopback(t *testing.T) {
	h, m := newNetworkHarness(t)
	m.mu.Lock()
	m.err = errors.New("no interfaces")
	m.mu.Unlock()

	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:7776"), withRemote(testLocal))), http.StatusOK)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.20:7776"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("workbench-host:7776"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)
}

func TestFromThisMachine(t *testing.T) {
	m := newNetworkMachine()
	network := newHostRules(7776, true, m.Addrs, time.Now, slog.Default())
	loopback := newHostRules(7776, false, m.Addrs, time.Now, slog.Default())
	tests := []struct {
		name   string
		rules  *hostRules
		remote string
		want   bool
	}{
		{"loopback address", network, "127.0.0.1:5000", true},
		{"another loopback address", network, "127.0.0.9:5000", true},
		{"IPv6 loopback", network, "[::1]:5000", true},
		{"address of the machine", network, "192.168.1.20:5000", true},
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

func TestTheProofsCoverTheHostOfEachName(t *testing.T) {
	h, _ := newNetworkHarness(t)
	token := h.signInTokenFrom(testRemote)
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

	for _, host := range []string{"127.0.0.1:7776", "192.168.1.20:7776"} {
		target := "/api/v1/ping?challenge=" + challenge + "&session=" + id
		rec := h.serve(request(http.MethodGet, target, withHost(host), withRemote(testLocal)))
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
		if key.Check(challenge, "192.168.1.20:7777", ping.SessionProof) || server.Check(challenge, "192.168.1.20:7777", ping.Proof) {
			t.Errorf("a proof of the host %q also covers another port", host)
		}
	}
}

// plainNetworkSession makes a session of the network that signed in over plain
// HTTP. No device can sign in that way any more: the transport check refuses
// the request before the sign-in. So a test that needs the session of the old
// way makes it with the session list, which the handlers below the check read.
func (h *harness) plainNetworkSession() string {
	h.t.Helper()
	return h.credential(h.plainNetworkSessionToken(), h.host)
}

// plainNetworkSessionToken makes a session of the network over plain HTTP and
// returns its token.
func (h *harness) plainNetworkSessionToken() string {
	h.t.Helper()
	token, _, err := h.srv.auth.sessions.createFor(true, false, h.srv.auth.passwords.storedStamp().value)
	if err != nil {
		h.t.Fatalf("make a session of the network: %v", err)
	}
	return token
}

// serveBelowTransport answers a request the way the handlers see it: through
// the Origin and body checks and the authentication, but without the Host and
// transport checks in front. A test of requireLocal uses it, because the
// transport check answers a plain request of the network first.
func (h *harness) serveBelowTransport(req *http.Request) *httptest.ResponseRecorder {
	h.t.Helper()
	rec := httptest.NewRecorder()
	h.srv.checkOrigin(h.srv.checkBody(http.HandlerFunc(h.srv.dispatch))).ServeHTTP(rec, req)
	wantDescribed(h.t, h.srv, req, rec)
	return rec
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
	return h.credential(h.signInTokenOverTLSFrom(remote), h.host)
}

// signInTokenOverTLSFrom is signInOverTLSFrom for a test that needs the
// session token itself.
func (h *harness) signInTokenOverTLSFrom(remote string) string {
	h.t.Helper()
	rec := h.serve(tradeRequest(h.nonce().Nonce, withRemote(remote), withTLS()))
	wantStatus(h.t, rec, http.StatusOK)
	var session apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		h.t.Fatal(err)
	}
	return session.Token
}

// TestTheHTTPSOriginIsAllowed: on the network, the workbench's own origin is
// accepted under https:// for each host of the machine and for loopback. On
// loopback the https origin is refused, because the listener serves no TLS
// there. Another host is refused in both modes.
func TestTheHTTPSOriginIsAllowed(t *testing.T) {
	h, _ := newNetworkHarness(t)
	// Over TLS the https origin of an allowed host is accepted.
	for _, origin := range []string{"https://127.0.0.1:7776", "https://192.168.1.20:7776"} {
		rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", origin), withRemote(testLocal), withTLS()))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	}
	// A plain request with an https origin is refused: its scheme is not its origin.
	rec := h.serve(tradeRequest("not-a-code", withHeader("Origin", "https://192.168.1.20:7776"), withRemote(testLocal)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	rec = h.serve(tradeRequest("not-a-code", withHeader("Origin", "https://example.com:7776"), withRemote(testLocal), withTLS()))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)

	loopback := newHarness(t)
	rec = loopback.serve(tradeRequest("not-a-code", withHeader("Origin", "https://127.0.0.1:7776"), withRemote(testLocal)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

// TestHostNameIsNoHostOnTheNetwork: the host name of the machine is refused on
// the network, as it is on loopback: no certificate names it.
func TestHostNameIsNoHostOnTheNetwork(t *testing.T) {
	h, _ := newNetworkHarness(t)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("workbench-host:7776"), withRemote(testLocal))),
		http.StatusForbidden, apitypes.CodeForbiddenHost)
}

// testFurtherAddr is a further address of the network harness. It is not an
// address of the machine, so the machine never holds it as its own.
const testFurtherAddr = "192.168.1.30"

// withFurther makes a harness on every address with the further addresses.
func withFurther(m *networkMachine, further ...string) func(*Options) {
	return func(o *Options) {
		onEveryAddress(m)(o)
		for _, a := range further {
			o.FurtherAddrs = append(o.FurtherAddrs, netip.MustParseAddr(a))
		}
	}
}

// A further address is a host and an origin of the network listener, with the
// port. It is served as a host also when the interfaces cannot be read, and it
// is refused on loopback.
func TestAFurtherAddressIsAHostAndAnOrigin(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, withFurther(m, testFurtherAddr))
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost(testFurtherAddr+":7776"), withRemote(testLocal), withTLS())), http.StatusOK)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost(testFurtherAddr+":7777"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withHost("192.168.1.31:7776"), withRemote(testLocal))), http.StatusForbidden, apitypes.CodeForbiddenHost)

	wantError(t, h.serve(tradeRequest("not-a-code", withHeader("Origin", "https://"+testFurtherAddr+":7776"), withRemote(testLocal), withTLS())),
		http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	wantError(t, h.serve(tradeRequest("not-a-code", withHeader("Origin", "https://192.168.1.31:7776"), withRemote(testLocal), withTLS())),
		http.StatusForbidden, apitypes.CodeForbiddenOrigin)

	// The further address comes last, after the addresses of the machine.
	urls := h.srv.hosts.workbenchURLs()
	if urls[0] != "http://127.0.0.1:7776/" {
		t.Errorf("the first workbench URL = %q, want the loopback URL", urls[0])
	}
	if last := urls[len(urls)-1]; last != "https://"+testFurtherAddr+":7776/" {
		t.Errorf("the last workbench URL = %q, want the further address", last)
	}
	nets := h.srv.hosts.networkURLs()
	if last := nets[len(nets)-1]; last != "https://"+testFurtherAddr+":7776/" {
		t.Errorf("the last network URL = %q, want the further address", last)
	}

	// The interfaces that cannot be read leave the further address a host.
	broken := &networkMachine{err: errors.New("no interfaces")}
	hb := newHarness(t, withFurther(broken, testFurtherAddr))
	wantStatus(t, hb.serve(request(http.MethodGet, "/api/v1/ping", withHost(testFurtherAddr+":7776"), withRemote(testLocal), withTLS())), http.StatusOK)

	// On loopback the further address is no host.
	loopback := newHarness(t, func(o *Options) {
		o.Addrs = m.Addrs
		o.FurtherAddrs = []netip.Addr{netip.MustParseAddr(testFurtherAddr)}
	})
	wantError(t, loopback.serve(request(http.MethodGet, "/api/v1/ping", withHost(testFurtherAddr+":7776"), withRemote(testLocal))),
		http.StatusForbidden, apitypes.CodeForbiddenHost)
}

// A request under a further address never counts as a request of this
// machine, also from loopback. The interface addresses still do, and the
// further address is not an address of the machine for fromThisMachine.
func TestAFurtherAddressIsNeverLocal(t *testing.T) {
	m := newNetworkMachine()
	rules := newHostRules(7776, true, m.Addrs, time.Now, slog.Default())
	rules.further = []netip.Addr{netip.MustParseAddr(testFurtherAddr)}
	further := testFurtherAddr + ":7776"
	tests := []struct {
		name   string
		host   string
		remote string
		want   bool
	}{
		{"further address, remote on loopback", further, "127.0.0.1:4000", false},
		{"further address, remote is an address of the machine", further, testMachineAddr + ":4000", false},
		{"further address, remote on the network", further, "192.0.2.50:4000", false},
		{"loopback address, remote on loopback", "127.0.0.1:7776", "127.0.0.1:4000", true},
		{"address of the machine, remote on the machine", testMachineAddr + ":7776", testMachineAddr + ":4000", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Host, r.RemoteAddr = tt.host, tt.remote
			if got := rules.local(r); got != tt.want {
				t.Errorf("local(host %s, remote %s) = %v, want %v", tt.host, tt.remote, got, tt.want)
			}
		})
	}

	// The further address is never an address of the machine.
	if rules.fromThisMachine(testFurtherAddr + ":4000") {
		t.Errorf("fromThisMachine of the further address = true, want false")
	}

	// When an interface holds the further address too, the request under it
	// still does not count as local.
	mirrored := &networkMachine{}
	mirrored.set(testMachineAddr, testFurtherAddr)
	mirror := newHostRules(7776, true, mirrored.Addrs, time.Now, slog.Default())
	mirror.further = rules.further
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host, r.RemoteAddr = further, testFurtherAddr+":4000"
	if mirror.local(r) {
		t.Errorf("a request under a further address that an interface holds counts as local")
	}
}
