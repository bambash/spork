package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/tlscert"
)

// testCertificates opens a certificate manager in a temporary home, with no
// address of the machine beyond 127.0.0.1.
func testCertificates(t *testing.T) (*tlscert.Manager, config.Layout) {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	if err := os.MkdirAll(layout.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := tlscert.Open(tlscert.Options{
		Files: tlscert.FilesOf(layout),
		Addrs: func() ([]netip.Addr, error) { return nil, nil },
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("tlscert.Open: %v", err)
	}
	return m, layout
}

// authorityPool returns the pool that trusts the authority of the home.
func authorityPool(t *testing.T, layout config.Layout) *x509.CertPool {
	t.Helper()
	pem, err := os.ReadFile(layout.CAFile())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		t.Fatal("the authority file holds no certificate")
	}
	return pool
}

// splitServer serves the split listener of the certificates on 127.0.0.1 with
// a handler that says whether a request came over TLS.
func splitServer(t *testing.T, certs *tlscert.Manager) (*http.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if httpguard.OverTLS(r) {
				_, _ = io.WriteString(w, "tls")
				return
			}
			_, _ = io.WriteString(w, "plain")
		}),
		ConnContext:       httpguard.ConnContext,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = srv.Serve(newSplitListener(ln, certs.TLSConfig(), 10*time.Second)) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv, ln.Addr().String()
}

// get reads a page with the client, and returns the answer and the protocol.
func get(t *testing.T, client *http.Client, url string) (string, string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	proto := ""
	if resp.TLS != nil {
		proto = resp.TLS.NegotiatedProtocol
	}
	return string(body), proto
}

func TestTheSplitListenerServesTLSAndPlainHTTPOnOnePort(t *testing.T) {
	certs, layout := testCertificates(t)
	_, addr := splitServer(t, certs)

	plain := &http.Client{Timeout: 5 * time.Second}
	if body, _ := get(t, plain, "http://"+addr+"/"); body != "plain" {
		t.Errorf("plain client got %q, want plain", body)
	}
	secure := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: authorityPool(t, layout)},
	}}
	body, proto := get(t, secure, "https://"+addr+"/")
	if body != "tls" {
		t.Errorf("TLS client got %q, want tls", body)
	}
	if proto == "h2" {
		t.Errorf("negotiated protocol %q, want HTTP/1.1", proto)
	}
}

func TestAClientThatSendsNothingBlocksNoOther(t *testing.T) {
	certs, _ := testCertificates(t)
	_, addr := splitServer(t, certs)

	silent, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("a plain client waited behind a silent one: %v", err)
	}
	resp.Body.Close()
}

func TestShutdownEndsAClientThatSentNothing(t *testing.T) {
	certs, _ := testCertificates(t)
	srv, addr := splitServer(t, certs)

	silent, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	// Let the server take the connection before the shutdown.
	time.Sleep(50 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		// A connection that has sent nothing is not idle for net/http
		// until it is five seconds old. The daemon closes such connections
		// after its grace time, and so does this test.
		_ = srv.Close()
	}
	_ = silent.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	if _, err := silent.Read(buf); !errors.Is(err, io.EOF) {
		t.Errorf("the silent client read %v after the shutdown, want EOF", err)
	}
}

func TestATLSClientWithoutTheAuthorityFails(t *testing.T) {
	certs, _ := testCertificates(t)
	_, addr := splitServer(t, certs)

	// The default roots do not hold the authority of Spork.
	strict := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{},
	}}
	if _, err := strict.Get("https://" + addr + "/"); err == nil {
		t.Fatal("a client without the authority connected")
	}
	// The server stays up for the next client.
	plain := &http.Client{Timeout: 5 * time.Second}
	if body, _ := get(t, plain, "http://"+addr+"/"); body != "plain" {
		t.Errorf("after a failed handshake the server answered %q, want plain", body)
	}
}

func TestTheSniffHasALimitOfWaitingConnections(t *testing.T) {
	certs, _ := testCertificates(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	sl := newSplitListener(ln, certs.TLSConfig(), 0).(*splitListener)
	sl.waiting.Store(maxSniffing)

	// Accept closes the connection that comes past the limit, and then waits
	// for the next one, so the test runs it beside the dial.
	type result struct {
		conn net.Conn
		err  error
	}
	done := make(chan result, 1)
	go func() {
		c, err := sl.Accept()
		done <- result{c, err}
	}()
	refused, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	_ = refused.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := refused.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection past the limit read %v, want EOF", err)
	}

	sl.waiting.Store(0)
	accepted, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	res := <-done
	if res.err != nil {
		t.Fatal(res.err)
	}
	defer res.conn.Close()
	if got := sl.waiting.Load(); got != 1 {
		t.Errorf("waiting = %d after one accepted connection, want 1", got)
	}
}
