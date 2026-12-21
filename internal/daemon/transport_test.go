package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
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
	go func() { _ = srv.Serve(newSplitListener(ln, certs.TLSConfig(), defaultSplitOptions(10*time.Second))) }()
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

// timedServer serves the split listener with short deadlines and the handler
// given. It returns the address and the listener, whose waiting count a test
// reads.
func timedServer(t *testing.T, certs *tlscert.Manager, opts splitOptions, handler http.Handler) (string, *splitListener) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler, ConnContext: httpguard.ConnContext, ReadHeaderTimeout: opts.HeaderWait}
	sl := newSplitListener(ln, certs.TLSConfig(), opts)
	go func() { _ = srv.Serve(sl) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), sl
}

// streamHandler writes eight chunks, sixty milliseconds apart: longer than the
// sniff deadline of the test.
func streamHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		for i := range 8 {
			_, _ = fmt.Fprintf(w, "chunk %d\n", i)
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(60 * time.Millisecond)
		}
	})
}

// wantAllChunks reads a streamed answer and checks that every chunk came.
func wantAllChunks(t *testing.T, resp *http.Response) {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("the stream was cut after %d bytes: %v", len(body), err)
	}
	if !strings.Contains(string(body), "chunk 7") {
		t.Errorf("the stream ended early: %q", body)
	}
}

// TestALongStreamOverPlainHTTPIsNotCut: an answer that takes longer than the
// sniff deadline reaches the client whole.
func TestALongStreamOverPlainHTTPIsNotCut(t *testing.T) {
	certs, _ := testCertificates(t)
	addr, _ := timedServer(t, certs, timedOptions(100*time.Millisecond, 100*time.Millisecond), streamHandler())
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	wantAllChunks(t, resp)
}

// TestALongStreamOverTLSIsNotCut: the same over TLS.
func TestALongStreamOverTLSIsNotCut(t *testing.T) {
	certs, layout := testCertificates(t)
	addr, _ := timedServer(t, certs, timedOptions(100*time.Millisecond, 100*time.Millisecond), streamHandler())
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: authorityPool(t, layout)},
	}}
	resp, err := client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	wantAllChunks(t, resp)
}

// pausedWriter sends the first write in two parts, with a pause between them.
type pausedWriter struct {
	net.Conn
	pause time.Duration
	once  bool
}

func (p *pausedWriter) Write(b []byte) (int, error) {
	if p.once || len(b) < 2 {
		return p.Conn.Write(b)
	}
	p.once = true
	if _, err := p.Conn.Write(b[:1]); err != nil {
		return 0, err
	}
	time.Sleep(p.pause)
	n, err := p.Conn.Write(b[1:])
	return n + 1, err
}

// TestAHelloInTwoWritesWithAPauseWorksOverTLS: a client that sends its hello in
// two parts, with a pause shorter than the sniff deadline, is served.
func TestAHelloInTwoWritesWithAPauseWorksOverTLS(t *testing.T) {
	certs, layout := testCertificates(t)
	addr, _ := timedServer(t, certs, timedOptions(500*time.Millisecond, time.Second), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tls")
	}))
	raw, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tlsConn := tls.Client(&pausedWriter{Conn: raw, pause: 50 * time.Millisecond}, &tls.Config{RootCAs: authorityPool(t, layout), ServerName: "127.0.0.1"})
	if _, err := tlsConn.Write([]byte("GET / HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatalf("write over TLS: %v", err)
	}
	reply, err := io.ReadAll(tlsConn)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("read over TLS: %v", err)
	}
	if !strings.Contains(string(reply), "200 OK") {
		t.Errorf("the reply to the split hello is %q", reply)
	}
}

// TestAHelloInTwoWritesWithAPauseWorksOverPlainHTTP: the same over plain HTTP,
// where the first byte is the G of GET.
func TestAHelloInTwoWritesWithAPauseWorksOverPlainHTTP(t *testing.T) {
	certs, _ := testCertificates(t)
	addr, _ := timedServer(t, certs, timedOptions(500*time.Millisecond, time.Second), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain")
	}))
	raw, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	w := &pausedWriter{Conn: raw, pause: 50 * time.Millisecond}
	if _, err := w.Write([]byte("GET / HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(raw)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(reply), "200 OK") || !strings.HasSuffix(string(reply), "plain") {
		t.Errorf("the reply to the split request is %q", reply)
	}
}

