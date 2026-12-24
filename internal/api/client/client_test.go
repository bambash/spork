package client_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/version"
)

// fixtureToken stands in for an admin token where no real daemon checks it.
const fixtureToken = "fixture-admin-token-for-the-tests-only"

// syncBuffer is a buffer that many goroutines can write.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// stopCounter is the daemon service of the tests. It records each stop
// request, and answers with the requests in flight that the test sets.
type stopCounter struct {
	mu       sync.Mutex
	stops    int
	waits    []time.Duration
	engines  []bool
	inFlight int
}

func (s *stopCounter) RequestStop(wait time.Duration, engines bool) (int, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops++
	s.waits = append(s.waits, wait)
	s.engines = append(s.engines, engines)
	if s.inFlight == 0 {
		return 0, 0
	}
	return s.inFlight, wait
}

// setInFlight sets the requests in flight that a stop request finds.
func (s *stopCounter) setInFlight(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight = n
}

// stopError keeps the error of a StopDaemon call, for a table of calls.
func stopError(_ apitypes.DaemonStopAnswer, err error) error { return err }

func (s *stopCounter) Stops() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stops
}

// daemon is a real control plane on a port that the system chooses, with
// the run file that a daemon writes.
type daemon struct {
	layout config.Layout
	url    string
	addr   string
	port   int
	stops  *stopCounter
	logs   *syncBuffer
	// token is the admin token of the control plane.
	token string
}

func startDaemon(t *testing.T) *daemon {
	t.Helper()
	return startDaemonIn(t, newLayout(t))
}

// startDaemonIn starts a control plane on a home that exists, and writes
// its run file.
func startDaemonIn(t *testing.T, layout config.Layout) *daemon {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	t.Cleanup(ts.Close)
	addr := ts.Listener.Addr().(*net.TCPAddr)

	d := &daemon{layout: layout, addr: addr.String(), port: addr.Port, stops: &stopCounter{}, logs: &syncBuffer{}}
	hub := events.NewHub()
	t.Cleanup(hub.Close)
	srv, err := api.New(api.Options{
		Layout:      layout,
		ControlPort: addr.Port,
		GatewayPort: 7775,
		Version:     version.Info{Version: "1.2.3", Commit: "0123456789abcdef"},
		Logger:      slog.New(slog.NewTextHandler(d.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Events:      hub,
		Services:    api.Services{Daemon: d.stops},
	})
	if err != nil {
		t.Fatalf("build the control plane: %v", err)
	}
	t.Cleanup(srv.Close)
	ts.Config.Handler = srv.Handler()
	ts.Start()
	d.url = ts.URL
	d.token = readTokenFile(t, layout)

	writeRunFile(t, layout, addr.String())
	return d
}

func readTokenFile(t *testing.T, layout config.Layout) string {
	t.Helper()
	data, err := os.ReadFile(layout.AdminTokenFile())
	if err != nil {
		t.Fatalf("read the admin token file: %v", err)
	}
	return strings.TrimSpace(string(data))
}

func writeRunFile(t *testing.T, layout config.Layout, controlAddr string) {
	t.Helper()
	err := client.WriteRunInfo(layout, client.RunInfo{
		PID:         os.Getpid(),
		StartedAt:   time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC),
		ControlAddr: controlAddr,
		GatewayAddr: "127.0.0.1:7775",
		Version:     "1.2.3",
	})
	if err != nil {
		t.Fatalf("write the run file: %v", err)
	}
}

// newClient returns a client for the daemon of the layout.
func newClient(t *testing.T, layout config.Layout) *client.Client {
	t.Helper()
	c, err := client.New(layout)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

// testContext returns a context that ends with the test or after a time
// that no call needs.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// seen is one request that a stub got.
type seen struct {
	method string
	host   string
	path   string
	query  string
	proto  string
	// conn is the number of the connection that carried the request. The
	// stub counts its connections.
	conn   int64
	header http.Header
	body   string
}

// isPing reports whether the request is a ping that asks for a proof.
func (r seen) isPing() bool {
	return r.method == http.MethodGet && r.path == "/api/v1/ping" && strings.HasPrefix(r.query, "challenge=")
}

// stub is a program on a port that is not a real daemon. It keeps every
// request that it gets.
type stub struct {
	server *httptest.Server
	url    string
	addr   string

	mu       sync.Mutex
	requests []seen
}

// connNumber is the key of the number of a connection in the context of a
// request to a stub.
type connNumber struct{}

// startStub serves the handler on a port that the system chooses.
func startStub(t *testing.T, handler http.HandlerFunc) *stub {
	t.Helper()
	s := &stub{}
	s.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		conn, _ := r.Context().Value(connNumber{}).(int64)
		s.mu.Lock()
		s.requests = append(s.requests, seen{
			method: r.Method,
			host:   r.Host,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			proto:  r.Proto,
			conn:   conn,
			header: r.Header.Clone(),
			body:   string(body),
		})
		s.mu.Unlock()
		handler(w, r)
	}))
	// The address of the other end does not name a connection: the system
	// can give a port to a second connection.
	var conns atomic.Int64
	s.server.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, connNumber{}, conns.Add(1))
	}
	s.server.Start()
	t.Cleanup(s.server.Close)
	s.url = s.server.URL
	s.addr = s.server.Listener.Addr().String()
	return s
}

func (s *stub) seen() []seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seen(nil), s.requests...)
}

// pings returns the number of pings that asked the stub for a proof.
func (s *stub) pings() int {
	count := 0
	for _, req := range s.seen() {
		if req.isPing() {
			count++
		}
	}
	return count
}

// withToken returns the number of requests that carried an Authorization
// header or the fixture token in any place.
func (s *stub) withToken() int {
	count := 0
	for _, req := range s.seen() {
		if req.header.Get("Authorization") != "" || holdsToken(req) {
			count++
		}
	}
	return count
}

// holdsToken reports whether a request holds the fixture token in its
// address, its headers or its body.
func holdsToken(req seen) bool {
	if strings.Contains(req.path+"?"+req.query+req.body, fixtureToken) {
		return true
	}
	for _, values := range req.header {
		if strings.Contains(strings.Join(values, "\n"), fixtureToken) {
			return true
		}
	}
	return false
}

// stubLayout returns a layout whose run file names the address, with a
// token file that holds the fixture token.
func stubLayout(t *testing.T, addr string) config.Layout {
	t.Helper()
	layout := newLayout(t)
	if err := os.WriteFile(layout.AdminTokenFile(), []byte(fixtureToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeRunFile(t, layout, addr)
	return layout
}

// proofFor returns the proof that a daemon with the given admin token gives
// for the challenge of a ping, under the host of the request.
func proofFor(token string, r *http.Request) string {
	key, err := proof.ServerKey(token)
	if err != nil {
		panic(err)
	}
	text, _ := key.Prove(r.URL.Query().Get(apitypes.PingChallengeParameter), r.Host)
	return text
}

// answerPing answers the ping route as the daemon of the fixture token
// does, with the proof. It reports whether the request was a ping.
func answerPing(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/v1/ping" {
		return false
	}
	writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: proofFor(fixtureToken, r)})
	return true
}

func writePing(w http.ResponseWriter, ping apitypes.Ping) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(ping)
}

// wantNoToken checks that the request holds the fixture token nowhere, or
// only in the Authorization header.
func wantNoToken(t *testing.T, req seen, inAuthorization bool) {
	t.Helper()
	if strings.Contains(req.path+"?"+req.query+req.body, fixtureToken) {
		t.Errorf("%s %s carries the token in its address or its body", req.method, req.path)
	}
	for name, values := range req.header {
		holds := strings.Contains(strings.Join(values, "\n"), fixtureToken)
		switch {
		case name == "Authorization" && inAuthorization:
			if len(values) != 1 || values[0] != "Bearer "+fixtureToken {
				t.Errorf("%s %s: Authorization is not the bearer token", req.method, req.path)
			}
		case holds:
			t.Errorf("%s %s carries the token in the header %s", req.method, req.path, name)
		}
	}
	if inAuthorization && req.header.Get("Authorization") == "" {
		t.Errorf("%s %s carries no token", req.method, req.path)
	}
	if !inAuthorization && req.header.Get("Authorization") != "" {
		t.Errorf("%s %s carries an Authorization header", req.method, req.path)
	}
}

