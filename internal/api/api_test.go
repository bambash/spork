package api

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/version"
)

// The address of the server under test. Most tests open no port: a request
// goes straight to the handler, and these values only say where the client
// thinks the server is.
const (
	testPort   = 7776
	testHost   = "127.0.0.1:7776"
	testOrigin = "http://127.0.0.1:7776"
)

// fakeClock is a clock that a test moves by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// logBuffer holds the log of the server under test.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// fakeDaemon is the Daemon service of the tests.
type fakeDaemon struct {
	mu       sync.Mutex
	stops    int
	waits    []time.Duration
	engines  []bool
	inFlight int
	// stopping is true when a stop asked already: the wait is then 0.
	stopping bool
	onStop   func()
}

// RequestStop answers as the daemon does: the wait is 0 when nothing is in
// flight, or when a stop asked already.
func (d *fakeDaemon) RequestStop(wait time.Duration, engines bool) (int, time.Duration) {
	d.mu.Lock()
	d.stops++
	d.waits = append(d.waits, wait)
	d.engines = append(d.engines, engines)
	inFlight, waitFor := d.inFlight, wait
	if inFlight == 0 || d.stopping {
		waitFor = 0
	}
	d.stopping = true
	onStop := d.onStop
	d.mu.Unlock()
	if onStop != nil {
		onStop()
	}
	return inFlight, waitFor
}

func (d *fakeDaemon) Stops() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stops
}

// harness is one server under test with everything around it.
type harness struct {
	t      *testing.T
	srv    *Server
	layout config.Layout
	clock  *fakeClock
	logs   *logBuffer
	hub    *events.Hub
	daemon *fakeDaemon
	// token is the admin token, read from the token file as the command
	// line reads it.
	token string
	// host is the address under which a client reaches the server: the
	// loopback address with the control port.
	host string
}

// newLayout returns a layout in a new temporary home directory with its
// folders.
func newLayout(t *testing.T) config.Layout {
	t.Helper()
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatalf("create the home directory: %v", err)
	}
	return layout
}

// staticStub stands in for the workbench. Its answer names the path.
func staticStub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "workbench:%s", r.URL.Path)
	})
}

// newHarness builds a server in a new home directory. A change function can
// adjust the options before the server is built.
func newHarness(t *testing.T, changes ...func(*Options)) *harness {
	t.Helper()
	return newHarnessIn(t, newLayout(t), changes...)
}

// newHarnessIn builds a server on a home directory that exists, as a daemon
// does after a restart.
func newHarnessIn(t *testing.T, layout config.Layout, changes ...func(*Options)) *harness {
	t.Helper()
	clock := newFakeClock()
	h := &harness{
		t:      t,
		layout: layout,
		clock:  clock,
		logs:   &logBuffer{},
		hub:    events.NewHubWithClock(clock.Now),
		daemon: &fakeDaemon{},
	}
	opts := Options{
		Layout:      layout,
		ControlPort: testPort,
		GatewayPort: 7775,
		Version:     version.Info{Version: "1.2.3", Commit: "0123456789abcdef"},
		Logger:      slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Static:      staticStub(),
		Events:      h.hub,
		Now:         h.clock.Now,
		Services:    Services{Daemon: h.daemon},
		// Invented words, so that no test reads the names of the real machine.
		PrivateWords: func() []string { return []string{"quillon", "QUILLON-DESK"} },
	}
	for _, change := range changes {
		change(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.srv = srv
	h.token = readToken(t, layout)
	h.host = "127.0.0.1:" + strconv.Itoa(opts.ControlPort)
	t.Cleanup(h.hub.Close)
	t.Cleanup(srv.Close)
	return h
}

// readToken reads the admin token from its file.
func readToken(t *testing.T, layout config.Layout) string {
	t.Helper()
	data, err := os.ReadFile(layout.AdminTokenFile())
	if err != nil {
		t.Fatalf("read the admin token file: %v", err)
	}
	return strings.TrimSpace(string(data))
}

// request builds a request to the server under test.
func request(method, path string, changes ...func(*http.Request)) *http.Request {
	req := httptest.NewRequest(method, "http://"+testHost+path, nil)
	for _, change := range changes {
		change(req)
	}
	return req
}

func withHost(host string) func(*http.Request) {
	return func(r *http.Request) { r.Host = host }
}

func withHeader(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func withBearer(token string) func(*http.Request) {
	return withHeader("Authorization", "Bearer "+token)
}

func withCookie(c *http.Cookie) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(c) }
}

// withBody gives the request a body with its length and its content type.
// An empty content type sends no Content-Type header.
func withBody(contentType, body string) func(*http.Request) {
	return func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(body))
		r.ContentLength = int64(len(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
	}
}

func withJSON(body string) func(*http.Request) {
	return withBody("application/json", body)
}

// serve runs one request through the whole handler. No answer of the server
// may carry a CORS header or set a cookie, and every answer must carry the
// security headers of its class. So every answer of every test is checked
// for the three.
func (h *harness) serve(req *http.Request) *httptest.ResponseRecorder {
	h.t.Helper()
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	wantNoCORS(h.t, rec.Header())
	wantNoCookie(h.t, rec.Header())
	if strings.HasPrefix(req.URL.Path, "/api/") || req.URL.Path == "/api" {
		wantAPIHeaders(h.t, rec.Header())
	} else {
		wantDocumentHeaders(h.t, rec.Header())
	}
	wantDescribed(h.t, h.srv, req, rec)
	return rec
}

func wantNoCORS(t *testing.T, header http.Header) {
	t.Helper()
	for name := range header {
		if strings.HasPrefix(strings.ToLower(name), "access-control-") {
			t.Errorf("the answer carries the CORS header %s: %q", name, header.Values(name))
		}
	}
}

func wantNoCookie(t *testing.T, header http.Header) {
	t.Helper()
	if values := header.Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("the answer sets a cookie: %q", values)
	}
}