// TestAClientThatSendsOneByteIsClosedAndGivesItsSlotBack: a client that sends
// one byte and stops is closed at the deadline. After 300 of them in sequence
// a good client is still served, and no slot stays taken.
func TestAClientThatSendsOneByteIsClosedAndGivesItsSlotBack(t *testing.T) {
	certs, _ := testCertificates(t)
	addr, sl := timedServer(t, certs, timedOptions(10*time.Millisecond, 10*time.Millisecond),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "plain") }))
	for i := range 300 {
		c, err := net.Dial("tcp4", addr)
		if err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
		if _, err := c.Write([]byte("G")); err != nil {
			t.Fatalf("connection %d: write: %v", i, err)
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		start := time.Now()
		if _, err := io.ReadAll(c); err != nil {
			t.Fatalf("connection %d was not closed at the deadline: %v", i, err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("connection %d took %v to close", i, elapsed)
		}
		c.Close()
	}
	if lo, rem, addrs := sl.waiting(); lo != 0 || rem != 0 || addrs != 0 {
		t.Errorf("waiting after the closed connections: loopback %d, remote %d, addresses %d, want none", lo, rem, addrs)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("a good client after 300 bad ones: %v", err)
	}
	resp.Body.Close()
}

// timedOptions are the options of a test: short deadlines, and the defaults of
// the bounds.
func timedOptions(sniff, header time.Duration) splitOptions {
	opts := defaultSplitOptions(header)
	opts.SniffWait = sniff
	return opts
}

// fakeConn is one end of a pipe whose remote address the test chooses. Its
// deadlines and its close work as those of the pipe.
type fakeConn struct {
	net.Conn
	remote net.Addr
	closed bool
	mu     sync.Mutex
}

func (f *fakeConn) RemoteAddr() net.Addr { return f.remote }

func (f *fakeConn) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return f.Conn.Close()
}

func (f *fakeConn) wasClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// fakeListener hands out the connections that a test queues, then fails.
type fakeListener struct {
	conns chan net.Conn
}

func (l *fakeListener) Accept() (net.Conn, error) {
	c, ok := <-l.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}