// wantProofFirst checks the rule of the client on every connection that the
// stub saw: the first request is a ping with a challenge and without a
// token, and no connection gets the same challenge as another one.
func wantProofFirst(t *testing.T, requests []seen) {
	t.Helper()
	first := map[int64]bool{}
	challenges := map[string]bool{}
	for _, req := range requests {
		if req.proto != "HTTP/1.1" {
			t.Errorf("%s %s came with %s, want HTTP/1.1", req.method, req.path, req.proto)
		}
		if first[req.conn] {
			continue
		}
		first[req.conn] = true
		if !req.isPing() {
			t.Errorf("the first request of a connection is %s %s, want a ping with a challenge", req.method, req.path)
			continue
		}
		wantNoToken(t, req, false)
		query, err := url.ParseQuery(req.query)
		if err != nil {
			t.Fatal(err)
		}
		challenge := query.Get("challenge")
		if !proof.ValidChallenge(challenge) || len(query) != 1 {
			t.Errorf("the ping has the query %q, want one challenge of 32 bytes", req.query)
		}
		if challenges[challenge] {
			t.Error("two connections got the same challenge")
		}
		challenges[challenge] = true
	}
}

// wantNotRunning checks that the error says that no daemon runs, and that
// its text holds no token.
func wantNotRunning(t *testing.T, call string, err error) {
	t.Helper()
	if !errors.Is(err, client.ErrNotRunning) {
		t.Errorf("%s: error = %v, want ErrNotRunning", call, err)
	}
	if errors.Is(err, client.ErrNoAnswer) {
		t.Errorf("%s: error = %v, which also reads as a daemon that is slow", call, err)
	}
	if err != nil && strings.Contains(err.Error(), fixtureToken) {
		t.Errorf("%s: the error text holds the token", call)
	}
}

// wantNoAnswer checks that the error says that a program did not answer in
// time, that it does not say that no daemon runs, and that its text holds no
// token.
func wantNoAnswer(t *testing.T, call string, err error) {
	t.Helper()
	if !errors.Is(err, client.ErrNoAnswer) {
		t.Errorf("%s: error = %v, want ErrNoAnswer", call, err)
	}
	if errors.Is(err, client.ErrNotRunning) {
		t.Errorf("%s: error = %v, which reads as a daemon that does not run", call, err)
	}
	if err != nil && strings.Contains(err.Error(), fixtureToken) {
		t.Errorf("%s: the error text holds the token", call)
	}
}

func TestPing(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	if err := c.Ping(testContext(t)); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

// Ping asks for the proof and sends no token.
func TestPingSendsNoToken(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) { answerPing(w, r) })
	c := newClient(t, stubLayout(t, program.addr))
	for range 2 {
		if err := c.Ping(testContext(t)); err != nil {
			t.Fatalf("Ping: %v", err)
		}
	}
	requests := program.seen()
	// The connection gives its proof once. Each call is one more ping.
	if len(requests) != 3 || program.pings() != 1 {
		t.Errorf("the daemon got %d requests with %d proofs, want 3 requests with 1 proof", len(requests), program.pings())
	}
	for _, req := range requests {
		if req.path != "/api/v1/ping" {
			t.Errorf("the daemon got %s %s, want only pings", req.method, req.path)
		}
		wantNoToken(t, req, false)
	}
	wantProofFirst(t, requests)
}

func TestMeta(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)

	meta, err := c.Meta(testContext(t))
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.Version != "1.2.3" || meta.Commit != "0123456789abcdef" {
		t.Errorf("version = %q, commit = %q, want the build of the daemon", meta.Version, meta.Commit)
	}
	if meta.ControlPort != d.port || meta.GatewayPort != 7775 {
		t.Errorf("ports = %d and %d, want %d and 7775", meta.ControlPort, meta.GatewayPort, d.port)
	}
	if meta.Home != d.layout.Home {
		t.Errorf("home = %q, want %q", meta.Home, d.layout.Home)
	}
	if want := []string{"daemon", "events"}; !slices.Equal(meta.Features, want) {
		t.Errorf("features = %v, want %v", meta.Features, want)
	}
}

// workbench stands in for the page of the workbench in a browser: it sends
// what the page sends, with the headers that a browser adds.
type workbench struct {
	t      *testing.T
	ctx    context.Context
	origin string
}

