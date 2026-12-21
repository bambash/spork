package daemon

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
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

func TestACertificateFailureFallsBackToLoopback(t *testing.T) {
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
	if got.LANFallbackReason != apitypes.LANFallbackCertificate || got.Certificate != nil || got.LANFallback {
		t.Errorf("settings = %+v, want the certificate fallback and no certificate", got)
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
