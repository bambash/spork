package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

const (
	testIterations = 1000
	testPassword   = "an invented test password"
	wrongPassword  = "not the invented password"
)

// fastPasswords lowers the iteration counts of the server under test.
func fastPasswords(h *harness) {
	h.srv.auth.passwords.dummy.Iterations = testIterations
	h.srv.auth.passwords.iterations = testIterations
}

// setPassword writes a password file, as the command line does.
func setPassword(t *testing.T, h *harness, pw string) {
	t.Helper()
	record, err := password.Hash(pw, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := password.Write(h.layout.WorkbenchPasswordFile(), record); err != nil {
		t.Fatal(err)
	}
	h.srv.auth.passwords.forget()
}

// passwordRequest builds a request of a password route with the headers that
// a browser adds to a request of a page of the server.
func passwordRequest(method, pw string, changes ...func(*http.Request)) *http.Request {
	body, err := json.Marshal(apitypes.PasswordRequest{Password: pw})
	if err != nil {
		panic(err)
	}
	all := []func(*http.Request){
		withJSON(string(body)),
		withHeader("Origin", testOrigin),
		withHeader("Sec-Fetch-Site", "same-origin"),
	}
	req := request(method, "/api/v1/auth/password", append(all, changes...)...)
	// A page of the workbench over TLS sends its https origin.
	if req.TLS != nil && req.Header.Get("Origin") == testOrigin {
		req.Header.Set("Origin", "https://"+testHost)
	}
	return req
}

// signInWith signs in with the password and returns the answer.
func (h *harness) signInWith(pw string, changes ...func(*http.Request)) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.serve(passwordRequest(http.MethodPost, pw, changes...))
}

func TestPasswordSignInGivesASession(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	rec := h.signInWith(testPassword)
	wantStatus(t, rec, http.StatusOK)
	var session apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.Token == "" {
		t.Fatal("the sign-in gave no token")
	}
	wantSignedIn(t, h, withBearer(h.credential(session.Token, h.host)))

	id := sessionID(proof.SessionID(proof.SessionDigest(session.Token)))
	if network, _ := h.srv.auth.sessions.madeBy(id); network {
		t.Error("a sign-in from this machine made a session of the network")
	}
}

func TestAWrongPasswordGetsNoSession(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	rec := h.signInWith(wrongPassword)
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodePasswordRefused)
	wantBearerChallenge(t, rec)
	if strings.Contains(rec.Body.String(), `"token"`) {
		t.Errorf("the refused sign-in answers with a token: %s", rec.Body.String())
	}
	if got := h.sessionCount(); got != 0 {
		t.Errorf("the refused sign-in left %d sessions, want none", got)
	}
}

func TestSignInWithoutAPasswordIsRefusedAsAWrongOne(t *testing.T) {
	none := newHarness(t)
	fastPasswords(none)
	calls := 0
	none.srv.auth.passwords.verify = func(password.Record, string) bool {
		calls++
		return false
	}
	set := newHarness(t)
	fastPasswords(set)
	setPassword(t, set, testPassword)

	a := none.signInWith(wrongPassword)
	b := set.signInWith(wrongPassword)
	if a.Code != b.Code || a.Body.String() != b.Body.String() || a.Header().Get("WWW-Authenticate") != b.Header().Get("WWW-Authenticate") {
		t.Errorf("without a password the answer differs: %d %s, with a password %d %s", a.Code, a.Body.String(), b.Code, b.Body.String())
	}
	if calls != 1 {
		t.Errorf("the check without a password ran %d times, want once", calls)
	}
}