// send sends one request of the page. A session token that is not empty goes
// in the Authorization header.
func (wb workbench) send(method, path, body, sessionToken string) (status int, answer string) {
	wb.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(wb.ctx, method, wb.origin+path, reader)
	if err != nil {
		wb.t.Fatal(err)
	}
	req.Header.Set("Origin", wb.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if sessionToken != "" {
		req.Header.Set("Authorization", "Bearer "+sessionToken)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		wb.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	if cookies := resp.Header.Values("Set-Cookie"); len(cookies) != 0 {
		wb.t.Errorf("%s %s sets a cookie: %q", method, path, cookies)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		wb.t.Fatalf("%s %s: read the answer: %v", method, path, err)
	}
	return resp.StatusCode, string(data)
}

// credential makes the credential of a session token for the run that the
// daemon names in its ping. The page does the same: it asks the ping route
// for the run with a challenge of its own, and signs the run with the key of
// its session.
func (wb workbench) credential(sessionToken string) string {
	wb.t.Helper()
	challenge, err := proof.NewChallenge(rand.Reader)
	if err != nil {
		wb.t.Fatal(err)
	}
	digest := proof.SessionDigest(sessionToken)
	query := url.Values{"challenge": {challenge}, "session": {proof.SessionID(digest)}}
	status, answer := wb.send(http.MethodGet, "/api/v1/ping?"+query.Encode(), "", "")
	if status != http.StatusOK {
		wb.t.Fatalf("the ping answers %d", status)
	}
	var ping apitypes.Ping
	if err := json.Unmarshal([]byte(answer), &ping); err != nil {
		wb.t.Fatalf("read the ping: %v", err)
	}
	host := strings.TrimPrefix(strings.TrimPrefix(wb.origin, "http://"), "https://")
	credential, ok := proof.SessionCredential(sessionToken, ping.Run, host)
	if !ok {
		wb.t.Fatal("the ping gives no run challenge")
	}
	return credential
}

// signIn trades a login code for a session token, as the page does with the
// code of its address.
func (wb workbench) signIn(code string) (status int, sessionToken string) {
	wb.t.Helper()
	body, err := json.Marshal(apitypes.SessionRequest{Code: code})
	if err != nil {
		wb.t.Fatal(err)
	}
	status, answer := wb.send(http.MethodPost, "/api/v1/auth/session", string(body), "")
	if status != http.StatusOK {
		return status, ""
	}
	var session apitypes.SessionResponse
	if err := json.Unmarshal([]byte(answer), &session); err != nil {
		wb.t.Fatalf("read the session answer: %v", err)
	}
	return status, session.Token
}

// The login address of a nonce signs a workbench in, once. The address
// holds the code in its fragment, which a browser sends to no server.
func TestNonceSignsAWorkbenchIn(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	ctx := testContext(t)

	nonce, err := c.Nonce(ctx)
	if err != nil {
		t.Fatalf("Nonce: %v", err)
	}
	if want := d.url + "/#code=" + nonce.Nonce; nonce.LoginURL != want {
		t.Errorf("login address = %q, want %q", nonce.LoginURL, want)
	}
	if left := time.Until(nonce.ExpiresAt); left <= 0 || left > 60*time.Second {
		t.Errorf("the nonce expires in %v, want at most 60s from now", left)
	}
	address, err := url.Parse(nonce.LoginURL)
	if err != nil {
		t.Fatalf("the login address is not an address: %v", err)
	}
	if address.RawQuery != "" || address.Path != "/" || strings.Contains(address.Path, nonce.Nonce) {
		t.Errorf("the login address %q holds the code outside of its fragment", nonce.LoginURL)
	}
	fragment, err := url.ParseQuery(address.Fragment)
	if err != nil || fragment.Get(apitypes.LoginCodeParameter) != nonce.Nonce {
		t.Fatalf("the fragment %q does not hold the code", address.Fragment)
	}

	// The page reads the code from the fragment and trades it for a session.
	page := workbench{t: t, ctx: ctx, origin: address.Scheme + "://" + address.Host}
	status, sessionToken := page.signIn(fragment.Get(apitypes.LoginCodeParameter))
	if status != http.StatusOK || sessionToken == "" {
		t.Fatalf("the trade of the code answers %d, want 200 with a session token", status)
	}
	if sessionToken == d.token || sessionToken == nonce.Nonce {
		t.Error("the session token is the admin token or the login code")
	}
	if status, _ := page.send(http.MethodGet, "/api/v1/meta", "", page.credential(sessionToken)); status != http.StatusOK {
		t.Errorf("the signed-in workbench gets %d from the API, want 200", status)
	}
	// Somebody who reads the address in the history of the browser cannot
	// use the code a second time.
	if status, token := page.signIn(nonce.Nonce); status != http.StatusUnauthorized || token != "" {
		t.Errorf("the second trade of the code answers %d, want 401", status)
	}
	if status, _ := page.send(http.MethodGet, "/api/v1/meta", "", ""); status != http.StatusUnauthorized {
		t.Errorf("a workbench without a session gets %d from the API, want 401", status)
	}
	// The log of the daemon holds neither the code nor the tokens.
	for name, secret := range map[string]string{"the login code": nonce.Nonce, "the session token": sessionToken, "the admin token": d.token} {
		if strings.Contains(d.logs.String(), secret) {
			t.Errorf("the log of the daemon holds %s", name)
		}
	}
}

func TestEndSessions(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	ctx := testContext(t)
	page := workbench{t: t, ctx: ctx, origin: d.url}

	var tokens []string
	for range 2 {
		nonce, err := c.Nonce(ctx)
		if err != nil {
			t.Fatalf("Nonce: %v", err)
		}
		status, sessionToken := page.signIn(nonce.Nonce)
		if status != http.StatusOK {
			t.Fatalf("the trade of the code answers %d, want 200", status)
		}
		tokens = append(tokens, sessionToken)
	}

	if err := c.EndSessions(ctx); err != nil {
		t.Fatalf("EndSessions: %v", err)
	}
	for _, sessionToken := range tokens {
		if status, _ := page.send(http.MethodGet, "/api/v1/meta", "", sessionToken); status != http.StatusUnauthorized {
			t.Errorf("a session that ended gets %d from the API, want 401", status)
		}
	}
	// The admin token still works, and a workbench can sign in again.
	nonce, err := c.Nonce(ctx)
	if err != nil {
		t.Fatalf("Nonce after EndSessions: %v", err)
	}
	if status, _ := page.signIn(nonce.Nonce); status != http.StatusOK {
		t.Errorf("a sign-in after EndSessions answers %d, want 200", status)
	}
}

func TestStopDaemon(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	if _, err := c.StopDaemon(testContext(t), 0, false); err != nil {
		t.Fatalf("StopDaemon: %v", err)
	}
	if got := d.stops.Stops(); got != 1 {
		t.Errorf("the daemon was asked to stop %d times, want 1", got)
	}
}

// TestStopDaemonSendsTheWaitAndDecodesTheAnswer checks the body of a stop
// request: a wait is sent in whole seconds, an explicit 0 is sent for "now",
// and the answer of the daemon is decoded.
func TestStopDaemonSendsTheWaitAndDecodesTheAnswer(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	d.stops.setInFlight(2)
	answer, err := c.StopDaemon(testContext(t), 90*time.Second+time.Millisecond, true)
	if err != nil {
		t.Fatalf("StopDaemon with a wait: %v", err)
	}
	if want := (apitypes.DaemonStopAnswer{InFlight: 2, WaitSeconds: 91}); answer != want {
		t.Errorf("answer = %+v, want %+v", answer, want)
	}
	if _, err := c.StopDaemon(testContext(t), 0, false); err != nil {
		t.Fatalf("StopDaemon for now: %v", err)
	}
	d.stops.mu.Lock()
	defer d.stops.mu.Unlock()
	if !slices.Equal(d.stops.waits[:1], []time.Duration{91 * time.Second}) || !slices.Equal(d.stops.waits[1:], []time.Duration{0}) {
		t.Errorf("waits = %v, want [91s 0s] (the wait rounded up, then an explicit 0)", d.stops.waits)
	}
	if !slices.Equal(d.stops.engines, []bool{true, false}) {
		t.Errorf("engines = %v, want [true false]", d.stops.engines)
	}
}

func TestErrorAnswerIsAClientError(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantCode   string
		wantDetail string
	}{
		{"no such route", http.MethodGet, "/api/v1/nothing", http.StatusNotFound, apitypes.CodeNotFound, ""},
		{"the wrong method", http.MethodDelete, "/api/v1/meta", http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed, ""},
		{"a wrong value in the query", http.MethodGet, "/api/v1/events?topics=Wrong", http.StatusBadRequest, apitypes.CodeInvalidRequest, "topic"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := c.Do(testContext(t), tt.method, tt.path, nil, nil)
			var apiErr *client.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %v, want a *client.Error", err)
			}
			if apiErr.Status != tt.wantStatus || apiErr.Code != tt.wantCode {
				t.Errorf("error = %d %s, want %d %s", apiErr.Status, apiErr.Code, tt.wantStatus, tt.wantCode)
			}
			if apiErr.Message == "" {
				t.Error("the error has no message")
			}
			if tt.wantDetail != "" && apiErr.Detail[tt.wantDetail] == nil {
				t.Errorf("detail = %v, want the value %s", apiErr.Detail, tt.wantDetail)
			}
			text := err.Error()
			for _, want := range []string{fmt.Sprint(tt.wantStatus), tt.wantCode, apiErr.Message} {
				if !strings.Contains(text, want) {
					t.Errorf("error text = %q, want it to hold %q", text, want)
				}
			}
			if errors.Is(err, client.ErrNotRunning) {
				t.Error("an error answer of the daemon reads as a daemon that does not run")
			}
		})
	}
}

// A daemon of another home, or of another user, has another token file. It
// answers the ping as Spork and gives a proof. Its proof does not pass, so
// it never sees the token of this home.
func TestServerWithAnotherTokenFileGetsNoToken(t *testing.T) {
	d := startDaemon(t)
	mine := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if err := os.WriteFile(d.layout.AdminTokenFile(), []byte(mine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, d.layout)
	ctx := testContext(t)

	_, metaErr := c.Meta(ctx)
	for call, err := range map[string]error{"Meta": metaErr, "StopDaemon": stopError(c.StopDaemon(ctx, 0, false)), "Ping": c.Ping(ctx)} {
		if !errors.Is(err, client.ErrNotRunning) || !errors.Is(err, client.ErrOtherProgram) {
			t.Fatalf("%s: error = %v, want ErrNotRunning and ErrOtherProgram", call, err)
		}
		if want := "the Spork daemon is not running: another program answers at " + d.addr; !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %q, want it to say %q", call, err, want)
		}
		for _, token := range []string{mine, d.token} {
			if strings.Contains(err.Error(), token) {
				t.Errorf("%s: the error text holds a token", call)
			}
		}
	}
	if got := d.stops.Stops(); got != 0 {
		t.Errorf("the daemon was asked to stop %d times, want 0", got)
	}
	// The daemon saw three pings and nothing else. Its log never holds a
	// header, so the token of this home must not be anywhere in it.
	log := d.logs.String()
	if got := strings.Count(log, "msg=request"); got != 3 || strings.Count(log, "path=/api/v1/ping status=200") != 3 {
		t.Errorf("the daemon got %d requests, want three pings: %s", got, log)
	}
	if strings.Contains(log, mine) {
		t.Error("the log of the daemon holds the token of the client")
	}
}

func TestNewWithoutARunFile(t *testing.T) {
	c, err := client.New(newLayout(t))
	if c != nil || !errors.Is(err, client.ErrNotRunning) {
		t.Fatalf("New = %v, %v; want no client and ErrNotRunning", c, err)
	}
	if errors.Is(err, client.ErrOtherProgram) {
		t.Errorf("New without a run file: %v matches ErrOtherProgram", err)
	}
}

// ErrOtherProgram is a case of ErrNotRunning, and not the other way round.
func TestErrOtherProgramIsACaseOfErrNotRunning(t *testing.T) {
	if !errors.Is(client.ErrOtherProgram, client.ErrNotRunning) {
		t.Error("ErrOtherProgram does not match ErrNotRunning")
	}
	if errors.Is(client.ErrNotRunning, client.ErrOtherProgram) || errors.Is(client.ErrNoAnswer, client.ErrOtherProgram) {
		t.Error("ErrNotRunning or ErrNoAnswer matches ErrOtherProgram")
	}
	if client.ErrOtherProgram.Error() != client.ErrNotRunning.Error() {
		t.Errorf("text = %q, want the text of ErrNotRunning", client.ErrOtherProgram)
	}
}