func (l *fakeListener) Close() error   { return nil }
func (l *fakeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// fakeFrom makes a connection that claims the remote address. The other end of
// the pipe is returned too, so a test can write to it.
func fakeFrom(remote string) (*fakeConn, net.Conn) {
	server, client := net.Pipe()
	addr, err := net.ResolveTCPAddr("tcp", remote)
	if err != nil {
		panic(err)
	}
	return &fakeConn{Conn: server, remote: addr}, client
}

// acceptFrom runs the Accept of a listener over the queued connections and
// returns the connections that it accepted. The ones it refused are closed by
// Accept.
func acceptFrom(t *testing.T, sl *splitListener, remotes ...string) ([]*splitConn, []*fakeConn, []net.Conn) {
	t.Helper()
	fl := sl.Listener.(*fakeListener)
	var all []*fakeConn
	var clients []net.Conn
	for _, r := range remotes {
		c, client := fakeFrom(r)
		all = append(all, c)
		clients = append(clients, client)
		fl.conns <- c
	}
	close(fl.conns)
	var accepted []*splitConn
	for {
		c, err := sl.Accept()
		if err != nil {
			break
		}
		accepted = append(accepted, c.(*splitConn))
	}
	return accepted, all, clients
}

func newFakeSplit(opts splitOptions) *splitListener {
	return newSplitListener(&fakeListener{conns: make(chan net.Conn, 1000)}, &tls.Config{}, opts)
}

// TestAFloodFromOneAddressLeavesLoopbackAndOtherAddressesServed: 300 silent
// connections from one address take that address's bound, and nothing more.
// A connection from this machine and one from a second address are accepted.
func TestAFloodFromOneAddressLeavesLoopbackAndOtherAddressesServed(t *testing.T) {
	sl := newFakeSplit(defaultSplitOptions(time.Second))
	remotes := make([]string, 0, 302)
	for range 300 {
		remotes = append(remotes, "192.168.1.50:4000")
	}
	remotes = append(remotes, "127.0.0.1:5000", "192.168.1.60:4000")
	accepted, all, clients := acceptFrom(t, sl, remotes...)
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	if len(accepted) != maxSniffingPerAddress+2 {
		t.Fatalf("accepted %d connections, want %d: 16 of the flood, the loopback one and the second address", len(accepted), maxSniffingPerAddress+2)
	}
	closed := 0
	for _, c := range all {
		if c.wasClosed() {
			closed++
		}
	}
	if closed != 300-maxSniffingPerAddress {
		t.Errorf("%d connections were closed, want %d of the flood", closed, 300-maxSniffingPerAddress)
	}
	if last := accepted[len(accepted)-1].RemoteAddr().String(); last != "192.168.1.60:4000" {
		t.Errorf("the last accepted connection is from %s, want the second address", last)
	}
}

// TestSixteenFromOneAddressRefuseTheSeventeenthAlone: the seventeenth connection
// from one address is closed, and a connection from another address is not.
func TestSixteenFromOneAddressRefuseTheSeventeenthAlone(t *testing.T) {
	sl := newFakeSplit(defaultSplitOptions(time.Second))
	var remotes []string
	for range maxSniffingPerAddress + 1 {
		remotes = append(remotes, "192.168.1.50:4000")
	}
	remotes = append(remotes, "192.168.1.60:4000")
	accepted, all, clients := acceptFrom(t, sl, remotes...)
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	if len(accepted) != maxSniffingPerAddress+1 {
		t.Errorf("accepted %d, want 16 from the first address and 1 from the second", len(accepted))
	}
	if !all[maxSniffingPerAddress].wasClosed() {
		t.Error("the seventeenth connection from one address was not closed")
	}
	if all[len(all)-1].wasClosed() {
		t.Error("the connection from another address was closed")
	}
}

// TestSlotsComeBackAfterTheDeadlineAndAFailedHandshake: a silent client is
// closed at the deadline, and a client that sends a broken hello is closed by
// the failed handshake. Each gives its slot back.
func TestSlotsComeBackAfterTheDeadlineAndAFailedHandshake(t *testing.T) {
	sl := newFakeSplit(timedOptions(20*time.Millisecond, time.Second))
	silent, silentClient := fakeFrom("192.168.1.50:4000")
	defer silentClient.Close()
	broken, brokenClient := fakeFrom("192.168.1.50:4001")
	defer brokenClient.Close()
	fl := sl.Listener.(*fakeListener)
	fl.conns <- silent
	fl.conns <- broken
	close(fl.conns)
	var got []*splitConn
	for {
		c, err := sl.Accept()
		if err != nil {
			break
		}
		got = append(got, c.(*splitConn))
	}
	if len(got) != 2 {
		t.Fatalf("accepted %d, want 2", len(got))
	}
	if _, _, addrs := sl.waiting(); addrs != 1 {
		t.Fatalf("addresses waiting = %d, want 1 before the sniff", addrs)
	}
	// The silent client: the first read gives up at the deadline.
	buf := make([]byte, 1)
	if _, err := got[0].Read(buf); err == nil {
		t.Fatal("a silent client's read did not fail at the deadline")
	}
	// The broken hello: a record type of a handshake, then a short junk record
	// and the end of the client, so the handshake fails.
	go func() {
		_, _ = brokenClient.Write([]byte{0x16, 0x03, 0x01, 0x00, 0x01, 0xff})
		brokenClient.Close()
	}()
	if _, err := got[1].Read(buf); err == nil {
		t.Fatal("a broken hello did not fail")
	}
	if lo, rem, addrs := sl.waiting(); lo != 0 || rem != 0 || addrs != 0 {
		t.Errorf("slots still taken after the deadline and the failed handshake: %d, %d, %d", lo, rem, addrs)
	}
}

// TestSlotsComeBackWhenAConnectionIsClosedDuringTheSniffAndTwice: closing a
// connection that waits gives its slot back, and a second close gives nothing
// back again.
func TestSlotsComeBackWhenAConnectionIsClosedDuringTheSniffAndTwice(t *testing.T) {
	sl := newFakeSplit(defaultSplitOptions(time.Second))
	c, client := fakeFrom("192.168.1.50:4000")
	defer client.Close()
	fl := sl.Listener.(*fakeListener)
	fl.conns <- c
	close(fl.conns)
	acc, err := sl.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if _, rem, _ := sl.waiting(); rem != 1 {
		t.Fatalf("remote waiting = %d, want 1", rem)
	}
	_ = acc.Close()
	_ = acc.Close()
	if lo, rem, addrs := sl.waiting(); lo != 0 || rem != 0 || addrs != 0 {
		t.Errorf("slots after a close during the sniff: %d, %d, %d, want none", lo, rem, addrs)
	}
}

// TestTheListenerEndsWithNoSlotTaken: after the listener closes and every
// accepted connection has closed, the map of addresses is empty.
func TestTheListenerEndsWithNoSlotTaken(t *testing.T) {
	sl := newFakeSplit(defaultSplitOptions(time.Second))
	accepted, _, clients := acceptFrom(t, sl, "192.168.1.50:4000", "192.168.1.60:4000", "127.0.0.1:5000")
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	if lo, rem, addrs := sl.waiting(); lo != 1 || rem != 2 || addrs != 2 {
		t.Fatalf("waiting = %d, %d, %d, want 1 loopback, 2 remote at 2 addresses", lo, rem, addrs)
	}
	// The listener does not take the slots back: each connection does, when it closes.
	_ = sl.Close()
	for _, c := range accepted {
		_ = c.Close()
	}
	if lo, rem, addrs := sl.waiting(); lo != 0 || rem != 0 || addrs != 0 {
		t.Errorf("after the listener and the connections closed the slots are %d, %d, %d, want none", lo, rem, addrs)
	}
}