// The two content security policies, written out: a change of a policy must
// be meant.
const (
	wantAPIPolicy      = "default-src 'none'; frame-ancestors 'none'"
	wantDocumentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; " +
		"worker-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// wantHeaders checks that the answer carries each of the headers once, with
// the given value.
func wantHeaders(t *testing.T, header http.Header, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got := header.Values(name); len(got) != 1 || got[0] != value {
			t.Errorf("%s = %q, want the one value %q", name, got, value)
		}
	}
}

// wantAPIHeaders checks that an answer of the API carries the full set of
// security headers. Nothing may load or run when a browser shows the
// answer, and no cache may keep it.
func wantAPIHeaders(t *testing.T, header http.Header) {
	t.Helper()
	wantHeaders(t, header, map[string]string{
		"Content-Security-Policy":      wantAPIPolicy,
		"X-Frame-Options":              "DENY",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
	})
	// A route can add to the header, as the event stream does.
	if got := header.Values("Cache-Control"); len(got) != 1 || !strings.HasPrefix(got[0], "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// wantDocumentHeaders checks that an answer outside the API carries the
// full set of security headers, behind a static handler that sets none of
// them.
func wantDocumentHeaders(t *testing.T, header http.Header) {
	t.Helper()
	wantHeaders(t, header, map[string]string{
		"Content-Security-Policy":      wantDocumentPolicy,
		"X-Frame-Options":              "DENY",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
	})
}

// wantError checks that the answer is an error in the error shape with the
// given status and code, and returns the error.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) apitypes.ErrorInfo {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want JSON", got)
	}
	var body apitypes.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not in the error shape: %v; body: %s", err, rec.Body.String())
	}
	if body.Error.Code != code {
		t.Fatalf("code = %q, want %q; message: %s", body.Error.Code, code, body.Error.Message)
	}
	if body.Error.Message == "" {
		t.Errorf("the error %s has no message", code)
	}
	// The detail is an object also when it holds nothing.
	if body.Error.Detail == nil {
		t.Errorf("the error %s has no detail object; body: %s", code, rec.Body.String())
	}
	return body.Error
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body.String())
	}
}

// signIn signs a workbench in the way 'spork open' and the workbench do, and
// returns the credential of the session for the host of the harness.
func (h *harness) signIn() string {
	h.t.Helper()
	return h.credential(h.signInToken(), h.host)
}

// signInToken signs a workbench in and returns the session token itself. Only
// a test that looks at the session ID, the digest or the session file uses
// it: a request sends the credential.
func (h *harness) signInToken() string {
	h.t.Helper()
	return h.trade(h.nonce().Nonce).Token
}

// credential returns the credential of a session token for the host, for the
// run of the daemon of this harness. A test that reads the run of a restart
// asks for a new credential.
func (h *harness) credential(token, host string) string {
	h.t.Helper()
	credential, ok := proof.SessionCredential(token, h.srv.auth.sessions.run, host)
	if !ok {
		h.t.Fatal("make a credential: the run challenge is not valid")
	}
	return credential
}

// nonce asks for a login code with the admin token.
func (h *harness) nonce() apitypes.NonceResponse {
	h.t.Helper()
	rec := h.serve(request(http.MethodPost, "/api/v1/auth/nonce", withBearer(h.token), withHost(h.host), withRemote(testLocal)))
	wantStatus(h.t, rec, http.StatusOK)
	var nonce apitypes.NonceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &nonce); err != nil {
		h.t.Fatalf("read the nonce answer: %v", err)
	}
	return nonce
}