// The run file tells the client where to send the admin token. An address
// on another machine must never get it.
func TestNewRefusesAControlAddressThatIsNotLoopback(t *testing.T) {
	refused := map[string]string{
		"an address of the local network":      "192.168.1.20:7776",
		"an address on the internet":           "203.0.113.5:7776",
		"a host name":                          "attacker.example:7776",
		"localhost by name":                    "localhost:7776",
		"the wildcard address":                 "0.0.0.0:7776",
		"the IPv6 wildcard address":            "[::]:7776",
		"a loopback address without a port":    "127.0.0.1",
		"a loopback address with port zero":    "127.0.0.1:0",
		"a loopback address with a path":       "127.0.0.1:7776/elsewhere",
		"a loopback address as user name":      "127.0.0.1:7776@attacker.example:80",
		"a URL":                                "http://127.0.0.1:7776",
		"no address":                           "",
		"an address with a zone":               "[fe80::1%eth0]:7776",
		"a loopback name in front of a domain": "127.0.0.1.attacker.example:7776",
	}
	for name, addr := range refused {
		t.Run(name, func(t *testing.T) {
			c, err := client.New(stubLayout(t, addr))
			if err == nil || c != nil {
				t.Fatalf("New made a client for the control address %q", addr)
			}
			if !strings.Contains(err.Error(), "loopback") {
				t.Errorf("error = %q, want it to name the rule", err)
			}
			if errors.Is(err, client.ErrNotRunning) {
				t.Errorf("error = %v, which reads as a daemon that does not run", err)
			}
		})
	}

	for _, addr := range []string{"127.0.0.1:7776", "[::1]:7776", "127.0.0.2:1"} {
		if _, err := client.New(stubLayout(t, addr)); err != nil {
			t.Errorf("New refused the loopback address %s: %v", addr, err)
		}
	}
}

func TestNewNeedsATokenFileWithAToken(t *testing.T) {
	t.Run("no token file", func(t *testing.T) {
		layout := stubLayout(t, "127.0.0.1:7776")
		if err := os.Remove(layout.AdminTokenFile()); err != nil {
			t.Fatal(err)
		}
		_, err := client.New(layout)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("error = %v, want one that is fs.ErrNotExist", err)
		}
	})

	contents := map[string]string{
		"an empty file":                      "",
		"only white space":                   "\n \n",
		"two words":                          "FILEMARK FILEMARK",
		"two lines":                          "FILEMARK\nFILEMARK\n",
		"a control character":                "FILE\x00MARK",
		"a line break in the middle":         "FILEMARK\r\nAuthorization: FILEMARK",
		"a character that no header carries": "FILEMARKé",
		"a very large file":                  strings.Repeat("FILEMARK", 1000),
	}
	for name, content := range contents {
		t.Run(name, func(t *testing.T) {
			layout := stubLayout(t, "127.0.0.1:7776")
			if err := os.WriteFile(layout.AdminTokenFile(), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := client.New(layout)
			if err == nil {
				t.Fatal("New made a client without a token")
			}
			if !strings.Contains(err.Error(), "admin token file") {
				t.Errorf("error = %q, want it to name the admin token file", err)
			}
			if strings.Contains(err.Error(), "FILEMARK") {
				t.Errorf("error = %q, which quotes the token file", err)
			}
		})
	}
}

// A run file can outlive its daemon. Nothing listens at its address then.
// The system refuses the connection at once, so the client does not wait
// for its own limit, and the error says that no daemon runs.
func TestNothingListensAtTheAddress(t *testing.T) {
	// Take a port from the system and give it back, so nothing listens
	// there.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()

	c := newClient(t, stubLayout(t, addr))
	ctx := testContext(t)
	_, metaErr := c.Meta(ctx)
	for call, err := range map[string]error{"Meta": metaErr, "StopDaemon": stopError(c.StopDaemon(ctx, 0, false)), "Ping": c.Ping(ctx)} {
		wantNotRunning(t, call, err)
		if err != nil && !strings.Contains(err.Error(), "nothing listens at "+addr) {
			t.Errorf("%s: error = %q, want it to say that nothing listens at %s", call, err, addr)
		}
	}
}

// A port without a listener refuses a connection at once. So a connection
// that does not open within the limit of the client has a listener, which
// can be a daemon that is too busy to take it. The error is ErrNoAnswer and
// not ErrNotRunning: the command line must not offer to start a second
// daemon.
func TestConnectionThatDoesNotOpenInTimeIsNoAnswer(t *testing.T) {
	if client.ConnectTimeout != 500*time.Millisecond {
		t.Errorf("the wait for a connection is %v, want 500ms", client.ConnectTimeout)
	}
	if client.ProofTimeout != 2*time.Second {
		t.Errorf("the wait for the proof is %v, want 2s", client.ProofTimeout)
	}

	// The limit is the limit of the dialer. With a limit that is over before
	// the connection starts, no connection opens in time.
	d := startDaemon(t)
	c := newClient(t, d.layout)
	c.SetTimeouts(-time.Second, client.ProofTimeout)
	ctx := testContext(t)
	_, metaErr := c.Meta(ctx)
	for call, err := range map[string]error{"Meta": metaErr, "StopDaemon": stopError(c.StopDaemon(ctx, 0, false)), "Ping": c.Ping(ctx)} {
		wantNoAnswer(t, call, err)
		if want := "no connection to " + d.addr + " opened within"; err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %q, want it to say %q", call, err, want)
		}
	}
	if got := d.stops.Stops(); got != 0 {
		t.Errorf("the daemon was asked to stop %d times, want 0", got)
	}
}

