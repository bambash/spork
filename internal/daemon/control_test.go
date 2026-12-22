package daemon

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/tlscert"
)

func TestControlBindFor(t *testing.T) {
	tests := []struct {
		name        string
		control     config.Control
		hasPassword bool
		want        controlBind
	}{
		{"the default", config.Control{Host: "127.0.0.1", Port: 7776}, false, controlBind{host: "127.0.0.1"}},
		{"the default with a password", config.Control{Host: "127.0.0.1", Port: 7776}, true, controlBind{host: "127.0.0.1"}},
		{"another loopback address with the switch", config.Control{Host: "127.0.0.2", Port: 7776, LAN: true}, true, controlBind{host: "127.0.0.1"}},
		{"every address without the switch", config.Control{Host: "0.0.0.0", Port: 7776}, true, controlBind{host: "127.0.0.1"}},
		{"every address without a password", config.Control{Host: "0.0.0.0", Port: 7776, LAN: true}, false, controlBind{host: "127.0.0.1", fallback: true, reason: apitypes.LANFallbackNoPassword}},
		{"every address with a password", config.Control{Host: "0.0.0.0", Port: 7776, LAN: true}, true, controlBind{host: "0.0.0.0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := controlBindFor(tt.control, tt.hasPassword); got != tt.want {
				t.Errorf("controlBindFor = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// listenRecord keeps the host that the daemon asked to bind.
type listenRecord struct {
	mu   sync.Mutex
	host string
}

func (l *listenRecord) get() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.host
}

// recordingSystem is the real system with a bind that records the host the
// daemon asks for and binds 127.0.0.1 in its place. No test binds an
// address that other machines reach.
func recordingSystem() (system, *listenRecord) {
	rec := &listenRecord{}
	sys := realSystem()
	sys.checkUpdates = false
	sys.listen = func(ctx context.Context, clk clock, host string, port int, setting string) (net.Listener, error) {
		rec.mu.Lock()
		rec.host = host
		rec.mu.Unlock()
		return listenExclusive(ctx, clk, "127.0.0.1", port, setting)
	}
	return sys, rec
}

func wantRunFileOnLoopback(t *testing.T, d *running) {
	t.Helper()
	addr, err := netipAddrPort(d.info.ControlAddr)
	if err != nil || addr.ip != "127.0.0.1" || addr.port == 0 {
		t.Errorf("run file control address = %q, want 127.0.0.1 with a port", d.info.ControlAddr)
	}
}

func TestTheControlListenerHoldsLoopbackWithoutTheSwitch(t *testing.T) {
	sys, rec := recordingSystem()
	d := startWith(t, testOptions(t), sys)
	if got := rec.get(); got != "127.0.0.1" {
		t.Errorf("the daemon bound %q, want 127.0.0.1", got)
	}
	wantRunFileOnLoopback(t, d)
}

func TestANetworkHostWithoutAPasswordHoldsLoopback(t *testing.T) {
	sys, rec := recordingSystem()
	opts := testOptions(t)
	opts.Config.Control.Host, opts.Config.Control.LAN = "0.0.0.0", true
	var logs syncBuffer
	opts.Logger = testLogger(&logs)
	// The settings route reads the config file, which the command line
	// writes before it starts the daemon.
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(opts.Layout.ConfigFile(), opts.Config); err != nil {
		t.Fatal(err)
	}
	d := startWith(t, opts, sys)

	if got := rec.get(); got != "127.0.0.1" {
		t.Errorf("the daemon bound %q without a password, want 127.0.0.1", got)
	}
	wantRunFileOnLoopback(t, d)
	if !strings.Contains(logs.String(), "no workbench password is set") {
		t.Errorf("the log does not say why the workbench stays on 127.0.0.1:\n%s", logs.String())
	}
	var got apitypes.ControlSettings
	if err := newClient(t, opts.Layout).Do(callContext(t), http.MethodGet, "/api/v1/settings/control", nil, &got); err != nil {
		t.Fatalf("GET /api/v1/settings/control: %v", err)
	}
	if !got.LANFallback || got.Host != "0.0.0.0" || !got.LAN || got.BoundAddr != d.info.ControlAddr || got.PasswordSet {
		t.Errorf("settings = %+v, want the fallback reported with the saved host and the bound address %s", got, d.info.ControlAddr)
	}
}

func TestANetworkHostWithAPasswordBindsEveryAddress(t *testing.T) {
	sys, rec := recordingSystem()
	opts := testOptions(t)
	opts.Config.Control.Host, opts.Config.Control.LAN = "0.0.0.0", true
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	record, err := password.Hash("an invented test password", 1000, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := password.Write(opts.Layout.WorkbenchPasswordFile(), record); err != nil {
		t.Fatal(err)
	}
	d := startWith(t, opts, sys)

	if got := rec.get(); got != "0.0.0.0" {
		t.Errorf("the daemon bound %q with a password, want 0.0.0.0", got)
	}
	// The command line still reaches the daemon at 127.0.0.1.
	wantRunFileOnLoopback(t, d)
	if err := newClient(t, opts.Layout).Ping(callContext(t)); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

// networkOptions are the options of a daemon on the network: every address,
// and a workbench password, so the listener holds every address.
func networkOptions(t *testing.T) Options {
	t.Helper()
	opts := testOptions(t)
	opts.Config.Control.Host, opts.Config.Control.LAN = "0.0.0.0", true
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	record, err := password.Hash("an invented test password", 1000, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := password.Write(opts.Layout.WorkbenchPasswordFile(), record); err != nil {
		t.Fatal(err)
	}
	return opts
}

func TestTheDaemonServesHTTPSOnTheNetwork(t *testing.T) {
	sys, rec := recordingSystem()
	opts := networkOptions(t)
	d := startWith(t, opts, sys)

	if got := rec.get(); got != "0.0.0.0" {
		t.Errorf("the daemon bound %q with a password and a certificate, want 0.0.0.0", got)
	}
	authority, err := os.ReadFile(opts.Layout.CAFile())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(authority) {
		t.Fatal("the authority file holds no certificate")
	}
	secure := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	resp, err := secure.Get("https://" + d.info.ControlAddr + "/api/v1/ping")
	if err != nil {
		t.Fatalf("GET over HTTPS: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HTTPS ping: status %d, want 200", resp.StatusCode)
	}
	if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS13 {
		t.Errorf("the connection is not TLS 1.3: %+v", resp.TLS)
	}
	// The command line reaches the daemon over plain HTTP on this machine.
	if err := newClient(t, opts.Layout).Ping(callContext(t)); err != nil {
		t.Errorf("Ping over plain HTTP from this machine: %v", err)
	}
}

func TestACertificateFailureRefusesTheNetworkWithAFallbackReason(t *testing.T) {
	sys, rec := recordingSystem()
	opts := networkOptions(t)
	// A folder where the authority file belongs: the certificate cannot be read.
	if err := os.Mkdir(opts.Layout.CAFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	opts.Logger = testLogger(&logs)
	startWith(t, opts, sys)

	if got := rec.get(); got != "0.0.0.0" {
		t.Errorf("the daemon bound %q, want 0.0.0.0: other machines are refused, not dropped", got)
	}
	if !strings.Contains(logs.String(), "could not be made or read") {
		t.Errorf("the log does not say the certificate failed:\n%s", logs.String())
	}
	var got apitypes.ControlSettings
	if err := newClient(t, opts.Layout).Do(callContext(t), http.MethodGet, "/api/v1/settings/control", nil, &got); err != nil {
		t.Fatalf("GET /api/v1/settings/control: %v", err)
	}
	if got.LANFallbackReason != apitypes.LANFallbackCertificate || got.Certificate != nil || !got.LANFallback {
		t.Errorf("settings = %+v, want the certificate fallback, the flag set, and no certificate", got)
	}
	var list apitypes.NotificationList
	if err := newClient(t, opts.Layout).Do(callContext(t), http.MethodGet, "/api/v1/notifications", nil, &list); err != nil {
		t.Fatalf("GET /api/v1/notifications: %v", err)
	}
	found := 0
	for _, n := range list.Notifications {
		if n.Kind == apitypes.NotifyKindHTTPSFailed {
			found++
			if len(n.Params) != 0 {
				t.Errorf("the notice has parameters %v", n.Params)
			}
		}
	}
	if found != 1 {
		t.Errorf("the notice of the failure appears %d times, want once", found)
	}
}

func TestTheFirstStartWithTheNetworkRaisesTheNotice(t *testing.T) {
	sys, _ := recordingSystem()
	opts := networkOptions(t)
	startWith(t, opts, sys)

	info, err := tlscert.Read(tlscert.FilesOf(opts.Layout))
	if err != nil {
		t.Fatal(err)
	}
	var list apitypes.NotificationList
	if err := newClient(t, opts.Layout).Do(callContext(t), http.MethodGet, "/api/v1/notifications", nil, &list); err != nil {
		t.Fatalf("GET /api/v1/notifications: %v", err)
	}
	for _, n := range list.Notifications {
		if n.Kind == apitypes.NotifyKindWorkbenchHTTPS && n.Params[apitypes.NotifyParamFingerprint] == info.AuthorityFingerprint {
			return
		}
	}
	t.Errorf("no notice of the new authority %s in %+v", info.AuthorityFingerprint, list.Notifications)
}

// TestTheCommandLineWorksInNetworkMode: the requests that spork status, spork
// open and spork stop send reach the daemon over plain HTTP on 127.0.0.1 with
// the admin token, and get their answers in network mode.
func TestTheCommandLineWorksInNetworkMode(t *testing.T) {
	sys, _ := recordingSystem()
	opts := networkOptions(t)
	d := startWith(t, opts, sys)
	c := newClient(t, opts.Layout)
	ctx := callContext(t)

	var meta apitypes.Meta
	if err := c.Do(ctx, http.MethodGet, "/api/v1/meta", nil, &meta); err != nil {
		t.Fatalf("status: GET /api/v1/meta: %v", err)
	}
	if meta.CertificateFingerprint == "" {
		t.Error("status: the meta answer has no certificate fingerprint in network mode")
	}
	var nonce apitypes.NonceResponse
	if err := c.Do(ctx, http.MethodPost, "/api/v1/auth/nonce", nil, &nonce); err != nil {
		t.Fatalf("open: POST /api/v1/auth/nonce: %v", err)
	}
	// spork open signs in on this machine, at the loopback address of the run file.
	if want := "http://" + d.info.ControlAddr + "/#"; !strings.HasPrefix(nonce.LoginURL, want) {
		t.Errorf("open: the sign-in address is %q, want it to start with %q", nonce.LoginURL, want)
	}
	if _, err := c.StopDaemon(ctx, 0, false); err != nil {
		t.Fatalf("stop: POST /api/v1/daemon/stop: %v", err)
	}
	if err := d.wait(t); err != nil {
		t.Errorf("the daemon did not stop cleanly after the stop request: %v", err)
	}
}

// remoteFakeConn claims a remote address of another machine, so the daemon
// treats the connection as one from the network. The bytes are the real ones.
type remoteFakeConn struct {
	net.Conn
	remote net.Addr
}

func (c *remoteFakeConn) RemoteAddr() net.Addr { return c.remote }

// remoteFakeListener hands out the connections of the listener with a remote
// address of another machine.
type remoteFakeListener struct {
	net.Listener
	remote string
}

func (l *remoteFakeListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	addr, err := net.ResolveTCPAddr("tcp", l.remote)
	if err != nil {
		return nil, err
	}
	return &remoteFakeConn{Conn: c, remote: addr}, nil
}

// TestASignInOverTLSFromTheNetworkIsAFullSession: a device signs in with the
// password over real TLS through the daemon's listener. The session is saved
// with the TLS mark, and it passes a route that only a session of this machine
// may call.
func TestASignInOverTLSFromTheNetworkIsAFullSession(t *testing.T) {
	sys, rec := recordingSystem()
	listen := sys.listen
	sys.listen = func(ctx context.Context, clk clock, host string, port int, setting string) (net.Listener, error) {
		ln, err := listen(ctx, clk, host, port, setting)
		if err != nil {
			return nil, err
		}
		return &remoteFakeListener{Listener: ln, remote: "192.168.1.50:4000"}, nil
	}
	opts := networkOptions(t)
	d := startWith(t, opts, sys)
	_ = rec

	authority, err := os.ReadFile(opts.Layout.CAFile())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(authority) {
		t.Fatal("the authority file holds no certificate")
	}
	secure := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	base := "https://" + d.info.ControlAddr
	body := strings.NewReader(`{"password":"an invented test password"}`)
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/auth/password", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := secure.Do(req)
	if err != nil {
		t.Fatalf("sign-in over TLS: %v", err)
	}
	var session apitypes.SessionResponse
	err = json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || session.Token == "" {
		t.Fatalf("sign-in over TLS: status %d, decode %v", resp.StatusCode, err)
	}

	// A route that only a session of this machine may call: the network session
	// over TLS may call it too.
	req, err = http.NewRequest(http.MethodPut, base+"/api/v1/settings/control", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	credential, ok := credentialVia(t, secure, base, session.Token)
	if !ok {
		t.Fatal("the ping over TLS gives no run for the session")
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	resp, err = secure.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var answer apitypes.ErrorInfo
	_ = json.NewDecoder(resp.Body).Decode(&answer)
	resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && answer.Code == apitypes.CodeLocalSessionRequired {
		t.Errorf("a session over TLS was refused for its session: %+v", answer)
	}

	// The session file keeps the mark of the transport.
	data, err := os.ReadFile(opts.Layout.SessionsFile())
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Sessions []struct {
			Network bool `json:"network"`
			TLS     bool `json:"tls"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	marked := 0
	for _, s := range file.Sessions {
		if s.Network && s.TLS {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("the session file holds %d sessions of the network made over TLS, want 1", marked)
	}
}

// TestAClientThatOffersOnlyTLS12IsRefused: the listener takes TLS 1.3 only.
func TestAClientThatOffersOnlyTLS12IsRefused(t *testing.T) {
	sys, _ := recordingSystem()
	opts := networkOptions(t)
	d := startWith(t, opts, sys)
	authority, err := os.ReadFile(opts.Layout.CAFile())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(authority)
	old := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS12},
	}}
	if resp, err := old.Get("https://" + d.info.ControlAddr + "/api/v1/ping"); err == nil {
		resp.Body.Close()
		t.Error("a client that offers only TLS 1.2 was served")
	}
}

// A sign-in over TLS under a further address works: the certificate names the
// address, and the Host check admits it.
func TestASignInUnderAFurtherAddress(t *testing.T) {
	sys, _ := recordingSystem()
	listen := sys.listen
	sys.listen = func(ctx context.Context, clk clock, host string, port int, setting string) (net.Listener, error) {
		ln, err := listen(ctx, clk, host, port, setting)
		if err != nil {
			return nil, err
		}
		return &remoteFakeListener{Listener: ln, remote: "192.168.1.50:4000"}, nil
	}
	opts := networkOptions(t)
	opts.Config.Network.Addresses = []string{"10.254.253.20"}
	d := startWith(t, opts, sys)

	authority, err := os.ReadFile(opts.Layout.CAFile())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(authority) {
		t.Fatal("the authority file holds no certificate")
	}
	_, port, err := net.SplitHostPort(d.info.ControlAddr)
	if err != nil {
		t.Fatal(err)
	}
	// Every dial goes to the listener of the daemon. The URL names the
	// further address, so the certificate and the Host are checked for it.
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	secure := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, d.info.ControlAddr)
		},
	}}
	body := strings.NewReader(`{"password":"an invented test password"}`)
	req, err := http.NewRequest(http.MethodPost, "https://"+net.JoinHostPort("10.254.253.20", port)+"/api/v1/auth/password", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := secure.Do(req)
	if err != nil {
		t.Fatalf("sign-in over TLS under the further address: %v", err)
	}
	var session apitypes.SessionResponse
	err = json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || session.Token == "" {
		t.Fatalf("sign-in under the further address: status %d, decode %v", resp.StatusCode, err)
	}
}