// trade trades a login code for a session, and fails the test when the
// server refuses the code.
func (h *harness) trade(code string) apitypes.SessionResponse {
	h.t.Helper()
	rec := h.serve(tradeRequest(code, withHost(h.host), withHeader("Origin", "http://"+h.host), withRemote(testLocal)))
	wantStatus(h.t, rec, http.StatusOK)
	var session apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		h.t.Fatalf("read the session answer: %v", err)
	}
	return session
}

// tradeRequest builds the request with which the workbench trades a login
// code for a session. It carries the headers that a browser adds to a
// request of a page of the server.
func tradeRequest(code string, changes ...func(*http.Request)) *http.Request {
	body, err := json.Marshal(apitypes.SessionRequest{Code: code})
	if err != nil {
		panic(err)
	}
	all := []func(*http.Request){
		withJSON(string(body)),
		withHeader("Origin", testOrigin),
		withHeader("Sec-Fetch-Site", "same-origin"),
	}
	req := request(http.MethodPost, "/api/v1/auth/session", append(all, changes...)...)
	// A page of the workbench over TLS sends its https origin.
	if req.TLS != nil && req.Header.Get("Origin") == testOrigin {
		req.Header.Set("Origin", "https://"+testHost)
	}
	return req
}

// wantCodeRefused checks that the server refuses a login code with the one
// answer that it has for every code that does not work.
func wantCodeRefused(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	info := wantError(t, rec, http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	if !strings.Contains(info.Message, "spork open") {
		t.Errorf("message = %q, want it to say to run 'spork open' again", info.Message)
	}
	if strings.Contains(rec.Body.String(), `"token"`) {
		t.Errorf("the refused trade answers with a token: %s", rec.Body.String())
	}
}

// sessionCount returns the number of sessions that the server holds.
func (h *harness) sessionCount() int {
	h.t.Helper()
	list := h.srv.auth.sessions
	list.mu.Lock()
	defer list.mu.Unlock()
	return len(list.list)
}

// sessionsPath returns the path of the session file.
func (h *harness) sessionsPath() string {
	return filepath.Join(h.layout.RunDir(), "sessions.json")
}

// logout builds the request that ends the session of the token. The body
// is left out when it is empty.
func logout(token, body string, changes ...func(*http.Request)) *http.Request {
	all := []func(*http.Request){withBearer(token)}
	if body != "" {
		all = append(all, withJSON(body))
	}
	return request(http.MethodPost, "/api/v1/auth/logout", append(all, changes...)...)
}

func TestNewChecksItsOptions(t *testing.T) {
	layout := newLayout(t)
	tests := []struct {
		name   string
		change func(*Options)
		want   string
	}{
		{"a home that is not a full path", func(o *Options) { o.Layout = config.Layout{Home: "spork-home"} }, "not a full path"},
		{"no home", func(o *Options) { o.Layout = config.Layout{} }, "not a full path"},
		{"no control port", func(o *Options) { o.ControlPort = 0 }, "control port"},
		{"a control port that is too large", func(o *Options) { o.ControlPort = 70000 }, "control port"},
		{"a control host that is not one of the two", func(o *Options) { o.ControlHost = "192.168.1.20" }, "control host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := Options{Layout: layout, ControlPort: testPort}
			tt.change(&opts)
			srv, err := New(opts)
			if err == nil || srv != nil {
				t.Fatalf("New returned a server and the error %v, want an error", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to hold %q", err, tt.want)
			}
		})
	}
}

func TestNewWorksWithTheLeastOptions(t *testing.T) {
	layout := newLayout(t)
	srv, err := New(Options{Layout: layout, ControlPort: testPort})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	req := request(http.MethodGet, "/api/v1/meta", withBearer(readToken(t, layout)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusOK)
	wantDescribed(t, srv, req, rec)
	// A list with nothing in it is a list on the wire, not null.
	if !strings.Contains(rec.Body.String(), `"features":[]`) {
		t.Errorf("body = %s, want an empty feature list", rec.Body.String())
	}

	// Without a workbench every path outside the API is not found.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, request(http.MethodGet, "/"))
	wantError(t, rec, http.StatusNotFound, apitypes.CodeNotFound)

	// Without a hub there is no event stream.
	req = request(http.MethodGet, "/api/v1/events", withBearer(readToken(t, layout)))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	wantDescribed(t, srv, req, rec)
	info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if info.Detail["feature"] != "events" {
		t.Errorf("detail = %v, want the feature events", info.Detail)
	}

	// Without the daemon service its route is not available.
	req = request(http.MethodPost, "/api/v1/daemon/stop", withBearer(readToken(t, layout)))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	wantDescribed(t, srv, req, rec)
	info = wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if info.Detail["feature"] != "daemon" {
		t.Errorf("detail = %v, want the feature daemon", info.Detail)
	}
}

func TestNewNeedsTheFoldersOfTheLayout(t *testing.T) {
	// The home directory exists and the run folder does not.
	layout := config.Layout{Home: t.TempDir()}
	_, err := New(Options{Layout: layout, ControlPort: testPort})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want one that is fs.ErrNotExist", err)
	}
}

func TestNewFailsWhenNoRandomBytesCome(t *testing.T) {
	layout := newLayout(t)
	_, err := New(Options{Layout: layout, ControlPort: testPort, Rand: iotest.ErrReader(errors.New("no entropy"))})
	if err == nil || !strings.Contains(err.Error(), "no entropy") {
		t.Fatalf("error = %v, want the error of the random source", err)
	}
	if _, statErr := os.Stat(layout.AdminTokenFile()); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("a token file exists although no token could be made: %v", statErr)
	}
}