// A run file can outlive its daemon, and another program can then listen
// on the port. That program must not get the admin token, also when it
// says that it is Spork.
func TestTokenDoesNotGoToAProgramThatIsNotSpork(t *testing.T) {
	otherKey := func(r *http.Request) string { return proofFor("the-admin-token-of-another-home", r) }
	programs := map[string]http.HandlerFunc{
		"a web server that has a page for every path": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!doctype html><title>Another app</title>")
		},
		"a server that knows no such path": http.NotFound,
		"the JSON API of another program": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"app":"another-app","status":"ok"}`)
		},
		"a JSON API that answers with a list": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `["spork"]`)
		},
		"a server that asks for a password": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", `Basic realm="another app"`)
			http.Error(w, "sign in first", http.StatusUnauthorized)
		},
		"a server that asks for a bearer token": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, `{"error":{"code":"unauthorized","message":"send the admin token","detail":{}}}`, http.StatusUnauthorized)
		},
		"a server that sends every request elsewhere": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/elsewhere", http.StatusFound)
		},
		"a server that answers nothing": func(w http.ResponseWriter, r *http.Request) {},
		"a server that answers with a very large body": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"app":"spork","proof":"`+strings.Repeat("A", 1<<20)+`"}`)
		},
		"a server that answers with very large headers": func(w http.ResponseWriter, r *http.Request) {
			for i := range 64 {
				w.Header().Set(fmt.Sprintf("X-Padding-%d", i), strings.Repeat("A", 4096))
			}
			writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: proofFor(fixtureToken, r)})
		},

		// The programs below say that they are Spork.
		"a fake Spork that gives no proof": func(w http.ResponseWriter, r *http.Request) {
			writePing(w, apitypes.Ping{App: apitypes.AppName})
		},
		"a fake Spork with a made-up proof": func(w http.ResponseWriter, r *http.Request) {
			writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))})
		},
		"a fake Spork that sends the challenge back": func(w http.ResponseWriter, r *http.Request) {
			writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: r.URL.Query().Get("challenge")})
		},
		"a fake Spork with a proof that is not text": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"app":"spork","proof":true}`)
		},
		"a daemon with the admin token of another home": func(w http.ResponseWriter, r *http.Request) {
			writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: otherKey(r)})
		},
		"a daemon of another home that shuts down": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			writePing(w, apitypes.Ping{App: apitypes.AppName, Proof: otherKey(r)})
		},
		"a program that gives the right proof under another name": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"app": "another-app", "proof": proofFor(fixtureToken, r)})
		},
		"a program that gives the right proof with an error status": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(apitypes.Ping{App: apitypes.AppName, Proof: proofFor(fixtureToken, r)})
		},
	}
	for name, program := range programs {
		t.Run(name, func(t *testing.T) {
			other := startStub(t, program)
			c := newClient(t, stubLayout(t, other.addr))
			ctx := testContext(t)

			_, metaErr := c.Meta(ctx)
			_, nonceErr := c.Nonce(ctx)
			calls := map[string]error{
				"Meta":        metaErr,
				"Nonce":       nonceErr,
				"StopDaemon":  stopError(c.StopDaemon(ctx, 0, false)),
				"EndSessions": c.EndSessions(ctx),
				"Ping":        c.Ping(ctx),
				"Do":          c.Do(ctx, http.MethodPost, "/api/v1/test/things?x=1", map[string]string{"name": "ask"}, nil),
			}
			for call, err := range calls {
				wantNotRunning(t, call, err)
				if want := "another program answers at " + other.addr; err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("%s: error = %q, want it to say %q", call, err, want)
				}
			}

			// The token never reaches the program: no request carries an
			// Authorization header.
			if got := other.withToken(); got != 0 {
				t.Errorf("%d requests carried the token, want 0", got)
			}
			requests := other.seen()
			if len(requests) != len(calls) {
				t.Errorf("the program got %d requests, want one ping for each call", len(requests))
			}
			for _, req := range requests {
				if !req.isPing() {
					t.Errorf("the program got %s %s?%s, want only pings with a challenge", req.method, req.path, req.query)
				}
				if req.body != "" {
					t.Errorf("the program got the body %q", req.body)
				}
				wantNoToken(t, req, false)
			}
			wantProofFirst(t, requests)
		})
	}
}

// rawProgram is a program on a port that does not speak HTTP. It keeps
// every byte that it gets.
type rawProgram struct {
	addr string

	mu       sync.Mutex
	received bytes.Buffer
	// conns is the number of connections that the program took, and closed
	// is the number of them that the client has closed since.
	conns  int
	closed int
}

// startRawProgram accepts connections on a port that the system chooses and
// runs talk for each one. The bytes that the client sends are kept until the
// client closes the connection.
func startRawProgram(t *testing.T, talk func(conn net.Conn)) *rawProgram {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &rawProgram{addr: listener.Addr().String()}
	var wg sync.WaitGroup
	t.Cleanup(func() {
		listener.Close()
		wg.Wait()
	})
	wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			p.conns++
			p.mu.Unlock()
			wg.Go(func() {
				defer conn.Close()
				talk(conn)
				// Keep what the client sends until it closes the connection,
				// or for a time that no test needs.
				_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					p.mu.Lock()
					p.received.Write(buf[:n])
					if err != nil {
						p.closed++
					}
					p.mu.Unlock()
					if err != nil {
						return
					}
				}
			})
		}
	})
	return p
}

// got waits until the client has closed the given number of connections,
// and returns every byte that the program received and the number of
// connections that it took.
func (p *rawProgram) got(t *testing.T, want int) (received string, conns int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		p.mu.Lock()
		received, conns, closed := p.received.String(), p.conns, p.closed
		p.mu.Unlock()
		if closed >= want {
			return received, conns
		}
		if time.Now().After(deadline) {
			t.Fatalf("the client closed %d of %d connections, want %d closed", closed, conns, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A program that is no web server at all gets no token either.
//
// A program that answers something else is not the daemon: the error is
// ErrNotRunning. A program that does not answer in time can be a daemon on
// a machine that is very busy: the error is ErrNoAnswer.
func TestTokenDoesNotGoToAProgramThatDoesNotSpeakHTTP(t *testing.T) {
	// A program that never answers costs the whole wait for the proof. A
	// short wait keeps those cases short. The other programs answer at once,
	// and they keep the real wait.
	const shortWait = 200 * time.Millisecond
	programs := map[string]struct {
		talk func(conn net.Conn)
		wait time.Duration
		// want checks the kind of the error: wantNoAnswer or wantNotRunning.
		want     func(t *testing.T, call string, err error)
		wantText string
	}{
		"a program that stays silent": {
			func(net.Conn) {},
			shortWait,
			wantNoAnswer,
			"gave no proof within 200ms",
		},
		"a program that sends its own greeting": {
			func(conn net.Conn) { _, _ = io.WriteString(conn, "220 another.example ESMTP ready\r\n") },
			client.ProofTimeout,
			wantNotRunning,
			"another program answers at",
		},
		"a program that sends bytes without end": {
			func(conn net.Conn) {
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				chunk := bytes.Repeat([]byte{0xff}, 4096)
				for range 64 {
					if _, err := conn.Write(chunk); err != nil {
						return
					}
				}
			},
			client.ProofTimeout,
			wantNotRunning,
			"another program answers at",
		},
		"a program that answers half of a ping": {
			func(conn net.Conn) {
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 400\r\n\r\n{\"app\":\"spork\"")
			},
			shortWait,
			wantNoAnswer,
			"gave no proof within 200ms",
		},
	}
	for name, program := range programs {
		t.Run(name, func(t *testing.T) {
			other := startRawProgram(t, program.talk)
			c := newClient(t, stubLayout(t, other.addr))
			c.SetTimeouts(client.ConnectTimeout, program.wait)
			ctx := testContext(t)

			_, metaErr := c.Meta(ctx)
			for call, err := range map[string]error{"Meta": metaErr, "StopDaemon": stopError(c.StopDaemon(ctx, 0, false)), "Ping": c.Ping(ctx)} {
				program.want(t, call, err)
				if other := strings.Contains(program.wantText, "another program"); errors.Is(err, client.ErrOtherProgram) != other {
					t.Errorf("%s: errors.Is(%v, ErrOtherProgram) = %v, want %v", call, err, !other, other)
				}
				if err != nil && !strings.Contains(err.Error(), program.wantText) {
					t.Errorf("%s: error = %q, want it to say %q", call, err, program.wantText)
				}
			}
			// A connection that gave no proof is closed and never used
			// again: each call opened its own.
			received, conns := other.got(t, 3)
			if conns != 3 {
				t.Errorf("the program got %d connections, want one for each call", conns)
			}
			if strings.Contains(received, "Authorization") || strings.Contains(received, fixtureToken) {
				t.Errorf("the program got the token: %q", received)
			}
		})
	}
}

// A program that closes every connection at once gets nothing at all.
func TestProgramThatClosesEveryConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	c := newClient(t, stubLayout(t, listener.Addr().String()))
	_, err = c.Meta(testContext(t))
	wantNotRunning(t, "Meta", err)
}

// Relay: the daemon of this home listens on another port now, and a program
// that took the port of the stale run file passes the challenge of the
// client on to it. The daemon signs the address that it answers under, which
// is its own. So its proof does not pass for the address that the client
// talks to, and the program gets no token.
func TestProofRelayedFromTheDaemonOnAnotherPortFails(t *testing.T) {
	d := startDaemon(t)
	relays := map[string]func(r *http.Request, to *http.Request){
		// The daemon signs its own address.
		"with the address of the daemon as the host": func(*http.Request, *http.Request) {},
		// The daemon refuses a host that is not its own.
		"with the host of the client": func(r *http.Request, to *http.Request) { to.Host = r.Host },
	}
	for name, change := range relays {
		t.Run(name, func(t *testing.T) {
			var relayed atomic.Int64
			relay := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				to, err := http.NewRequestWithContext(r.Context(), r.Method, d.url+r.URL.RequestURI(), nil)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				change(r, to)
				resp, err := http.DefaultTransport.RoundTrip(to)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				defer resp.Body.Close()
				relayed.Add(1)
				w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
				w.WriteHeader(resp.StatusCode)
				_, _ = io.Copy(w, resp.Body)
			})

			// The run file of the home still names the old port, where the
			// relay listens now.
			layout := d.layout
			writeRunFile(t, layout, relay.addr)
			t.Cleanup(func() { writeRunFile(t, layout, d.addr) })
			c := newClient(t, layout)
			ctx := testContext(t)

			_, metaErr := c.Meta(ctx)
			for call, err := range map[string]error{"Meta": metaErr, "StopDaemon": stopError(c.StopDaemon(ctx, 0, false)), "Ping": c.Ping(ctx)} {
				if !errors.Is(err, client.ErrNotRunning) {
					t.Fatalf("%s: error = %v, want ErrNotRunning", call, err)
				}
				if want := "another program answers at " + relay.addr; !strings.Contains(err.Error(), want) {
					t.Errorf("%s: error = %q, want it to say %q", call, err, want)
				}
			}
			if got := relayed.Load(); got != 3 {
				t.Errorf("the relay passed %d requests on, want the three pings", got)
			}
			for _, req := range relay.seen() {
				if !req.isPing() {
					t.Errorf("the relay got %s %s, want only pings", req.method, req.path)
				}
				if req.header.Get("Authorization") != "" || strings.Contains(fmt.Sprint(req), d.token) {
					t.Errorf("the relay got the admin token with %s %s", req.method, req.path)
				}
			}
			if got := d.stops.Stops(); got != 0 {
				t.Errorf("the daemon was asked to stop %d times, want 0", got)
			}
		})
	}

	// With the right run file the same home works: the proof of the daemon
	// passes for its own address.
	writeRunFile(t, d.layout, d.addr)
	if _, err := newClient(t, d.layout).Meta(testContext(t)); err != nil {
		t.Errorf("Meta with the address of the daemon: %v", err)
	}
}

// The proof belongs to a connection. A second call uses the connection that
// gave its proof, so it costs no second ping.
func TestSecondCallUsesTheProvedConnection(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	for range 2 {
		if _, err := c.Meta(ctx); err != nil {
			t.Fatalf("Meta: %v", err)
		}
	}
	if _, err := c.StopDaemon(ctx, 0, false); err != nil {
		t.Fatalf("StopDaemon: %v", err)
	}

	requests := program.seen()
	if got := program.pings(); got != 1 {
		t.Errorf("the daemon got %d pings for three calls, want 1", got)
	}
	if len(requests) != 4 {
		t.Fatalf("the daemon got %d requests, want one ping and three calls", len(requests))
	}
	for _, req := range requests {
		if req.conn != requests[0].conn {
			t.Errorf("%s %s came over another connection than the ping", req.method, req.path)
		}
	}
	wantNoToken(t, requests[0], false)
	for _, req := range requests[1:] {
		wantNoToken(t, req, true)
	}
	wantProofFirst(t, requests)
}

// A connection that the daemon closed is gone, and its proof with it. The
// next call opens a new connection, which gives its proof before it carries
// the token.
func TestCallAfterTheServerClosedTheConnectionProvesAgain(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	for round := 1; round <= 3; round++ {
		if _, err := c.Meta(ctx); err != nil {
			t.Fatalf("Meta in round %d: %v", round, err)
		}
		if got := program.pings(); got != round {
			t.Fatalf("the daemon got %d pings after %d rounds, want one for each connection", got, round)
		}
		program.server.CloseClientConnections()
	}

	requests := program.seen()
	if len(requests) != 6 {
		t.Fatalf("the daemon got %d requests, want a ping and a call for each of the three connections", len(requests))
	}
	conns := map[int64]bool{}
	for i := 0; i < len(requests); i += 2 {
		ping, call := requests[i], requests[i+1]
		if !ping.isPing() || call.path != "/api/v1/meta" || ping.conn != call.conn {
			t.Errorf("connection %d carried %s %s and %s %s, want a ping and then the call", i/2+1, ping.method, ping.path, call.method, call.path)
		}
		wantNoToken(t, call, true)
		conns[ping.conn] = true
	}
	if len(conns) != 3 {
		t.Errorf("the requests came over %d connections, want 3", len(conns))
	}
	wantProofFirst(t, requests)
}

// The daemon stops, and another program takes its port while a client still
// runs. The connection of the client breaks, and the new connection goes to
// the other program. That program cannot give the proof, so it gets no
// token.
func TestProgramThatTakesThePortLaterGetsNoToken(t *testing.T) {
	var taken atomic.Bool
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if taken.Load() {
			// The other program says that it is Spork.
			writePing(w, apitypes.Ping{App: apitypes.AppName})
			return
		}
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta: %v", err)
	}
	before := len(program.seen())
	taken.Store(true)
	program.server.CloseClientConnections()

	_, metaErr := c.Meta(ctx)
	for call, err := range map[string]error{"Meta": metaErr, "Ping": c.Ping(ctx)} {
		wantNotRunning(t, call, err)
		if err != nil && !strings.Contains(err.Error(), "another program answers at "+program.addr) {
			t.Errorf("%s: error = %q, want it to say that another program answers", call, err)
		}
	}
	later := program.seen()[before:]
	if len(later) == 0 {
		t.Fatal("the other program got no request")
	}
	for _, req := range later {
		if !req.isPing() {
			t.Errorf("the other program got %s %s, want only pings", req.method, req.path)
		}
		wantNoToken(t, req, false)
	}
}

// A daemon that shuts down closes each connection after its answer. Its
// proof is right, and a request on that connection would fail. So the call
// ends before the token is sent.
func TestDaemonThatShutsDownIsNotRunning(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		answerPing(w, r)
	})
	c := newClient(t, stubLayout(t, program.addr))

	_, err := c.Meta(testContext(t))
	wantNotRunning(t, "Meta", err)
	if err != nil && !strings.Contains(err.Error(), "is shutting down") {
		t.Errorf("error = %q, want it to say that the daemon is shutting down", err)
	}
	if got := program.withToken(); got != 0 {
		t.Errorf("%d requests carried the token, want 0", got)
	}
}

// A daemon on a machine that pages hard can take longer than the client
// waits for the proof. That daemon runs. The caller must be able to tell it
// from a daemon that does not run: the tray would say "not running", and the
// command line would offer to start a second daemon.
func TestDaemonThatIsSlowToProveIsNotADaemonThatDoesNotRun(t *testing.T) {
	// The daemon holds its answers back until the test lets them go.
	release := make(chan struct{})
	arrived := make(chan struct{}, 8)
	var slow atomic.Bool
	slow.Store(true)
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if slow.Load() {
			arrived <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	// The daemon does not answer, so the call costs the whole wait for the
	// proof. A short wait keeps the test short.
	c.SetTimeouts(client.ConnectTimeout, 200*time.Millisecond)
	ctx := testContext(t)

	_, err := c.Meta(ctx)
	wantNoAnswer(t, "Meta", err)
	if want := "the program at " + program.addr + " gave no proof within 200ms"; err != nil && !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to say %q", err, want)
	}
	// The daemon gave no proof, so it got no token.
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the ping did not reach the daemon")
	}
	requests := program.seen()
	if len(requests) != 1 || !requests[0].isPing() || program.withToken() != 0 {
		t.Errorf("the daemon got %d requests, %d of them with the token; want one ping without it", len(requests), program.withToken())
	}

	// The daemon answers in time again, and the same client works: a caller
	// that tries again needs no new client.
	slow.Store(false)
	close(release)
	c.SetTimeouts(client.ConnectTimeout, client.ProofTimeout)
	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta after the daemon answers again: %v", err)
	}
	wantProofFirst(t, program.seen())
}

// brokenAfter is a daemon that answers its first call and then breaks the
// connection of the next one: it reads the whole request and closes the
// connection without an answer. It answers every later call.
func brokenAfter(t *testing.T) *stub {
	t.Helper()
	var calls atomic.Int64
	return startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		if calls.Add(1) == 2 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("take the connection: %v", err)
				return
			}
			conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
}

// A request that changes something must reach the daemon once. When the
// connection breaks after the bytes of a POST were written, the daemon may
// have acted on it. So the client does not send the POST again on a new
// connection: the call fails, and the caller decides.
func TestPostIsNotSentAgainAfterItsConnectionBroke(t *testing.T) {
	program := brokenAfter(t)
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	// The first call leaves a proved connection in the pool.
	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta: %v", err)
	}
	first := program.seen()
	if len(first) != 2 {
		t.Fatalf("the daemon got %d requests for the first call, want the ping and the call", len(first))
	}

	err := c.Do(ctx, http.MethodPost, "/api/v1/test/things", map[string]string{"name": "ask"}, nil)
	if err == nil {
		t.Fatal("the call returned no error although the daemon gave no answer")
	}
	if errors.Is(err, client.ErrNotRunning) || errors.Is(err, client.ErrNoAnswer) {
		t.Errorf("error = %v, which reads as a daemon that does not run or is slow; the daemon got the request", err)
	}
	if !strings.Contains(err.Error(), "POST /api/v1/test/things") {
		t.Errorf("error = %q, want it to name the call", err)
	}

	later := program.seen()[len(first):]
	if len(later) != 1 {
		t.Fatalf("the daemon got %d requests for the POST, want the POST once and nothing else", len(later))
	}
	post := later[0]
	if post.method != http.MethodPost || post.path != "/api/v1/test/things" || post.body != `{"name":"ask"}` {
		t.Errorf("the daemon got %s %s with the body %q, want the POST of the call", post.method, post.path, post.body)
	}
	if post.conn != first[0].conn {
		t.Error("the POST came over a new connection, want the connection of the pool")
	}

	// The client still works: the next call opens a new connection, which
	// gives its proof first.
	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta after the broken call: %v", err)
	}
	wantProofFirst(t, program.seen())
}

// The other half of the rule: a GET changes nothing, so the client sends it
// again on a new connection when the connection of the pool broke. This is
// also the proof that the daemon of the test above breaks a connection in a
// way that makes a client try again when it may.
func TestGetIsSentAgainAfterItsConnectionBroke(t *testing.T) {
	program := brokenAfter(t)
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	for range 2 {
		if _, err := c.Meta(ctx); err != nil {
			t.Fatalf("Meta: %v", err)
		}
	}
	requests := program.seen()
	gets, conns := 0, map[int64]bool{}
	for _, req := range requests {
		conns[req.conn] = true
		if req.path == "/api/v1/meta" {
			gets++
			wantNoToken(t, req, true)
		}
	}
	// The second call reached the daemon twice: over the connection that
	// broke, and over a new one.
	if gets != 3 || program.pings() != 2 || len(conns) != 2 {
		t.Errorf("the daemon got %d calls and %d pings over %d connections, want 3 calls and 2 pings over 2 connections", gets, program.pings(), len(conns))
	}
	wantProofFirst(t, requests)
}

// bystander is a program on a loopback port that no connection of a client
// must reach.
type bystander struct {
	addr string
	// taken gets the address of the other end of each connection that the
	// bystander takes.
	taken chan string
}

func startBystander(t *testing.T) *bystander {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	b := &bystander{addr: listener.Addr().String(), taken: make(chan string, 64)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			b.taken <- conn.RemoteAddr().String()
			conn.Close()
		}
	}()
	return b
}

// wantNoConnection checks that the bystander got no connection so far. The
// bystander takes its connections in the order in which they came. So when
// it has taken a connection of the test itself, it has taken every
// connection from before.
func (b *bystander) wantNoConnection(t *testing.T) {
	t.Helper()
	probe, err := net.Dial("tcp", b.addr)
	if err != nil {
		t.Fatalf("connect to the bystander of the test: %v", err)
	}
	own := probe.LocalAddr().String()
	probe.Close()
	for {
		select {
		case from := <-b.taken:
			if from == own {
				return
			}
			t.Errorf("the bystander got a connection from %s, want none from the client", from)
		case <-time.After(10 * time.Second):
			t.Fatal("the bystander did not take the connection of the test")
		}
	}
}

// The client talks to the daemon and to nothing in between. A proxy that
// the environment names gets no connection, so it cannot see the admin
// token.
//
// Two rules of the client keep the proxy out, and each one is enough: the
// transport asks for no proxy, and every connection goes to the address of
// the run file. So this test checks the first rule by itself as well. The
// test below checks the second rule.
func TestClientUsesNoProxyFromTheEnvironment(t *testing.T) {
	proxy := startBystander(t)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, "http://"+proxy.addr)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}

	d := startDaemon(t)
	c := newClient(t, d.layout)
	if c.HasProxy() {
		t.Error("the transport of the client asks for a proxy, want none")
	}
	ctx := testContext(t)
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if _, err := c.Nonce(ctx); err != nil {
		t.Fatalf("Nonce: %v", err)
	}
	c.Close()
	// The calls went straight to the daemon.
	if got := strings.Count(d.logs.String(), "msg=request"); got < 3 {
		t.Errorf("the daemon got %d requests, want the three calls", got)
	}
	proxy.wantNoConnection(t)
}

// The transport names an address for each connection that it asks for. The
// client does not use that address: every connection goes to the address of
// the run file and gives its proof there. So no setting of the transport,
// such as a proxy, can move a connection with the token to another program.
func TestEveryConnectionGoesToTheAddressOfTheRunFile(t *testing.T) {
	d := startDaemon(t)
	other := startBystander(t)
	c := newClient(t, d.layout)

	conn, err := c.Dial(testContext(t), "tcp", other.addr)
	if err != nil {
		t.Fatalf("open a connection: %v", err)
	}
	defer conn.Close()
	if got := conn.RemoteAddr().String(); got != d.addr {
		t.Errorf("the connection goes to %s, want the daemon at %s", got, d.addr)
	}
	other.wantNoConnection(t)
}

// A challenge that is not random is no challenge. Without random bytes the
// client sends nothing.
func TestNoRandomBytesNoRequest(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) { answerPing(w, r) })
	c := newClient(t, stubLayout(t, program.addr))
	c.SetRand(iotest.ErrReader(errors.New("no entropy")))

	_, err := c.Meta(testContext(t))
	if err == nil || !strings.Contains(err.Error(), "no entropy") {
		t.Errorf("error = %v, want the error of the random source", err)
	}
	if got := len(program.seen()); got != 0 {
		t.Errorf("the daemon got %d requests, want 0", got)
	}
}

func TestDoSendsJSONAndTheTokenInItsHeader(t *testing.T) {
	type question struct {
		Name string `json:"name"`
	}
	type answer struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"name":"reply","count":3}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	var out answer
	if err := c.Do(ctx, http.MethodPost, "/api/v1/test/things?mode=fast&n=2", question{Name: "ask"}, &out); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if out != (answer{Name: "reply", Count: 3}) {
		t.Errorf("answer = %+v, want the JSON of the answer", out)
	}
	// A call without a body and without an answer to read.
	if err := c.Do(ctx, http.MethodDelete, "/api/v1/test/things/7", nil, nil); err != nil {
		t.Fatalf("Do: %v", err)
	}

	requests := program.seen()
	if len(requests) != 3 {
		t.Fatalf("the daemon got %d requests, want one ping and two calls", len(requests))
	}

	// The connection gives its proof first, to a ping without the token.
	ping := requests[0]
	if !ping.isPing() {
		t.Errorf("the first request is %s %s, want the ping", ping.method, ping.path)
	}
	if ping.host != program.addr {
		t.Errorf("Host of the ping = %q, want the address of the run file %q", ping.host, program.addr)
	}
	wantNoToken(t, ping, false)

	post := requests[1]
	if post.method != http.MethodPost || post.path != "/api/v1/test/things" || post.query != "mode=fast&n=2" {
		t.Errorf("the request is %s %s?%s, want the method, the path and the query of the call", post.method, post.path, post.query)
	}
	if post.body != `{"name":"ask"}` {
		t.Errorf("body = %s, want the JSON of the input", post.body)
	}
	if got := post.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if post.host != program.addr {
		t.Errorf("Host = %q, want the address of the run file %q", post.host, program.addr)
	}
	wantNoToken(t, post, true)

	del := requests[2]
	if del.method != http.MethodDelete || del.body != "" || del.header.Get("Content-Type") != "" {
		t.Errorf("the request without input is %s with the body %q and the content type %q, want neither",
			del.method, del.body, del.header.Get("Content-Type"))
	}
	wantNoToken(t, del, true)
	wantProofFirst(t, requests)
}

func TestDoRefusesAPathThatCouldNameAnotherHost(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) { answerPing(w, r) })
	c := newClient(t, stubLayout(t, program.addr))
	for _, path := range []string{
		"api/v1/meta",
		"",
		"@attacker.example/api/v1/meta",
		".attacker.example/api/v1/meta",
		":80@attacker.example/api/v1/meta",
		"0@attacker.example/",
		"?x=1",
		"#fragment",
	} {
		err := c.Do(testContext(t), http.MethodGet, path, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "must start with a slash") {
			t.Errorf("Do with the path %q: error = %v, want the rule about the slash", path, err)
		}
	}
	if got := program.seen(); len(got) != 0 {
		t.Errorf("the daemon got %d requests for refused paths, want none", len(got))
	}
}

// A redirect could take the token to another program.
func TestDoFollowsNoRedirect(t *testing.T) {
	elsewhere := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"version":"stolen"}`)
	})
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		http.Redirect(w, r, elsewhere.url+r.URL.Path, http.StatusTemporaryRedirect)
	})
	c := newClient(t, stubLayout(t, program.addr))

	meta, err := c.Meta(testContext(t))
	var apiErr *client.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTemporaryRedirect {
		t.Fatalf("error = %v, want the redirect as an error answer", err)
	}
	if meta.Version != "" {
		t.Errorf("Meta read %+v from the target of the redirect", meta)
	}
	if got := elsewhere.seen(); len(got) != 0 {
		t.Errorf("the target of the redirect got %d requests, want none", len(got))
	}
}