func TestWrongPasswordsAreLimited(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	for range 5 {
		wantError(t, h.signInWith(wrongPassword), http.StatusUnauthorized, apitypes.CodePasswordRefused)
	}
	rec := h.signInWith(wrongPassword)
	info := wantError(t, rec, http.StatusTooManyRequests, apitypes.CodeTooManyTries)
	if info.Detail[apitypes.RetryAfterDetail] != float64(60) {
		t.Errorf("retry_after = %v, want 60", info.Detail[apitypes.RetryAfterDetail])
	}
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}
	wantError(t, h.signInWith(testPassword), http.StatusTooManyRequests, apitypes.CodeTooManyTries)

	h.clock.Advance(30 * time.Second)
	info = wantError(t, h.signInWith(testPassword), http.StatusTooManyRequests, apitypes.CodeTooManyTries)
	if info.Detail[apitypes.RetryAfterDetail] != float64(30) {
		t.Errorf("retry_after after 30 seconds = %v, want 30", info.Detail[apitypes.RetryAfterDetail])
	}

	h.clock.Advance(30 * time.Second)
	wantStatus(t, h.signInWith(testPassword), http.StatusOK)
}

func TestARightPasswordDoesNotUseATry(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	for range 4 {
		wantError(t, h.signInWith(wrongPassword), http.StatusUnauthorized, apitypes.CodePasswordRefused)
	}
	wantStatus(t, h.signInWith(testPassword), http.StatusOK)
	wantError(t, h.signInWith(wrongPassword), http.StatusUnauthorized, apitypes.CodePasswordRefused)
	wantError(t, h.signInWith(wrongPassword), http.StatusTooManyRequests, apitypes.CodeTooManyTries)
}

func TestOneHashRunsAtATime(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	var active, most int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	h.srv.auth.passwords.verify = func(password.Record, string) bool {
		n := atomic.AddInt32(&active, 1)
		for {
			m := atomic.LoadInt32(&most)
			if n <= m || atomic.CompareAndSwapInt32(&most, m, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		atomic.AddInt32(&active, -1)
		return false
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.srv.Handler().ServeHTTP(httptest.NewRecorder(), passwordRequest(http.MethodPost, wrongPassword))
		}()
	}
	<-entered
	time.Sleep(50 * time.Millisecond)
	if len(entered) != 0 {
		t.Fatal("a second hash started while the first ran")
	}
	release <- struct{}{}
	<-entered
	release <- struct{}{}
	wg.Wait()
	if got := atomic.LoadInt32(&most); got != 1 {
		t.Errorf("most hashes at once = %d, want 1", got)
	}
}

func TestACallerThatLeavesWhileAHashRunsGetsNoSession(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	h.srv.auth.passwords.work <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := h.serve(passwordRequest(http.MethodPost, testPassword).WithContext(ctx))
	wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeBusy)
	<-h.srv.auth.passwords.work

	if got := h.sessionCount(); got != 0 {
		t.Errorf("the caller that left got %d sessions, want none", got)
	}
}