// A ping without a challenge says that this is Spork and gives no proof.
func TestPingSaysOnlyThatThisIsSpork(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/ping"))
	wantStatus(t, rec, http.StatusOK)
	if got, want := rec.Body.String(), "{\"app\":\"spork\"}\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want JSON", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestMeta(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Demo = true })
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)

	var got apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	want := apitypes.Meta{
		Version:     "1.2.3",
		Commit:      "0123456789abcdef",
		Demo:        true,
		ControlPort: testPort,
		GatewayPort: 7775,
		Home:        h.layout.Home,
		Features:    []string{"daemon", "events"},
		// Loopback mode has no address for another device and no certificate.
		NetworkURLs: []string{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("meta = %+v, want %+v", got, want)
	}
	// The names on the wire are snake_case.
	for _, name := range []string{`"control_port"`, `"gateway_port"`, `"features"`} {
		if !strings.Contains(rec.Body.String(), name) {
			t.Errorf("body = %s, want the name %s", rec.Body.String(), name)
		}
	}
}

// A lane that adds a service adds a field with a feature tag. This test
// fails when the tag is missing, when two fields share one, or when a field
// is not an interface.
func TestEveryServiceHasAFeatureName(t *testing.T) {
	typ := reflect.TypeFor[Services]()
	seen := map[string]string{eventsFeature: "the event stream"}
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Type.Kind() != reflect.Interface {
			t.Errorf("Services.%s is a %s, want an interface", field.Name, field.Type.Kind())
		}
		name := field.Tag.Get("feature")
		if !validTopic(name) {
			t.Errorf("Services.%s has the feature tag %q, want a name of lower-case letters", field.Name, name)
		}
		if other, taken := seen[name]; taken {
			t.Errorf("Services.%s and %s share the feature name %q", field.Name, other, name)
		}
		seen[name] = "Services." + field.Name
	}

	if got := features(Services{}, false); got == nil || len(got) != 0 {
		t.Errorf("features of no services = %#v, want an empty list that is not nil", got)
	}
	if got := features(Services{Daemon: &fakeDaemon{}}, true); !reflect.DeepEqual(got, []string{"daemon", "events"}) {
		t.Errorf("features = %v, want daemon and events", got)
	}
}

func TestDaemonStopAnswersWithItsDecision(t *testing.T) {
	h := newHarness(t)
	rec := httptest.NewRecorder()
	// The answer carries the decision of the stop, so the stop is asked
	// before the answer is written. The daemon's graceful shutdown waits for
	// this handler to return, so the answer still leaves.
	req := request(http.MethodPost, "/api/v1/daemon/stop", withBearer(h.token))
	h.srv.Handler().ServeHTTP(rec, req)
	wantDescribed(t, h.srv, req, rec)

	wantStatus(t, rec, http.StatusAccepted)
	if got := h.daemon.Stops(); got != 1 {
		t.Fatalf("RequestStop ran %d times, want 1", got)
	}
	var answer apitypes.DaemonStopAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer != (apitypes.DaemonStopAnswer{}) {
		t.Errorf("body = %q, want no request in flight and no wait", rec.Body.String())
	}
}