func TestAnswersThatAreNotTheAPI(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case answerPing(w, r):
		case r.URL.Path == "/api/v1/test/page":
			fmt.Fprint(w, "<!doctype html><title>A page</title>")
		case r.URL.Path == "/api/v1/test/gateway":
			http.Error(w, "<html>upstream is gone</html>", http.StatusBadGateway)
		case r.URL.Path == "/api/v1/test/empty":
			w.WriteHeader(http.StatusNoContent)
		}
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)
	var out map[string]any

	err := c.Do(ctx, http.MethodGet, "/api/v1/test/page", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "not the JSON of the admin API") {
		t.Errorf("a page as the answer: error = %v, want one that says so", err)
	}
	if err != nil && !strings.Contains(err.Error(), "GET /api/v1/test/page") {
		t.Errorf("error = %q, want it to name the call", err)
	}

	err = c.Do(ctx, http.MethodGet, "/api/v1/test/gateway", nil, &out)
	var apiErr *client.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("an error answer without the error shape: error = %v, want a *client.Error", err)
	}
	if apiErr.Status != http.StatusBadGateway || apiErr.Code != "" || apiErr.Message != "Bad Gateway" {
		t.Errorf("error = %+v, want the status and its standard text", apiErr)
	}
	if got, want := err.Error(), "the daemon answered 502: Bad Gateway"; got != want {
		t.Errorf("error text = %q, want %q", got, want)
	}

	// An answer without content is a success, also when the caller would
	// read one.
	if err := c.Do(ctx, http.MethodPost, "/api/v1/test/empty", nil, &out); err != nil {
		t.Errorf("an answer without content: error = %v, want none", err)
	}
	// The three calls used one connection: an answer that the client does
	// not read to its end must not cost the connection its proof.
	if got := program.pings(); got != 1 {
		t.Errorf("the daemon got %d pings for three calls, want 1", got)
	}
}