func TestSignInBodyBounds(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	post := func(body string) *httptest.ResponseRecorder {
		return h.serve(request(http.MethodPost, "/api/v1/auth/password", withJSON(body),
			withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin")))
	}

	info := wantError(t, post(`{"password":""}`), http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if info.Detail["field"] != apitypes.PasswordField {
		t.Errorf("field = %v, want %q", info.Detail["field"], apitypes.PasswordField)
	}
	wantError(t, post(`{"password":"`+strings.Repeat("a", 257)+`"}`), http.StatusBadRequest, apitypes.CodeInvalidRequest)
	wantError(t, post(`{"password":1}`), http.StatusBadRequest, apitypes.CodeInvalidJSON)
	wantError(t, post(`{"password":"x","more":1}`), http.StatusBadRequest, apitypes.CodeInvalidJSON)
	wantStatus(t, h.serve(request(http.MethodPost, "/api/v1/auth/password",
		withBody("application/x-www-form-urlencoded", "password=x"),
		withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin"))), http.StatusUnsupportedMediaType)

	wantStatus(t, h.signInWith(testPassword), http.StatusOK)
}

func TestPasswordSignInPassesTheRequestChecks(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	wantError(t, h.signInWith(testPassword, withHeader("Origin", "https://attacker.example")),
		http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	wantError(t, h.signInWith(testPassword, withHost("attacker.example:7776")),
		http.StatusForbidden, apitypes.CodeForbiddenHost)
	wantError(t, h.signInWith(testPassword, withHeader("Sec-Fetch-Site", "cross-site")),
		http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

func TestThePasswordIsInNoLogAndNoAnswer(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	const tiny = "pw-xq7-tiny"
	const changed = "another invented password"

	var answers strings.Builder
	record := func(rec *httptest.ResponseRecorder) { answers.WriteString(rec.Body.String()) }

	record(h.signInWith(testPassword, withRemote(testRemote), withTLS()))
	record(h.signInWith(wrongPassword, withRemote(testRemote), withTLS()))
	record(h.signInWith(tiny, withRemote(testRemote), withTLS()))
	local := h.signInFrom("127.0.0.1:4000")
	record(h.serve(passwordRequest(http.MethodPut, changed, withBearer(local), withRemote("127.0.0.1:4000"))))
	record(h.serve(passwordRequest(http.MethodPut, tiny, withBearer(local), withRemote("127.0.0.1:4000"))))

	for _, secret := range []string{testPassword, wrongPassword, tiny, changed} {
		if strings.Contains(answers.String(), secret) {
			t.Errorf("an answer holds the password %q", secret)
		}
		if strings.Contains(h.logs.String(), secret) {
			t.Errorf("the log holds the password %q", secret)
		}
	}
	if !strings.Contains(h.logs.String(), "192.0.2.50") {
		t.Errorf("the log does not name the address of the sign-in:\n%s", h.logs.String())
	}
}

func TestPingSaysWhetherPasswordSignInIsOn(t *testing.T) {
	h := newHarness(t)
	ping := func() map[string]any {
		t.Helper()
		rec := h.serve(request(http.MethodGet, "/api/v1/ping"))
		wantStatus(t, rec, http.StatusOK)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, ok := ping()["password_sign_in"]; ok {
		t.Error("the ping names password sign-in without a password")
	}
	setPassword(t, h, testPassword)
	if got := ping()["password_sign_in"]; got != true {
		t.Errorf("password_sign_in = %v, want true", got)
	}
	if err := os.WriteFile(h.layout.WorkbenchPasswordFile(), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.auth.passwords.forget()
	if _, ok := ping()["password_sign_in"]; ok {
		t.Error("the ping names password sign-in for a file that cannot be used")
	}
}

func TestSessionsRememberWhereTheyWereMade(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	setPassword(t, h, testPassword)

	// Two sessions of the network: one by a code, one by the password.
	byCode := h.signInTokenFrom(testRemote)
	rec := h.signInWith(testPassword, withRemote(testRemote), withTLS())
	wantStatus(t, rec, http.StatusOK)
	var byPassword apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &byPassword); err != nil {
		t.Fatal(err)
	}
	// Two sessions of this machine: loopback, and the machine's own address.
	h.signInFrom("127.0.0.1:4000")
	h.signInFrom("192.168.1.20:4000")

	var file struct {
		Sessions []struct {
			Network bool `json:"network"`
		} `json:"sessions"`
	}
	raw, err := os.ReadFile(h.sessionsPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	trues := 0
	for _, s := range file.Sessions {
		if s.Network {
			trues++
		}
	}
	if trues != 2 {
		t.Errorf("the session file holds %d sessions of the network, want 2", trues)
	}

	// A daemon that starts again on the same home keeps where a session was made.
	later := newHarnessIn(t, h.layout, onEveryAddress(m))
	wantError(t, later.serveBelowTransport(passwordRequest(http.MethodPut, testPassword, withBearer(later.credential(byCode, later.host)), withRemote(testRemote))),
		http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	wantError(t, later.serveBelowTransport(passwordRequest(http.MethodPut, testPassword, withBearer(later.credential(byPassword.Token, later.host)), withRemote(testRemote))),
		http.StatusForbidden, apitypes.CodeLocalSessionRequired)
}

func TestANetworkSessionCannotChangeTheAddressOrThePassword(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	network := h.signInFrom(testRemote)

	control := request(http.MethodPut, "/api/v1/settings/control", withBearer(network), withRemote(testRemote),
		withJSON(`{"host":"127.0.0.1","port":7780}`))
	wantError(t, h.serveBelowTransport(control), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	wantError(t, h.serveBelowTransport(passwordRequest(http.MethodPut, testPassword, withBearer(network), withRemote(testRemote))),
		http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	wantError(t, h.serveBelowTransport(request(http.MethodDelete, "/api/v1/auth/password", withBearer(network), withRemote(testRemote))),
		http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	if _, err := os.Stat(h.layout.WorkbenchPasswordFile()); err == nil {
		t.Error("a network session wrote the password file")
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Control.Port != config.Default().Control.Port {
		t.Errorf("a network session changed the control port to %d", cfg.Control.Port)
	}
	wantStatus(t, h.serveBelowTransport(request(http.MethodPost, "/api/v1/daemon/stop", withBearer(network), withRemote(testRemote))),
		http.StatusAccepted)
}

func TestASessionOfThisMachineChangesTheAddressAndThePassword(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	tokens := []string{h.signInFrom("127.0.0.1:4000"), h.signInFrom("192.168.1.20:4000"), h.token}
	for _, token := range tokens {
		control := request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote("127.0.0.1:4000"),
			withJSON(`{"host":"127.0.0.1","port":7776}`))
		wantStatus(t, h.serve(control), http.StatusOK)
		wantStatus(t, h.serve(passwordRequest(http.MethodPut, testPassword, withBearer(token), withRemote("127.0.0.1:4000"))), http.StatusNoContent)
		wantStatus(t, h.serve(request(http.MethodDelete, "/api/v1/auth/password", withBearer(token), withRemote("127.0.0.1:4000"))), http.StatusNoContent)
	}
}

func TestSettingThePasswordEndsTheNetworkSessions(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	wantStatus(t, h.serve(passwordRequest(http.MethodPut, testPassword, withBearer(local), withRemote("127.0.0.1:4000"))), http.StatusNoContent)
	wantSignedOut(t, h, withBearer(network))
	wantSignedIn(t, h, withBearer(local))

	rec := h.signInWith(testPassword, withRemote(testRemote), withTLS())
	wantStatus(t, rec, http.StatusOK)
	var second apitypes.SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.serve(request(http.MethodDelete, "/api/v1/auth/password", withBearer(local), withRemote("127.0.0.1:4000"))), http.StatusNoContent)
	wantSignedOut(t, h, withBearer(h.credential(second.Token, h.host)))
	wantSignedIn(t, h, withBearer(local))
}

func TestAPasswordChangedOnDiskEndsTheNetworkSessions(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	setPassword(t, h, testPassword)
	var network apitypes.SessionResponse
	if err := json.Unmarshal(h.signInWith(testPassword, withRemote(testRemote), withTLS()).Body.Bytes(), &network); err != nil {
		t.Fatal(err)
	}
	local := h.signInFrom("127.0.0.1:4000")

	record, err := password.Hash("another invented password", testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := password.Write(h.layout.WorkbenchPasswordFile(), record); err != nil {
		t.Fatal(err)
	}
	wantSignedIn(t, h, withBearer(h.credential(network.Token, h.host)))
	h.clock.Advance(3 * time.Second)
	wantSignedOut(t, h, withBearer(h.credential(network.Token, h.host)))
	wantSignedIn(t, h, withBearer(local))
}

func TestASignInThatRacesAPasswordChangeGetsNoSession(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	// The hash of password A is held until the file holds password B.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	real := h.srv.auth.passwords.verify
	h.srv.auth.passwords.verify = func(record password.Record, candidate string) bool {
		entered <- struct{}{}
		<-release
		return real(record, candidate)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(rec, passwordRequest(http.MethodPost, testPassword))
		done <- rec
	}()
	<-entered
	record, err := password.Hash("another invented password", testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := password.Write(h.layout.WorkbenchPasswordFile(), record); err != nil {
		t.Fatal(err)
	}
	close(release)
	rec := <-done

	wantError(t, rec, http.StatusUnauthorized, apitypes.CodePasswordRefused)
	if got := h.sessionCount(); got != 0 {
		t.Errorf("the sign-in that raced the change left %d sessions, want none", got)
	}
}

func TestParallelWrongPasswordsStayUnderTheLimit(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)

	const n = 20
	codes := make([]int, n)
	bodies := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.srv.Handler().ServeHTTP(rec, passwordRequest(http.MethodPost, wrongPassword))
			codes[i] = rec.Code
			bodies[i] = rec.Body.String()
		}()
	}
	wg.Wait()

	refused, spent := 0, 0
	for i := range n {
		switch {
		case codes[i] == http.StatusUnauthorized && strings.Contains(bodies[i], apitypes.CodePasswordRefused):
			refused++
		case codes[i] == http.StatusTooManyRequests && strings.Contains(bodies[i], apitypes.CodeTooManyTries):
			spent++
		default:
			t.Errorf("answer %d: status %d, body %s", i, codes[i], bodies[i])
		}
	}
	if refused != 5 || spent != 15 {
		t.Errorf("%d refused and %d limited, want 5 refused and 15 limited", refused, spent)
	}
}

func TestSetPasswordRules(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	rec := h.serve(passwordRequest(http.MethodPut, "short", withBearer(h.token)))
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodePasswordInvalid)
	if info.Detail["field"] != apitypes.PasswordField || !strings.Contains(info.Message, "12") {
		t.Errorf("the refusal = %+v, want the field password and the number 12 in the message", info)
	}
	wantStatus(t, h.serve(passwordRequest(http.MethodPut, testPassword, withBearer(h.token))), http.StatusNoContent)
	record, err := password.Read(h.layout.WorkbenchPasswordFile())
	if err != nil {
		t.Fatal(err)
	}
	if !record.Verify(testPassword) {
		t.Error("the saved password does not verify")
	}
}

// unreadPasswordFile is the error of a password file that another program
// holds. It names the file as Spork names it, and holds no path.
func unreadPasswordFile() error {
	return &store.NotReadError{File: filepath.Join("run", "password.json"), Err: errors.New("the file is in use")}
}

// holdPasswordFile makes both reads of the password gate fail, as a file that
// another program holds does, for as long as the returned flag is set.
func holdPasswordFile(h *harness) *atomic.Bool {
	held := &atomic.Bool{}
	g := h.srv.auth.passwords
	read, readOnce := g.read, g.readOnce
	g.read = func(path string) (password.Record, error) {
		if held.Load() {
			return password.Record{}, unreadPasswordFile()
		}
		return read(path)
	}
	g.readOnce = func(path string) (password.Record, error) {
		if held.Load() {
			return password.Record{}, unreadPasswordFile()
		}
		return readOnce(path)
	}
	return held
}

// sessionIDOf returns the public ID of a session token.
func sessionIDOf(token string) sessionID {
	return sessionID(proof.SessionID(proof.SessionDigest(token)))
}

// lastUseOf returns the last use of the session with the ID.
func lastUseOf(t *testing.T, h *harness, id sessionID) time.Time {
	t.Helper()
	list := h.srv.auth.sessions
	list.mu.Lock()
	defer list.mu.Unlock()
	for i := range list.list {
		if list.list[i].id == id {
			return list.list[i].lastUsed
		}
	}
	t.Fatalf("the session %s is not in the list", id)
	return time.Time{}
}

// readText returns the content of a file of the home folder.
func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// metaRequest is a GET of the meta route with the bearer credential.
func metaRequest(h *harness, bearer string, changes ...func(*http.Request)) *http.Request {
	all := append([]func(*http.Request){withHost(h.host), withBearer(bearer)}, changes...)
	return request(http.MethodGet, "/api/v1/meta", all...)
}

// stateUnreadableFile checks the answer of a file that cannot be read: its
// code, the file in the home folder that the detail names, and no path of the
// home folder in the answer.
func stateUnreadableFile(t *testing.T, h *harness, rec *httptest.ResponseRecorder, file string) {
	t.Helper()
	info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
	if got := info.Detail["file"]; got != file {
		t.Errorf("detail file = %v, want %s", got, file)
	}
	if strings.Contains(rec.Body.String(), h.layout.Home) {
		t.Errorf("the answer holds the home folder: %s", rec.Body.String())
	}
}

func TestAnUnreadPasswordEndsNoSession(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	token := h.signInTokenFrom(testRemote)
	network := func() *http.Request {
		return metaRequest(h, h.credential(token, h.host), withRemote(testRemote), withTLS())
	}
	before := readText(t, h.sessionsPath())

	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)
	stateUnreadableFile(t, h, h.serve(network()), filepath.Join("run", "password.json"))
	if got := readText(t, h.sessionsPath()); got != before {
		t.Error("the session file changed while the password file cannot be read")
	}

	held.Store(false)
	h.clock.Advance(stampLife + time.Second)
	wantStatus(t, h.serve(network()), http.StatusOK)
}

// A password that the command line changes while the file is unread ends the
// sessions of the network, once the file can be read again.
func TestAPasswordChangedWhileUnreadEndsTheSession(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	token := h.signInTokenFrom(testRemote)
	network := func() *http.Request {
		return metaRequest(h, h.credential(token, h.host), withRemote(testRemote), withTLS())
	}

	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)
	stateUnreadableFile(t, h, h.serve(network()), filepath.Join("run", "password.json"))

	// The command line sets another password while the file is held.
	setPassword(t, h, "another invented test password")
	stateUnreadableFile(t, h, h.serve(network()), filepath.Join("run", "password.json"))

	held.Store(false)
	h.clock.Advance(stampLife + time.Second)
	wantError(t, h.serve(network()), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if got := len(readSessionFile(t, h.layout).Sessions); got != 0 {
		t.Errorf("the session file holds %d sessions after the password changed, want none", got)
	}
}

// A wrong login code reads no password file, while the file is unread, and it
// gets the answer that it always got.
func TestAWrongLoginCodeReadsNoPasswordFile(t *testing.T) {
	h, _ := newNetworkHarness(t)
	held := holdPasswordFile(h)
	held.Store(true)
	g := h.srv.auth.passwords
	read := g.read
	reads := 0
	g.read = func(path string) (password.Record, error) {
		reads++
		return read(path)
	}

	wantError(t, h.serve(tradeRequest("not-a-login-code", withRemote(testRemote), withTLS())),
		http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	if reads != 0 {
		t.Errorf("the password file was read %d times for a wrong login code, want none", reads)
	}
}

func TestAnUnreadPasswordRefusesTheNetworkOnly(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	networkToken := h.signInTokenFrom(testRemote)
	local := h.signIn()

	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)
	wantStatus(t, h.serve(metaRequest(h, h.token, withRemote(testLocal))), http.StatusOK)
	wantStatus(t, h.serve(metaRequest(h, local, withRemote(testLocal))), http.StatusOK)
	wantError(t, h.serve(metaRequest(h, "not-a-credential", withRemote(testLocal))), http.StatusUnauthorized, apitypes.CodeUnauthorized)

	id := sessionIDOf(networkToken)
	before := lastUseOf(t, h, id)
	h.clock.Advance(time.Minute)
	stateUnreadableFile(t, h, h.serve(metaRequest(h, h.credential(networkToken, h.host), withRemote(testRemote), withTLS())),
		filepath.Join("run", "password.json"))
	if got := lastUseOf(t, h, id); !got.Equal(before) {
		t.Errorf("the last use moved to %v while the session waits; want %v", got, before)
	}
}

func TestASignInWhileThePasswordIsUnread(t *testing.T) {
	h := newHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	g := h.srv.auth.passwords
	real := g.verify
	verifies := 0
	g.verify = func(record password.Record, candidate string) bool {
		verifies++
		return real(record, candidate)
	}
	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)

	for range 6 {
		stateUnreadableFile(t, h, h.signInWith(wrongPassword), filepath.Join("run", "password.json"))
	}
	if verifies != 0 {
		t.Errorf("the password was compared %d times while the file cannot be read, want none", verifies)
	}
	g.mu.Lock()
	tries := g.tries
	g.mu.Unlock()
	if tries != 0 {
		t.Errorf("the tries of the limit = %d while the file cannot be read, want 0", tries)
	}

	// Only the stored stamp fails: the check reads the file, then the stamp
	// is read again after the password was compared.
	held.Store(false)
	read := g.read
	reads := 0
	g.read = func(path string) (password.Record, error) {
		reads++
		if reads > 1 {
			return password.Record{}, unreadPasswordFile()
		}
		return read(path)
	}
	h.clock.Advance(stampLife + time.Second)
	stateUnreadableFile(t, h, h.signInWith(testPassword), filepath.Join("run", "password.json"))
	g.read = read
	g.mu.Lock()
	tries = g.tries
	g.mu.Unlock()
	if tries != 0 {
		t.Errorf("the tries of the limit = %d after the stored stamp failed, want 0", tries)
	}

	wantStatus(t, h.signInWith(testPassword), http.StatusOK)
}

func TestALoginCodeStaysWhileThePasswordIsUnread(t *testing.T) {
	h, _ := newNetworkHarness(t)
	held := holdPasswordFile(h)
	held.Store(true)

	code := h.nonce().Nonce
	stateUnreadableFile(t, h, h.serve(tradeRequest(code, withRemote(testRemote), withTLS())), filepath.Join("run", "password.json"))
	// A wrong code gets the answer of a wrong code, as it always did.
	wantError(t, h.serve(tradeRequest("not-a-login-code", withRemote(testRemote), withTLS())),
		http.StatusUnauthorized, apitypes.CodeInvalidLoginCode)
	// This machine signs in at once.
	h.trade(h.nonce().Nonce)

	held.Store(false)
	wantStatus(t, h.serve(tradeRequest(code, withRemote(testRemote), withTLS())), http.StatusOK)
}

func TestADamagedPasswordEndsTheSessionsOfTheNetwork(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	token := h.signInTokenFrom(testRemote)
	network := func() *http.Request {
		return metaRequest(h, h.credential(token, h.host), withRemote(testRemote), withTLS())
	}
	wantStatus(t, h.serve(network()), http.StatusOK)

	// A file that does not decode counts as no password: the session ends,
	// and the file stays as it is.
	damaged := "this is not a password record"
	if err := os.WriteFile(h.layout.WorkbenchPasswordFile(), []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.auth.passwords.forget()
	h.clock.Advance(stampLife + time.Second)
	wantError(t, h.serve(network()), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if got := readText(t, h.layout.WorkbenchPasswordFile()); got != damaged {
		t.Errorf("the damaged password file changed: %q", got)
	}
}

func TestTheStampMakesOneTry(t *testing.T) {
	h := newHarness(t)
	g := h.srv.auth.passwords
	onces, plains := 0, 0
	g.readOnce = func(string) (password.Record, error) {
		onces++
		return password.Record{}, unreadPasswordFile()
	}
	g.read = func(string) (password.Record, error) {
		plains++
		return password.Record{}, unreadPasswordFile()
	}
	g.forget()

	if s := g.stamp(); s.unread == nil {
		t.Fatal("the stamp of an unread file has no unread error")
	}
	g.stamp()
	if onces != 1 {
		t.Fatalf("tries = %d at once, want 1", onces)
	}
	h.clock.Advance(100 * time.Millisecond)
	g.stamp()
	if onces != 1 {
		t.Errorf("tries = %d within 250 ms, want 1", onces)
	}
	h.clock.Advance(200 * time.Millisecond)
	g.stamp()
	if onces != 2 {
		t.Errorf("tries = %d after 250 ms, want 2", onces)
	}
	if plains != 0 {
		t.Errorf("the stamp waited for the file %d times, want none", plains)
	}
}