func TestDaemonStopTakesAWait(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		inFlight int
		stopping bool
		status   int
		code     string
		wait     time.Duration
		answer   apitypes.DaemonStopAnswer
	}{
		{"no body waits two minutes", "", 2, false, http.StatusAccepted, "", 2 * time.Minute, apitypes.DaemonStopAnswer{InFlight: 2, WaitSeconds: 120}},
		{"an empty body waits two minutes", "{}", 2, false, http.StatusAccepted, "", 2 * time.Minute, apitypes.DaemonStopAnswer{InFlight: 2, WaitSeconds: 120}},
		{"a wait of 0 cuts at once", `{"wait_seconds":0}`, 2, false, http.StatusAccepted, "", 0, apitypes.DaemonStopAnswer{InFlight: 2}},
		{"nothing in flight waits for nothing", `{"wait_seconds":30}`, 0, false, http.StatusAccepted, "", 30 * time.Second, apitypes.DaemonStopAnswer{}},
		{"a second stop ends the wait", "", 1, true, http.StatusAccepted, "", 2 * time.Minute, apitypes.DaemonStopAnswer{InFlight: 1}},
		{"a wait below 0", `{"wait_seconds":-1}`, 0, false, http.StatusBadRequest, apitypes.CodeInvalidRequest, 0, apitypes.DaemonStopAnswer{}},
		{"a wait above the limit", `{"wait_seconds":3601}`, 0, false, http.StatusBadRequest, apitypes.CodeInvalidRequest, 0, apitypes.DaemonStopAnswer{}},
		{"an unknown field", `{"wait":1}`, 0, false, http.StatusBadRequest, apitypes.CodeInvalidJSON, 0, apitypes.DaemonStopAnswer{}},
		{"engines ask for the unload", `{"wait_seconds":30,"engines":true}`, 1, false, http.StatusAccepted, "", 30 * time.Second, apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 30}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.daemon.inFlight, h.daemon.stopping = tt.inFlight, tt.stopping
			opts := []func(*http.Request){withBearer(h.token)}
			if tt.body != "" {
				opts = append(opts, withJSON(tt.body))
			}
			rec := h.serve(request(http.MethodPost, "/api/v1/daemon/stop", opts...))
			if tt.status != http.StatusAccepted {
				wantError(t, rec, tt.status, tt.code)
				if h.daemon.Stops() != 0 {
					t.Error("a refused stop stopped the daemon")
				}
				return
			}
			wantStatus(t, rec, http.StatusAccepted)
			var answer apitypes.DaemonStopAnswer
			if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer != tt.answer {
				t.Errorf("answer = %q, want %+v", rec.Body.String(), tt.answer)
			}
			if len(h.daemon.waits) != 1 || h.daemon.waits[0] != tt.wait {
				t.Errorf("waits = %v, want [%v]", h.daemon.waits, tt.wait)
			}
			wantEngines := strings.Contains(tt.name, "engines")
			if len(h.daemon.engines) != 1 || h.daemon.engines[0] != wantEngines {
				t.Errorf("engines = %v, want [%v]", h.daemon.engines, wantEngines)
			}
		})
	}
}

func TestDaemonStopNeedsASignIn(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodPost, "/api/v1/daemon/stop"))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if got := h.daemon.Stops(); got != 0 {
		t.Errorf("RequestStop ran %d times without a sign-in", got)
	}
}

func TestPathsOutsideTheAPIGoToTheWorkbench(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/", "/index.html", "/models/some-model", "/assets/app-1a2b3c.js", "/apiary", "/auth/login", "/authors"} {
		rec := h.serve(request(http.MethodGet, path))
		wantStatus(t, rec, http.StatusOK)
		if got, want := rec.Body.String(), "workbench:"+path; got != want {
			t.Errorf("GET %s: body = %q, want %q", path, got, want)
		}
	}
}

func TestUnknownAPIPathIsNotTheWorkbench(t *testing.T) {
	h := newHarness(t)
	paths := []string{"/api", "/api/", "/api/v1", "/api/v1/", "/api/v1/nothing", "/api/v2/meta", "/api/v1/auth", "/api/v1/auth/login", "/api/v1/meta/extra"}
	for _, path := range paths {
		// With a sign-in the answer is 404 in the error shape.
		rec := h.serve(request(http.MethodGet, path, withBearer(h.token)))
		wantError(t, rec, http.StatusNotFound, apitypes.CodeNotFound)
		if strings.Contains(rec.Body.String(), "workbench:") {
			t.Errorf("GET %s got the workbench page", path)
		}
		// Without one the answer does not say which routes exist.
		rec = h.serve(request(http.MethodGet, path))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	}
}