func TestDoWithAnInputThatHasNoJSON(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) { answerPing(w, r) })
	c := newClient(t, stubLayout(t, program.addr))
	err := c.Do(testContext(t), http.MethodPost, "/api/v1/test/things", make(chan int), nil)
	if err == nil || !strings.Contains(err.Error(), "encode the request") {
		t.Errorf("error = %v, want one about the input", err)
	}
	if got := program.seen(); len(got) != 0 {
		t.Errorf("the daemon got %d requests, want none", len(got))
	}
}

func TestCanceledCallIsNotADaemonThatDoesNotRun(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := c.Meta(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	wantNothingAboutTheDaemon(t, err)
}

// wantNothingAboutTheDaemon checks that the error of a call whose context
// ended says nothing about the daemon: the client did not wait long enough
// to know.
func wantNothingAboutTheDaemon(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, client.ErrNotRunning) {
		t.Errorf("error = %v, which reads as a daemon that does not run", err)
	}
	if errors.Is(err, client.ErrNoAnswer) {
		t.Errorf("error = %v, which reads as a daemon that ran into the limits of the client", err)
	}
}

// A caller can give a call less time than the client waits for the proof.
// When the context of the call ends while the proof is pending, the call
// ends with the error of its context. The daemon gets no token.
func TestCallThatEndsDuringTheProofReturnsTheErrorOfItsContext(t *testing.T) {
	release := make(chan struct{})
	arrived := make(chan struct{}, 8)
	program := startStub(t, func(_ http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	c := newClient(t, stubLayout(t, program.addr))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The context ends when the ping has reached the daemon, which does not
	// answer it: the proof is pending then.
	go func() {
		select {
		case <-arrived:
			cancel()
		case <-ctx.Done():
		}
	}()

	_, err := c.Meta(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	wantNothingAboutTheDaemon(t, err)
	requests := program.seen()
	if len(requests) != 1 || !requests[0].isPing() || program.withToken() != 0 {
		t.Errorf("the daemon got %d requests, %d of them with the token; want one ping without it", len(requests), program.withToken())
	}
}

// A call whose time runs out while the daemon is slow ends with the error of
// its context, not as a daemon that does not run.
func TestCallThatRunsOutOfTimeIsNotADaemonThatDoesNotRun(t *testing.T) {
	release := make(chan struct{})
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	c := newClient(t, stubLayout(t, program.addr))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err := c.Meta(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	wantNothingAboutTheDaemon(t, err)
}

// The errors of the client and the client itself, when a caller logs them,
// must not show the admin token. Neither must the log of the daemon.
func TestTokenIsInNoErrorAndNoLog(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	ctx := testContext(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	var texts []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
		texts = append(texts, fmt.Sprintf(verb, c))
	}
	keep := func(err error) {
		if err != nil {
			texts = append(texts, err.Error(), fmt.Sprintf("%+v %#v", err, err))
		}
	}
	_, err := c.Meta(ctx)
	keep(err)
	_, err = c.Nonce(ctx)
	keep(err)
	keep(c.Do(ctx, http.MethodGet, "/api/v1/nothing?token="+d.token, nil, nil))
	keep(c.Do(ctx, http.MethodGet, "no-slash", nil, nil))
	keep(c.Do(ctx, http.MethodGet, "/api/v1/meta\x7f", nil, nil))
	keep(c.Do(ctx, "BAD METHOD", "/api/v1/meta", nil, nil))
	keep(c.Do(canceled, http.MethodGet, "/api/v1/meta", nil, nil))
	keep(stopError(c.StopDaemon(ctx, 0, false)))

	hexToken := fmt.Sprintf("%x", d.token)
	for _, text := range texts {
		if strings.Contains(text, d.token) || strings.Contains(text, hexToken) {
			t.Errorf("a text that a caller can log holds the admin token: %.80s...", text)
		}
	}
	if strings.Contains(d.logs.String(), d.token) {
		t.Error("the log of the daemon holds the admin token")
	}
	// The log of the daemon has a record for each request that reached it.
	if !strings.Contains(d.logs.String(), "msg=request method=GET path=/api/v1/meta status=200") {
		t.Errorf("the log of the daemon lacks the request record: %s", d.logs.String())
	}
}

func TestClientWorksForManyGoroutines(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)

	errs := make(chan error, 16)
	for range cap(errs) {
		go func() {
			_, err := c.Meta(ctx)
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Errorf("Meta: %v", err)
		}
	}
	// However many connections the calls opened, each one gave its proof
	// before it carried the token.
	requests := program.seen()
	calls := 0
	for _, req := range requests {
		if req.path == "/api/v1/meta" {
			calls++
			wantNoToken(t, req, true)
		}
	}
	if calls != cap(errs) {
		t.Errorf("the daemon got %d calls, want %d", calls, cap(errs))
	}
	wantProofFirst(t, requests)
}

func TestClientWorksForManyGoroutinesWithARealDaemon(t *testing.T) {
	d := startDaemon(t)
	c := newClient(t, d.layout)
	ctx := testContext(t)

	errs := make(chan error, 16)
	for range cap(errs) {
		go func() {
			_, err := c.Meta(ctx)
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Errorf("Meta: %v", err)
		}
	}
}

// Close drops the connections of the client. A later call opens a new one,
// which gives its proof again.
func TestClientWorksAfterClose(t *testing.T) {
	program := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintln(w, `{"version":"1.2.3"}`)
	})
	c := newClient(t, stubLayout(t, program.addr))
	ctx := testContext(t)
	if _, err := c.Meta(ctx); err != nil {
		t.Fatalf("Meta: %v", err)
	}
	c.Close()
	if _, err := c.Meta(ctx); err != nil {
		t.Errorf("Meta after Close: %v", err)
	}
	if got := program.pings(); got != 2 {
		t.Errorf("the daemon got %d pings, want one for each of the two connections", got)
	}
	wantProofFirst(t, program.seen())
}

// TestSetupErrorsHoldNoPath checks that the errors about the run file and the
// admin token file name the kind of file and not its path. The cause stays
// for errors.Is.
func TestSetupErrorsHoldNoPath(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, layout config.Layout)
		want  string
		is    error
		load  func(layout config.Layout) error
	}{
		"a damaged run file": {
			setup: func(t *testing.T, layout config.Layout) {
				if err := os.WriteFile(layout.DaemonFile(), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "read the run file",
			load: func(layout config.Layout) error { _, err := client.ReadRunInfo(layout); return err },
		},
		"a folder in place of the run file": {
			setup: func(t *testing.T, layout config.Layout) {
				if err := os.Mkdir(layout.DaemonFile(), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			want: "read the run file",
			load: func(layout config.Layout) error { _, err := client.ReadRunInfo(layout); return err },
		},
		"no run file": {
			setup: func(t *testing.T, layout config.Layout) {},
			want:  "no run file",
			is:    fs.ErrNotExist,
			load:  func(layout config.Layout) error { _, err := client.ReadRunInfo(layout); return err },
		},
		"no token file": {
			setup: writeRunFileForTest,
			want:  "read the admin token file",
			is:    fs.ErrNotExist,
			load:  func(layout config.Layout) error { _, err := client.New(layout); return err },
		},
		"a folder in place of the token file": {
			setup: func(t *testing.T, layout config.Layout) {
				writeRunFileForTest(t, layout)
				if err := os.Mkdir(layout.AdminTokenFile(), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			want: "read the admin token file",
			load: func(layout config.Layout) error { _, err := client.New(layout); return err },
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			tc.setup(t, layout)
			err := tc.load(layout)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to hold %q", err, tc.want)
			}
			if strings.Contains(err.Error(), layout.Home) {
				t.Errorf("error = %q, holds the path of the home", err)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("error = %v, want one that is %v", err, tc.is)
			}
		})
	}
}

// writeRunFileForTest writes a run file that names a loopback address, so a
// client gets as far as the admin token file.
func writeRunFileForTest(t *testing.T, layout config.Layout) {
	t.Helper()
	if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242, ControlAddr: "127.0.0.1:9", Version: "test"}); err != nil {
		t.Fatal(err)
	}
}