func TestWrongMethodAnswers405InTheErrorShape(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		method, path string
		wantAllow    []string
	}{
		{http.MethodDelete, "/api/v1/meta", []string{"GET", "HEAD"}},
		{http.MethodPost, "/api/v1/ping", []string{"GET", "HEAD"}},
		{http.MethodGet, "/api/v1/daemon/stop", []string{"POST"}},
		{http.MethodPut, "/api/v1/auth/nonce", []string{"POST"}},
		{http.MethodGet, "/api/v1/auth/session", []string{"POST"}},
		{http.MethodGet, "/api/v1/auth/logout", []string{"POST"}},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := h.serve(request(tt.method, tt.path, withBearer(h.token)))
			wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
			allow := rec.Header().Get("Allow")
			for _, method := range tt.wantAllow {
				if !strings.Contains(allow, method) {
					t.Errorf("Allow = %q, want it to name %s", allow, method)
				}
			}
		})
	}
	if got := h.daemon.Stops(); got != 0 {
		t.Errorf("a GET stopped the daemon %d times", got)
	}
}

func TestHeadWorksLikeGetWithoutABody(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodHead, "/api/v1/meta", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	rec = h.serve(request(http.MethodHead, "/api/v1/meta"))
	wantStatus(t, rec, http.StatusUnauthorized)
}

// Every route has an access level, and the mux reports the pattern of a
// route in the words of routes.go, which is what the access table is keyed
// by.
func TestEveryRouteHasItsAccessLevel(t *testing.T) {
	h := newHarness(t)
	want := map[string]access{
		"GET /api/v1/ping":             open,
		"GET /api/v1/meta":             session,
		"GET /api/v1/events":           session,
		"POST /api/v1/auth/nonce":      tokenOnly,
		"POST /api/v1/auth/session":    open,
		"POST /api/v1/auth/logout":     session,
		"POST /api/v1/auth/password":   open,
		"PUT /api/v1/auth/password":    session,
		"DELETE /api/v1/auth/password": session,
		"POST /api/v1/daemon/stop":     session,
		"GET /api/v1/machine":          session,
		"GET /api/v1/vitals":           session,
		"GET /api/v1/vitals/history":   session,

		"GET /api/v1/models":                                     session,
		"GET /api/v1/models/fit":                                 session,
		"POST /api/v1/models/{id}/fit":                           session,
		"GET /api/v1/models/{id}/settings":                       session,
		"PUT /api/v1/models/{id}/settings":                       session,
		"DELETE /api/v1/models/{id}/settings":                    session,
		"PUT /api/v1/models/{id}/settings/proposal":              session,
		"PUT /api/v1/models/{id}/recipes/{name}":                 session,
		"DELETE /api/v1/models/{id}/recipes/{name}":              session,
		"GET /api/v1/models/{id}/facts":                          session,
		"PUT /api/v1/models/{id}/facts":                          session,
		"DELETE /api/v1/models/{id}/facts":                       session,
		"GET /api/v1/fleet":                                      session,
		"POST /api/v1/fleet/instances":                           session,
		"DELETE /api/v1/fleet/instances/{id}":                    session,
		"GET /api/v1/fleet/instances/{id}/log":                   session,
		"GET /api/v1/fleet/policy":                               session,
		"PUT /api/v1/fleet/policy":                               session,
		"POST /api/v1/chat/completions":                          session,
		"GET /api/v1/settings/gateway":                           session,
		"PUT /api/v1/settings/gateway":                           session,
		"GET /api/v1/gateway/keys":                               session,
		"POST /api/v1/gateway/keys":                              session,
		"DELETE /api/v1/gateway/keys/{id}":                       session,
		"GET /api/v1/settings/models":                            session,
		"PUT /api/v1/settings/models":                            session,
		"GET /api/v1/engines":                                    session,
		"POST /api/v1/engines/{engine}/default":                  session,
		"POST /api/v1/engines/{engine}/installations/{id}/check": session,
		"DELETE /api/v1/engines/{engine}/installations/{id}":     session,
		"GET /api/v1/engines/{engine}/releases":                  session,
		"GET /api/v1/engines/{engine}/installs":                  session,
		"POST /api/v1/engines/{engine}/installs":                 session,
		"DELETE /api/v1/engines/{engine}/installs/{job}":         session,
		"GET /api/v1/engines/{engine}/repository":                session,
		"PUT /api/v1/engines/{engine}/repository":                session,
		"GET /api/v1/settings/engines":                           session,
		"PUT /api/v1/settings/engines":                           session,
		"GET /api/v1/settings/control":                           session,
		"PUT /api/v1/settings/control":                           session,

		"GET /api/v1/doctor":                     session,
		"POST /api/v1/doctor/fixes/{id}/preview": session,
		"POST /api/v1/doctor/fixes/{id}/apply":   session,
		"POST /api/v1/doctor/fixes/{id}/undo":    session,

		"GET /api/v1/usage/requests": session,
		"GET /api/v1/usage/history":  session,
		"POST /api/v1/usage/clear":   session,

		"GET /api/v1/bench":              session,
		"POST /api/v1/bench":             session,
		"GET /api/v1/bench/{id}":         session,
		"POST /api/v1/bench/{id}/cancel": session,
		"POST /api/v1/bench/report":      session,

		"GET /api/v1/hub/search":                   session,
		"GET /api/v1/hub/repo":                     session,
		"GET /api/v1/hub/card":                     session,
		"GET /api/v1/hub/downloads":                session,
		"POST /api/v1/hub/downloads":               session,
		"POST /api/v1/hub/downloads/{id}/pause":    session,
		"POST /api/v1/hub/downloads/{id}/resume":   session,
		"POST /api/v1/hub/downloads/{id}/retry":    session,
		"POST /api/v1/hub/downloads/{id}/cancel":   session,
		"GET /api/v1/prep":                         session,
		"POST /api/v1/prep/plan":                   session,
		"GET /api/v1/prep/jobs":                    session,
		"POST /api/v1/prep/jobs":                   session,
		"POST /api/v1/prep/jobs/{id}/cancel":       session,
		"GET /api/v1/integrations":                 session,
		"POST /api/v1/integrations/{id}/preview":   session,
		"POST /api/v1/integrations/{id}/apply":     session,
		"POST /api/v1/integrations/{id}/undo":      session,
		"POST /api/v1/integrations/{id}/test":      session,
		"POST /api/v1/library/{id}/delete/preview": session,
		"POST /api/v1/library/{id}/delete":         session,
		"GET /api/v1/library/storage":              session,
		"GET /api/v1/library/notes":                session,
		"GET /api/v1/catalog":                      session,
		"GET /api/v1/catalog/fit":                  session,
		"GET /api/v1/catalog/fit/{id}":             session,
		"GET /api/v1/notifications":                session,
		"POST /api/v1/notifications/read":          session,
		"POST /api/v1/notifications/{id}/read":     session,
		"DELETE /api/v1/notifications":             session,
		"DELETE /api/v1/notifications/{id}":        session,
		"GET /api/v1/chats":                        session,
		"POST /api/v1/chats":                       session,
		"DELETE /api/v1/chats":                     session,
		"GET /api/v1/chats/{id}":                   session,
		"PUT /api/v1/chats/{id}":                   session,
		"DELETE /api/v1/chats/{id}":                session,
		"GET /api/v1/settings/chat":                session,
		"PUT /api/v1/settings/chat":                session,
		"GET /api/v1/settings/updates":             session,
		"PUT /api/v1/settings/updates":             session,
		"GET /api/v1/setup":                        session,
		"PUT /api/v1/setup":                        session,
	}
	if !reflect.DeepEqual(h.srv.access, want) {
		t.Errorf("access table = %v, want %v", h.srv.access, want)
	}
	for pattern := range want {
		method, path, _ := strings.Cut(pattern, " ")
		_, got := h.srv.mux.Handler(request(method, path))
		if got != pattern {
			t.Errorf("the mux reports the pattern %q for %s, want %q", got, pattern, pattern)
		}
	}
}

func TestRouteRefusesAPatternOutsideTheCheckedTrees(t *testing.T) {
	h := newHarness(t)
	for _, pattern := range []string{"/api/v1/no-method", "GET /metrics", "GET /apiary/x", "GET /auth/login", "GET api/v1/x", " /api/v1/x"} {
		t.Run(pattern, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("route(%q) did not panic", pattern)
				}
			}()
			h.srv.route(pattern, session, func(http.ResponseWriter, *http.Request) {})
		})
	}
}

func TestIsAPIPath(t *testing.T) {
	tests := map[string]bool{
		"/api":            true,
		"/api/":           true,
		"/api/v1/meta":    true,
		"/auth":           false,
		"/auth/login":     false,
		"/":               false,
		"":                false,
		"/apiary":         false,
		"/authors":        false,
		"/models/api":     false,
		"/assets/auth.js": false,
		"api/v1/meta":     false,
	}
	for path, want := range tests {
		if got := isAPIPath(path); got != want {
			t.Errorf("isAPIPath(%q) = %v, want %v", path, got, want)
		}
	}
}

// A server that is formatted for a log or an error must not show a secret,
// with any verb: the admin token, its digest, the key of the server proof,
// a session token, its digest or the key of the session proof. Package fmt
// prints the fields of a struct that it gets hold of, also behind a pointer.
//
// The digest of a session token signs nobody in. It is still a secret: it
// is the key material of the session proof.
func TestFormattedServerShowsNoSecret(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	key, err := hkdf.Key(sha256.New, []byte(h.token), nil, "spork server proof v1", sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(h.token))
	sessionDigest := sha256.Sum256([]byte(sessionToken))
	sessionProofKey, err := hkdf.Key(sha256.New, sessionDigest[:], nil, "spork session proof v1", sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"the admin token": h.token, "a session token": sessionToken}
	for name, value := range map[string][]byte{
		"the key of the server proof":     key,
		"the digest of the token":         digest[:],
		"the admin token":                 []byte(h.token),
		"a session token":                 []byte(sessionToken),
		"the digest of a session token":   sessionDigest[:],
		"the key of the session proof":    sessionProofKey,
		"the first half of the digest":    sessionDigest[:16],
		"the second half of the digest":   sessionDigest[16:],
		"the first half of the key":       key[:16],
		"the first half of a session key": sessionProofKey[:16],
	} {
		secrets[name+" as numbers"] = strings.Trim(fmt.Sprintf("%d", value), "[]")
		secrets[name+" as hex"] = fmt.Sprintf("%x", value)
		secrets[name+" as Go bytes"] = strings.TrimPrefix(fmt.Sprintf("%#v", value), "[]byte")
	}

	outputs := map[string]string{}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
		outputs["the server with "+verb] = fmt.Sprintf(verb, h.srv)
		outputs["the authenticator with "+verb] = fmt.Sprintf(verb, h.srv.auth)
		outputs["the session list with "+verb] = fmt.Sprintf(verb, h.srv.auth.sessions)
	}
	h.logs.Reset()
	slog.New(slog.NewTextHandler(h.logs, nil)).Info("server", "server", h.srv, "auth", h.srv.auth, "sessions", h.srv.auth.sessions)
	outputs["the log"] = h.logs.String()

	for where, out := range outputs {
		lower := strings.ToLower(out)
		for name, secret := range secrets {
			if strings.Contains(out, secret) || strings.Contains(lower, strings.ToLower(secret)) {
				t.Errorf("%s shows %s", where, name)
			}
		}
	}
}

func TestCloseCanBeCalledTwice(t *testing.T) {
	h := newHarness(t)
	h.srv.Close()
	h.srv.Close()
	// The other routes still work.
	rec := h.serve(request(http.MethodGet, "/api/v1/ping"))
	wantStatus(t, rec, http.StatusOK)
}

func TestHomeOfMetaIsTheHomeOfTheLayout(t *testing.T) {
	layout := newLayout(t)
	h := newHarnessIn(t, layout)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	var meta apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Home != layout.Home || !filepath.IsAbs(meta.Home) {
		t.Errorf("home = %q, want %q", meta.Home, layout.Home)
	}
}

// requestWithBody is request with a JSON body, or with no body when body is
// empty.
func requestWithBody(method, path, body string, changes ...func(*http.Request)) *http.Request {
	if body != "" {
		changes = append(changes, withJSON(body))
	}
	return request(method, path, changes...)
}

// wantSuccess fails the test when the answer does not have a 2xx status.
func wantSuccess(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("status = %d, want a 2xx status; body %s", rec.Code, rec.Body.String())
	}
}

// TestTheMetaHasTheNetworkURLsAndTheFingerprint: the meta answer gives the
// https addresses of the network and the fingerprint of the authority. Loopback
// mode gives an empty list and an empty fingerprint.
func TestTheMetaHasTheNetworkURLsAndTheFingerprint(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token), withRemote(testLocal)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://192.168.1.20:7776/"}
	if !reflect.DeepEqual(got.NetworkURLs, want) {
		t.Errorf("network_urls = %q, want %q", got.NetworkURLs, want)
	}
	if got.CertificateFingerprint != testAuthorityFingerprint {
		t.Errorf("certificate_fingerprint = %q, want %q", got.CertificateFingerprint, testAuthorityFingerprint)
	}

	loopback := newHarness(t)
	rec = loopback.serve(request(http.MethodGet, "/api/v1/meta", withBearer(loopback.token)))
	wantStatus(t, rec, http.StatusOK)
	var local apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &local); err != nil {
		t.Fatal(err)
	}
	if len(local.NetworkURLs) != 0 || local.CertificateFingerprint != "" {
		t.Errorf("loopback meta has network_urls %q and fingerprint %q, want none", local.NetworkURLs, local.CertificateFingerprint)
	}
}
