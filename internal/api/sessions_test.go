package api

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
)

const day = 24 * time.Hour

// savedSessions is the form of the session file, written out: a change of
// the file must be meant.
type savedSessions struct {
	Version  int            `json:"version"`
	Sessions []savedSession `json:"sessions"`
}

type savedSession struct {
	Digest     string    `json:"digest"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Network    bool      `json:"network,omitempty"`
	TLS        bool      `json:"tls,omitempty"`
	// PasswordStamp is the stamp of the workbench password of a session of
	// the network.
	PasswordStamp string `json:"password_stamp,omitempty"`
}

// readSessionFile reads the session file of a home. A field that the form
// does not have fails the test.
func readSessionFile(t *testing.T, layout config.Layout) savedSessions {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(layout.RunDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("read the session file: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var file savedSessions
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("the session file does not have the known form: %v; file: %s", err, data)
	}
	if file.Version != 1 {
		t.Errorf("the session file has the version %d, want 1", file.Version)
	}
	if file.Sessions == nil {
		t.Errorf("the session file has no list of sessions: %s", data)
	}
	return file
}

// writeSessionFile writes a session file by hand, as an earlier daemon left
// it.
func writeSessionFile(t *testing.T, layout config.Layout, file savedSessions) {
	t.Helper()
	if file.Sessions == nil {
		file.Sessions = []savedSession{}
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layout.RunDir(), "sessions.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// digestOf returns the digest under which the session file holds a session
// token.
func digestOf(sessionToken string) string {
	sum := sha256.Sum256([]byte(sessionToken))
	return hex.EncodeToString(sum[:])
}

// savedAs returns the entry of the session file for a session token, or for a
// credential of the session. A credential holds the public ID of its session,
// and the ID is computed from the digest in the file.
func savedAs(t *testing.T, layout config.Layout, sessionToken string) (savedSession, bool) {
	t.Helper()
	id, _, isCredential := proof.SplitCredential(sessionToken)
	for _, entry := range readSessionFile(t, layout).Sessions {
		if !isCredential {
			if entry.Digest == digestOf(sessionToken) {
				return entry, true
			}
			continue
		}
		raw, err := hex.DecodeString(entry.Digest)
		if err == nil && len(raw) == sha256.Size && proof.SessionID([sha256.Size]byte(raw)) == id {
			return entry, true
		}
	}
	return savedSession{}, false
}

// newHarnessAt builds a server on a home that exists, with a clock that
// reads the given time: a daemon that starts later.
func newHarnessAt(t *testing.T, layout config.Layout, now time.Time, changes ...func(*Options)) *harness {
	t.Helper()
	clock := &fakeClock{now: now}
	all := append([]func(*Options){func(o *Options) { o.Now = clock.Now }}, changes...)
	h := newHarnessIn(t, layout, all...)
	h.clock = clock
	return h
}

// layoutWithToken returns a new home that holds an admin token file, as a
// daemon left it. A server on a home without one makes a new token, and
// then does not read the session file.
func layoutWithToken(t *testing.T) config.Layout {
	t.Helper()
	layout := newLayout(t)
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if err := os.WriteFile(layout.AdminTokenFile(), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return layout
}

// quiet is a logger for a server whose log no test reads.
func quiet() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// blockSessionFile puts a folder that is not empty in the place of the
// session file, so the file can be neither written nor removed.
func blockSessionFile(t *testing.T, layout config.Layout) {
	t.Helper()
	path := filepath.Join(layout.RunDir(), "sessions.json")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// use sends one request with the session token and reports whether the
// server took the token.
func (h *harness) use(sessionToken string) bool {
	h.t.Helper()
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(sessionToken), withHost(h.host)))
	switch rec.Code {
	case http.StatusOK:
		return true
	case http.StatusUnauthorized:
		return false
	}
	h.t.Fatalf("a request with a session token got the status %d: %s", rec.Code, rec.Body.String())
	return false
}

// A session token opens the routes of the workbench, and it does not open
// the route that makes login codes: a session cannot make itself a new
// session, so it ends when its time is over.
func TestSessionTokenWorksAndTheAdminOnlyRouteRefusesIt(t *testing.T) {
	h := newHarness(t)
	made := h.clock.Now()
	answer := h.trade(h.nonce().Nonce)

	raw, err := base64.RawURLEncoding.Strict().DecodeString(answer.Token)
	if err != nil || len(raw) != 32 || len(answer.Token) != 43 {
		t.Fatalf("the session token is not 32 bytes in base64url without padding: %v", err)
	}
	if answer.Token == h.token {
		t.Fatal("the session token is the admin token")
	}
	// The answer names the latest end of the session.
	if want := made.Add(90 * day); !answer.ExpiresAt.Equal(want) {
		t.Errorf("expires_at = %v, want 90 days after the sign-in, %v", answer.ExpiresAt, want)
	}

	credential := h.credential(answer.Token, h.host)
	wantSignedIn(t, h, withBearer(credential))
	wantSignedIn(t, h, withBearer(credential), withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin"))
	rec := h.serve(request(http.MethodPost, "/api/v1/daemon/stop", withBearer(credential), withHeader("Origin", testOrigin)))
	wantStatus(t, rec, http.StatusAccepted)

	rec = h.serve(request(http.MethodPost, "/api/v1/auth/nonce", withBearer(credential), withHeader("Origin", testOrigin)))
	info := wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantBearerChallenge(t, rec)
	if !strings.Contains(info.Message, "admin token") {
		t.Errorf("message = %q, want it to name the admin token", info.Message)
	}
	if strings.Contains(rec.Body.String(), `"nonce"`) {
		t.Errorf("a session token got a login code: %s", rec.Body.String())
	}
	if got := len(h.srv.auth.nonces); got != 0 {
		t.Errorf("%d login codes wait after the refused request, want 0", got)
	}
}

// Two sign-ins are two sessions with two tokens.
func TestEverySignInGetsItsOwnSession(t *testing.T) {
	h := newHarness(t)
	first, second := h.signIn(), h.signIn()
	if first == second {
		t.Fatal("two sign-ins got the same session token")
	}
	if publicID(first) == publicID(second) {
		t.Fatal("two sessions have the same public ID")
	}
	if got := h.sessionCount(); got != 2 {
		t.Errorf("the server holds %d sessions, want 2", got)
	}
}

func TestSigningOutEndsThatSessionAndNoOther(t *testing.T) {
	h := newHarness(t)
	firstToken, secondToken, thirdToken := h.signInToken(), h.signInToken(), h.signInToken()
	first, second, third := h.credential(firstToken, h.host), h.credential(secondToken, h.host), h.credential(thirdToken, h.host)

	rec := h.serve(logout(second, "", withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin")))
	wantStatus(t, rec, http.StatusNoContent)
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want none", rec.Body.String())
	}

	wantSignedOut(t, h, withBearer(second))
	wantSignedIn(t, h, withBearer(first))
	wantSignedIn(t, h, withBearer(third))
	wantSignedIn(t, h, withBearer(h.token))
	if got := h.sessionCount(); got != 2 {
		t.Errorf("the server holds %d sessions, want 2", got)
	}

	// The session file follows: a later daemon does not bring the session
	// back.
	if _, saved := savedAs(t, h.layout, second); saved {
		t.Error("the session file still holds the session that signed out")
	}
	later := newHarnessIn(t, h.layout)
	wantSignedOut(t, later, withBearer(second))
	wantSignedIn(t, later, withBearer(later.credential(firstToken, later.host)))

	// A token that has signed out cannot sign out again, or do anything.
	rec = h.serve(logout(second, ""))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

func TestSignOut(t *testing.T) {
	// Each case starts with two sessions, and names the tokens that still
	// work afterwards.
	const (
		firstSession  = "the first session"
		secondSession = "the second session"
		adminToken    = "the admin token"
		nothing       = "nothing"
	)
	tests := []struct {
		name       string
		by         string
		body       string
		wantStatus int
		wantCode   string
		wantAlive  []string
	}{
		{"a session signs out", firstSession, "", 204, "", []string{secondSession}},
		{"a session signs out with an empty object", firstSession, `{}`, 204, "", []string{secondSession}},
		{"a session signs out with a body of white space", firstSession, " \r\n\t", 204, "", []string{secondSession}},
		{"a session signs out and says that it means itself", firstSession, `{"all":false}`, 204, "", []string{secondSession}},
		{"the admin token ends every session", adminToken, `{"all":true}`, 204, "", nil},

		{"a session asks to end every session", firstSession, `{"all":true}`, 401, apitypes.CodeUnauthorized, []string{firstSession, secondSession}},
		{"the admin token names no session", adminToken, "", 400, apitypes.CodeInvalidRequest, []string{firstSession, secondSession}},
		{"the admin token with an empty object", adminToken, `{}`, 400, apitypes.CodeInvalidRequest, []string{firstSession, secondSession}},
		{"the admin token says that it means itself", adminToken, `{"all":false}`, 400, apitypes.CodeInvalidRequest, []string{firstSession, secondSession}},
		{"no sign-in", nothing, "", 401, apitypes.CodeUnauthorized, []string{firstSession, secondSession}},
		{"no sign-in and a wish for all", nothing, `{"all":true}`, 401, apitypes.CodeUnauthorized, []string{firstSession, secondSession}},
		{"a field that the route does not know", firstSession, `{"everyone":true}`, 400, apitypes.CodeInvalidJSON, []string{firstSession, secondSession}},
		{"a value of the wrong type", adminToken, `{"all":"yes"}`, 400, apitypes.CodeInvalidJSON, []string{firstSession, secondSession}},
		{"a body that is not JSON", firstSession, `all=true`, 400, apitypes.CodeInvalidJSON, []string{firstSession, secondSession}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			tokens := map[string]string{firstSession: h.signIn(), secondSession: h.signIn(), adminToken: h.token}

			var changes []func(*http.Request)
			if tt.by != nothing {
				changes = append(changes, withBearer(tokens[tt.by]))
			}
			if tt.body != "" {
				changes = append(changes, withJSON(tt.body))
			}
			rec := h.serve(request(http.MethodPost, "/api/v1/auth/logout", changes...))
			if tt.wantCode == "" {
				wantStatus(t, rec, tt.wantStatus)
			} else {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			}

			alive := map[string]bool{}
			for _, name := range tt.wantAlive {
				alive[name] = true
			}
			for _, name := range []string{firstSession, secondSession} {
				if got := h.use(tokens[name]); got != alive[name] {
					t.Errorf("%s works afterwards: %v, want %v", name, got, alive[name])
				}
			}
			// The admin token never ends.
			wantSignedIn(t, h, withBearer(h.token))
			if got, want := len(readSessionFile(t, h.layout).Sessions), len(tt.wantAlive); got != want {
				t.Errorf("the session file holds %d sessions, want %d", got, want)
			}
		})
	}
}

// The sign-out is a route that changes something. A page of another site
// cannot sign a workbench out, and a form cannot either.
func TestSignOutIsNotForAPageOfAnotherOrigin(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	requests := map[string]*http.Request{
		"cross-site POST":             logout(sessionToken, "", withHeader("Origin", "https://attacker.example"), withHeader("Sec-Fetch-Site", "cross-site")),
		"another local app":           logout(sessionToken, "", withHeader("Origin", "http://127.0.0.1:5173")),
		"a page under localhost":      logout(sessionToken, "", withHost("localhost:7776"), withHeader("Origin", "http://localhost:7776")),
		"a form post":                 logout(sessionToken, "", withBody("application/x-www-form-urlencoded", "all=true")),
		"a form post with text/plain": logout(h.token, "", withBody("text/plain", `{"all":true}`)),
		"a GET":                       request(http.MethodGet, "/api/v1/auth/logout", withBearer(sessionToken)),
	}
	for name, req := range requests {
		rec := h.serve(req)
		if rec.Code < 400 {
			t.Errorf("%s: status = %d, want an error", name, rec.Code)
		}
	}
	wantSignedIn(t, h, withBearer(sessionToken))
}

// A page that another program served while Spork was stopped can read
// everything that the workbench stored. It can copy the public ID, the
// credential of the old run, and signatures that it makes with the key that it
// read, over a guessed run. None of them opens the daemon of the next run. The
// real workbench asks the ping route for the run and signs in again.
func TestAPageOfAnotherProgramCannotKeepASession(t *testing.T) {
	m := newNetworkMachine()
	first := newHarness(t, onEveryAddress(m))
	token := first.signInToken()
	oldCredential := first.credential(token, first.host)
	id, oldSignature, ok := proof.SplitCredential(oldCredential)
	if !ok {
		t.Fatal("the credential of a session does not split")
	}
	// The key that the page holds: it is derived from the digest, which is
	// what the workbench stored in the key store.
	access, err := proof.AccessKey(proof.SessionDigest(token))
	if err != nil {
		t.Fatal(err)
	}
	guessed := newChallenge(t)
	guessedSignature, ok := access.Prove(guessed, first.host)
	if !ok {
		t.Fatal("the key refuses a challenge")
	}

	// The daemon stops and another program takes the port. The next run
	// makes its own run challenge.
	second := newHarnessIn(t, first.layout, onEveryAddress(m))
	if second.srv.auth.sessions.run == first.srv.auth.sessions.run {
		t.Fatal("the new run has the run challenge of the old one")
	}
	// A signature of the new run for another address that the daemon allows.
	// The request names the loopback address, so the host check fails.
	otherHost := testMachineAddr + ":7776"
	otherHostSignature, ok := access.Prove(second.srv.auth.sessions.run, otherHost)
	if !ok {
		t.Fatal("the key refuses the run challenge")
	}
	copied := map[string]string{
		"the public ID alone":                      id,
		"the credential of the old run":            oldCredential,
		"a signature of this run for another host": id + "." + otherHostSignature,
		"a signature over a guessed run":           id + "." + guessedSignature,
		"a signature over an empty text":           id + "." + signatureOverEmptyText(t, token, second.host),
		"the credential with the admin token":      id + "." + second.token,
		"the session token as a bearer token":      token,
		"the old signature in lower case":          id + "." + strings.ToLower(oldSignature),
	}
	for name, value := range copied {
		t.Run(name, func(t *testing.T) {
			rec := second.serve(request(http.MethodGet, "/api/v1/meta", withBearer(value), withHost(second.host), withRemote(testLocal)))
			wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
		})
	}

	// The real workbench asks for the run, and signs in again without a new
	// sign-in.
	challenge := newChallenge(t)
	ping := pingOf(t, second.serve(pingFor(challenge, id, withHost(second.host), withRemote(testLocal))))
	if ping.Run == "" || ping.SessionProof == "" {
		t.Fatal("the ping of the workbench gives no run")
	}
	credential, ok := proof.SessionCredential(token, ping.Run, second.host)
	if !ok {
		t.Fatal("the workbench cannot make a credential for the run")
	}
	wantSignedIn(t, second, withBearer(credential), withRemote(testLocal))
}

// signatureOverEmptyText returns the signature that the access key of a token
// makes over the empty text for a host: the construction of the proofs, with
// no challenge. The access key is derived here as the proof test derives it.
func signatureOverEmptyText(t *testing.T, token, host string) string {
	t.Helper()
	digest := proof.SessionDigest(token)
	key, err := hkdf.Key(sha256.New, digest[:], nil, "spork session access v1", sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("spork-proof-v1\n\n" + host))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// A stored session token is no credential: the daemon takes the credential
// only, which is the public ID and the signature.
func TestARawSessionTokenIsNoCredential(t *testing.T) {
	h := newHarness(t)
	token := h.signInToken()
	wantSignedIn(t, h, withBearer(h.credential(token, h.host)))
	wantSignedOut(t, h, withBearer(token))
}

// A credential names its host: the signature covers the host of the request.
func TestACredentialNamesItsHost(t *testing.T) {
	h, _ := newNetworkHarness(t)
	token := h.signInTokenFrom(testRemote)
	const other = "192.168.1.20:7776"
	forLoopback := h.credential(token, h.host)
	forNetwork := h.credential(token, other)

	wantSignedIn(t, h, withBearer(forLoopback))
	wantSignedIn(t, h, withBearer(forNetwork), withHost(other))
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(forLoopback), withHost(other), withRemote(testLocal)))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	rec = h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(forNetwork), withHost(h.host), withRemote(testLocal)))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

// The ping route signs any challenge with the session proof key. A caller that
// asks it for the run challenge gets a session proof over the run, and that
// proof must not make a credential.
func TestThePingCannotMakeACredential(t *testing.T) {
	h := newHarness(t)
	token := h.signInToken()
	id := publicID(token)
	run := h.srv.auth.sessions.run

	ping := pingOf(t, h.serve(pingFor(run, id)))
	if ping.SessionProof == "" {
		t.Fatal("the ping gives no session proof for the run challenge")
	}
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(id+"."+ping.SessionProof), withHost(h.host))),
		http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

// The daemon restarts for an update or after a change of its settings. A
// workbench that was signed in stays signed in.
func TestSessionSurvivesANewServerOnTheSameHome(t *testing.T) {
	first := newHarness(t)
	sessionToken := first.signInToken()
	other := first.signIn()
	wantStatus(t, first.serve(logout(other, "")), http.StatusNoContent)

	second := newHarnessIn(t, first.layout)
	if second.token != first.token {
		t.Fatal("the second server made a new admin token")
	}
	if got := second.sessionCount(); got != 1 {
		t.Fatalf("the second server holds %d sessions, want the one that was alive", got)
	}
	// The second server runs again, so the workbench signs with a credential
	// of the new run. The token of the session is the same.
	sessionCredential := second.credential(sessionToken, second.host)
	wantSignedIn(t, second, withBearer(sessionCredential))
	wantSignedOut(t, second, withBearer(other))
	// The session proof works on the second server as well.
	challenge := newChallenge(t)
	if got := pingOf(t, second.serve(pingFor(challenge, publicID(sessionToken)))).SessionProof; !sessionKey(t, sessionToken).Check(challenge, testHost, got) {
		t.Error("the second server does not give the session proof of the session")
	}
	if strings.Contains(second.logs.String(), "level=WARN") {
		t.Errorf("the second server warns about a good session file: %s", second.logs.String())
	}

	// A sign-out on the second server holds for a third one.
	wantStatus(t, second.serve(logout(sessionCredential, "")), http.StatusNoContent)
	third := newHarnessIn(t, first.layout)
	wantSignedOut(t, third, withBearer(sessionCredential))
}

// The times of a session survive a restart as well: the daemon that starts
// later ends the session at the same moment.
func TestSessionKeepsItsLimitsAcrossANewServer(t *testing.T) {
	first := newHarness(t)
	made := first.clock.Now()
	sessionToken := first.signInToken()
	// The session is used on the days 25, 50 and 75.
	for range 3 {
		first.clock.Advance(25 * day)
		if !first.use(first.credential(sessionToken, first.host)) {
			t.Fatal("the session ended although it was used every 25 days")
		}
	}
	entry, saved := savedAs(t, first.layout, sessionToken)
	if !saved {
		t.Fatal("the session file does not hold the session")
	}
	if !entry.CreatedAt.Equal(made) || !entry.LastUsedAt.Equal(made.Add(75*day)) || !entry.ExpiresAt.Equal(made.Add(90*day)) {
		t.Errorf("the session file holds %+v, want the sign-in at %v, the last use 75 days later and the end 90 days later", entry, made)
	}

	t.Run("the limit of 90 days counts from the sign-in", func(t *testing.T) {
		later := newHarnessAt(t, first.layout, made.Add(90*day-time.Second))
		if !later.use(later.credential(sessionToken, later.host)) {
			t.Fatal("the session ended before its limit of 90 days")
		}
		later.clock.Advance(time.Second)
		if later.use(later.credential(sessionToken, later.host)) {
			t.Error("the session works 90 days after the sign-in, on a later server")
		}
	})
	t.Run("a daemon that starts after the end does not read the session", func(t *testing.T) {
		later := newHarnessAt(t, first.layout, made.Add(90*day))
		if got := later.sessionCount(); got != 0 {
			t.Errorf("the later server holds %d sessions, want 0", got)
		}
		if later.use(later.credential(sessionToken, later.host)) {
			t.Error("the session works on a server that started after its end")
		}
	})
}

func TestSeventeenthSessionPushesOutTheOldest(t *testing.T) {
	h := newHarness(t)
	var tokens []string
	for range 16 {
		tokens = append(tokens, h.signIn())
		h.clock.Advance(time.Minute)
	}
	if got := h.sessionCount(); got != 16 {
		t.Fatalf("the server holds %d sessions, want 16", got)
	}
	// The first session is used now. So the second one is the oldest by its
	// last use, and it is the one that goes.
	wantSignedIn(t, h, withBearer(tokens[0]))
	h.clock.Advance(time.Minute)

	seventeenth := h.signIn()
	if got := h.sessionCount(); got != 16 {
		t.Fatalf("the server holds %d sessions after the 17th sign-in, want 16", got)
	}
	wantSignedOut(t, h, withBearer(tokens[1]))
	for i, token := range tokens {
		if i != 1 {
			wantSignedIn(t, h, withBearer(token))
		}
	}
	wantSignedIn(t, h, withBearer(seventeenth))

	file := readSessionFile(t, h.layout)
	if got := len(file.Sessions); got != 16 {
		t.Errorf("the session file holds %d sessions, want 16", got)
	}
	if _, saved := savedAs(t, h.layout, tokens[1]); saved {
		t.Error("the session file still holds the session that was pushed out")
	}
	// The session that was pushed out gets no session proof either.
	if got := pingOf(t, h.serve(pingFor(newChallenge(t), publicID(tokens[1])))).SessionProof; got != "" {
		t.Error("the session that was pushed out got a session proof")
	}
}

// A session that ran out takes no place under the limit.
func TestSessionLimitCountsOnlySessionsThatAreAlive(t *testing.T) {
	h := newHarness(t)
	for range 16 {
		h.signIn()
	}
	h.clock.Advance(30 * day)
	var fresh []string
	for range 16 {
		fresh = append(fresh, h.signIn())
	}
	if got := h.sessionCount(); got != 16 {
		t.Fatalf("the server holds %d sessions, want 16", got)
	}
	for i, token := range fresh {
		if !h.use(token) {
			t.Errorf("the fresh session %d does not work", i)
		}
	}
}

// The session file must not let its reader sign in: it holds a digest of
// each token, and no token.
func TestSavedListHoldsNoTokenOnlyDigests(t *testing.T) {
	h := newHarness(t)
	made := h.clock.Now()
	first := h.signInToken()
	h.clock.Advance(time.Minute)
	second := h.signInToken()

	path := h.sessionsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the session file: %v", err)
	}
	for name, secret := range map[string]string{
		"the first session token":  first,
		"the second session token": second,
		"the admin token":          h.token,
		"a session token in hex":   hex.EncodeToString([]byte(first)),
	} {
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("the session file holds %s", name)
		}
	}
	for _, word := range []string{"token", "secret", "key"} {
		if bytes.Contains(bytes.ToLower(data), []byte(word)) {
			t.Errorf("the session file holds the word %q: %s", word, data)
		}
	}

	file := readSessionFile(t, h.layout)
	if len(file.Sessions) != 2 {
		t.Fatalf("the session file holds %d sessions, want 2", len(file.Sessions))
	}
	want := []savedSession{
		{Digest: digestOf(first), CreatedAt: made, LastUsedAt: made, ExpiresAt: made.Add(30 * day)},
		{Digest: digestOf(second), CreatedAt: made.Add(time.Minute), LastUsedAt: made.Add(time.Minute), ExpiresAt: made.Add(30*day + time.Minute)},
	}
	for i, entry := range file.Sessions {
		if entry.Digest != want[i].Digest {
			t.Errorf("session %d: digest = %q, want the SHA-256 digest of the token in hex", i, entry.Digest)
		}
		if !entry.CreatedAt.Equal(want[i].CreatedAt) || !entry.LastUsedAt.Equal(want[i].LastUsedAt) || !entry.ExpiresAt.Equal(want[i].ExpiresAt) {
			t.Errorf("session %d: times = %v, %v, %v; want %v, %v, %v", i,
				entry.CreatedAt, entry.LastUsedAt, entry.ExpiresAt, want[i].CreatedAt, want[i].LastUsedAt, want[i].ExpiresAt)
		}
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode of the session file = %o, want 600", got)
		}
	}
	// The file is replaced in one step, and no temporary file stays behind.
	entries, err := os.ReadDir(h.layout.RunDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if name := entry.Name(); name != "sessions.json" && name != filepath.Base(h.layout.AdminTokenFile()) {
			t.Errorf("the run folder holds the file %s", name)
		}
	}
}

// The reader of the session file holds the digest of each session token. A
// digest is no bearer value by itself, in any form in which it can be
// written: the server accepts only a credential, which the digest does not
// make alone. The server hashes the value of a request before it compares,
// so a digest never equals what the server computes from it.
func TestTheDigestInTheSessionFileIsNoBearerToken(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signInToken()

	// The test takes the digest from the file, as a reader of the file does.
	before := readSessionFile(t, h.layout)
	if len(before.Sessions) != 1 {
		t.Fatalf("the session file holds %d sessions, want 1", len(before.Sessions))
	}
	inFile := before.Sessions[0].Digest
	digest, err := hex.DecodeString(inFile)
	if err != nil || len(digest) != sha256.Size {
		t.Fatalf("the digest of the session file is not 32 bytes in hex: %q", inFile)
	}
	forms := map[string]string{
		"the hex text of the session file": inFile,
		"hex in capitals":                  strings.ToUpper(inFile),
		// This form has the length and the letters of a session token.
		"base64url without padding": base64.RawURLEncoding.EncodeToString(digest),
		"base64url with padding":    base64.URLEncoding.EncodeToString(digest),
		"base64 without padding":    base64.RawStdEncoding.EncodeToString(digest),
		"base64 with padding":       base64.StdEncoding.EncodeToString(digest),
		"the bytes of the digest":   string(digest),
		// The public ID comes from the digest, and the ping of the workbench
		// sends it in the address.
		"the public ID of the session": publicID(sessionToken),
	}
	if got := forms["base64url without padding"]; len(got) != len(sessionToken) {
		t.Fatalf("the digest in base64url has %d characters, want the %d of a session token", len(got), len(sessionToken))
	}
	for name, value := range forms {
		t.Run(name, func(t *testing.T) {
			if value == sessionToken {
				t.Fatal("the value is the session token itself")
			}
			wantSignedOut(t, h, withBearer(value), withHost(h.host))
			// The value opens no event stream.
			rec := h.serve(request(http.MethodGet, "/api/v1/events", withBearer(value), withHost(h.host)))
			wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
			// The value ends no session either.
			rec = h.serve(logout(value, "", withHost(h.host)))
			wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
			wantBearerChallenge(t, rec)
		})
	}

	// No refused value changed the session: its token still works, and the
	// file holds the same session.
	if !h.use(h.credential(sessionToken, h.host)) {
		t.Error("the session token does not work after the refused requests")
	}
	after := readSessionFile(t, h.layout)
	if len(after.Sessions) != 1 || after.Sessions[0].Digest != inFile {
		t.Errorf("the session file holds %d sessions after the refused requests, want the one session from before", len(after.Sessions))
	}
}

func TestSessionEndsThirtyDaysAfterItsLastUse(t *testing.T) {
	h := newHarness(t)
	unused, used := h.signIn(), h.signIn()

	h.clock.Advance(30*day - time.Second)
	if !h.use(used) {
		t.Fatal("a session ended one second before its 30 days were over")
	}
	h.clock.Advance(time.Second)
	// The first session was not used for 30 days. The second one was used a
	// second ago.
	if h.use(unused) {
		t.Error("a session works 30 days after its last use")
	}
	if !h.use(used) {
		t.Error("a session that was used a second ago does not work")
	}
	if got := h.sessionCount(); got != 1 {
		t.Errorf("the server holds %d sessions, want 1", got)
	}

	// Each use moves the end. The session is now 30 days old and still
	// alive: only the limit of 90 days ends it for good.
	h.clock.Advance(30*day - time.Second)
	if !h.use(used) {
		t.Error("a session ended although its last use is less than 30 days old")
	}
}

func TestSessionEndsNinetyDaysAfterItWasMade(t *testing.T) {
	h := newHarness(t)
	made := h.clock.Now()
	answer := h.trade(h.nonce().Nonce)
	if want := made.Add(90 * day); !answer.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", answer.ExpiresAt, want)
	}
	cred := h.credential(answer.Token, h.host)

	// The workbench uses the session every day.
	for range 89 {
		h.clock.Advance(day)
		if !h.use(cred) {
			t.Fatalf("the session ended %v after the sign-in, although it was used every day", h.clock.Now().Sub(made))
		}
	}
	h.clock.Advance(day - time.Second)
	if !h.use(cred) {
		t.Fatal("the session ended one second before its limit of 90 days")
	}
	// The session file names the limit as the end, not 30 days after the
	// last use.
	if entry, saved := savedAs(t, h.layout, answer.Token); !saved || !entry.ExpiresAt.Equal(made.Add(90*day)) {
		t.Errorf("the session file holds %+v, want the end 90 days after the sign-in", entry)
	}

	h.clock.Advance(time.Second)
	if h.use(cred) {
		t.Error("a session works 90 days after it was made")
	}
	wantSignedOut(t, h, withBearer(cred))
	if got := h.sessionCount(); got != 0 {
		t.Errorf("the server holds %d sessions, want 0", got)
	}
	// A new sign-in starts a new 90 days.
	fresh := h.trade(h.nonce().Nonce)
	if want := made.Add(180 * day); !fresh.ExpiresAt.Equal(want) {
		t.Errorf("expires_at of the new session = %v, want %v", fresh.ExpiresAt, want)
	}
}

// A session that has ended is gone. It does not start to work again when
// the clock of the machine is set back.
func TestSessionThatRanOutDoesNotComeBackWhenTheClockIsSetBack(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	h.clock.Advance(30 * day)
	wantSignedOut(t, h, withBearer(sessionToken))
	h.clock.Advance(-2 * day)
	wantSignedOut(t, h, withBearer(sessionToken))
	later := newHarnessIn(t, h.layout)
	wantSignedOut(t, later, withBearer(sessionToken))
}

// The clock of a machine can step back, for example when it is corrected.
// The last use of a session never moves back with it, so the session file
// always holds times that a later daemon accepts.
func TestLastUseNeverMovesBack(t *testing.T) {
	h := newHarness(t)
	made := h.clock.Now()
	sessionToken := h.signInToken()
	h.clock.Advance(-2 * time.Hour)
	if !h.use(h.credential(sessionToken, h.host)) {
		t.Fatal("the session does not work after the clock was set back")
	}
	// Another sign-in saves the whole list.
	h.signIn()

	entry, saved := savedAs(t, h.layout, sessionToken)
	if !saved {
		t.Fatal("the session file does not hold the session")
	}
	if !entry.LastUsedAt.Equal(made) || !entry.CreatedAt.Equal(made) {
		t.Errorf("the session file holds %+v, want the sign-in and the last use at %v", entry, made)
	}
	later := newHarnessIn(t, h.layout)
	if strings.Contains(later.logs.String(), "level=WARN") {
		t.Errorf("the later server does not take the session file: %s", later.logs.String())
	}
	wantSignedIn(t, later, withBearer(later.credential(sessionToken, later.host)))
}

// Every request of a workbench uses its session. The session file is not
// written for each one.
func TestLastUseIsSavedAtMostOnceAnHour(t *testing.T) {
	h := newHarness(t)
	made := h.clock.Now()
	sessionToken := h.signInToken()
	cred := h.credential(sessionToken, h.host)
	savedLastUse := func() time.Time {
		t.Helper()
		entry, saved := savedAs(t, h.layout, sessionToken)
		if !saved {
			t.Fatal("the session file does not hold the session")
		}
		return entry.LastUsedAt
	}

	steps := []struct {
		advance   time.Duration
		wantSaved time.Duration
	}{
		{time.Minute, 0},
		{58 * time.Minute, 0},
		// One hour after the last use that was saved.
		{time.Minute, time.Hour},
		{59 * time.Minute, time.Hour},
		{time.Minute, 2 * time.Hour},
		{3 * time.Hour, 5 * time.Hour},
	}
	for _, step := range steps {
		h.clock.Advance(step.advance)
		if !h.use(cred) {
			t.Fatal("the session does not work")
		}
		if got, want := savedLastUse(), made.Add(step.wantSaved); !got.Equal(want) {
			t.Fatalf("at %v after the sign-in the session file holds the last use %v after it, want %v",
				h.clock.Now().Sub(made), got.Sub(made), step.wantSaved)
		}
	}

	// A daemon that stops between two saves loses less than an hour of the
	// 30 days.
	h.clock.Advance(59 * time.Minute)
	if !h.use(cred) {
		t.Fatal("the session does not work")
	}
	later := newHarnessAt(t, h.layout, made.Add(5*time.Hour+30*day-time.Second))
	if !later.use(later.credential(sessionToken, later.host)) {
		t.Error("the session ended before 30 days after its last saved use")
	}
}

func TestUnusableSessionFileIsReplacedByAnEmptyList(t *testing.T) {
	const marker = "OLDSESSIONFILE"
	now := newFakeClock().Now()
	good := savedSession{Digest: digestOf("a-session-token"), CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(30 * day)}
	entry := func(change func(*savedSession)) string {
		e := good
		change(&e)
		data, err := json.Marshal(savedSessions{Version: 1, Sessions: []savedSession{good, e}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	contents := map[string]string{
		"an empty file":                  "",
		"text that is not JSON":          marker,
		"half a file":                    `{"version":1,"sessions":[{"digest":"` + good.Digest[:20],
		"a list in place of the object":  `[]`,
		"a file without a version":       `{"sessions":[]}`,
		"a file of a later version":      `{"version":2,"sessions":[]}`,
		"a digest that is too short":     entry(func(e *savedSession) { e.Digest = e.Digest[:62] }),
		"a digest that is too long":      entry(func(e *savedSession) { e.Digest += "00" }),
		"a digest that is not hex":       entry(func(e *savedSession) { e.Digest = strings.Repeat("zz", 32) }),
		"a session token in the file":    entry(func(e *savedSession) { e.Digest = base64.RawURLEncoding.EncodeToString(make([]byte, 32)) }),
		"an entry without its sign-in":   entry(func(e *savedSession) { e.CreatedAt = time.Time{} }),
		"an entry without its last use":  entry(func(e *savedSession) { e.LastUsedAt = time.Time{} }),
		"an entry without its end":       entry(func(e *savedSession) { e.ExpiresAt = time.Time{} }),
		"a last use before the sign-in":  entry(func(e *savedSession) { e.LastUsedAt = e.CreatedAt.Add(-time.Second) }),
		"a time that is not a time":      strings.Replace(entry(func(*savedSession) {}), `"created_at":"2031`, `"created_at":"soon`, 1),
		"a file that is much too large":  `{"version":1,"sessions":[],"padding":"` + strings.Repeat(marker, 8000) + `"}`,
		"a JSON value that is not ready": `{"version":1,"sessions":null`,
	}
	for name, content := range contents {
		t.Run(name, func(t *testing.T) {
			layout := layoutWithToken(t)
			path := filepath.Join(layout.RunDir(), "sessions.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newHarnessIn(t, layout)

			if got := h.sessionCount(); got != 0 {
				t.Errorf("the server holds %d sessions, want an empty list", got)
			}
			if h.use("a-session-token") {
				t.Error("a session of the unusable file works")
			}
			log := h.logs.String()
			if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "session file is not usable") {
				t.Errorf("the log does not warn about the session file: %s", log)
			}
			if strings.Contains(log, marker) || strings.Contains(log, good.Digest) {
				t.Errorf("the log quotes the session file: %s", log)
			}
			// The file is replaced, so the next daemon does not warn again.
			if got := readSessionFile(t, layout).Sessions; len(got) != 0 {
				t.Errorf("the new session file holds %d sessions, want 0", len(got))
			}
			// The server works: a workbench signs in again.
			if !h.use(h.signIn()) {
				t.Error("a new session does not work")
			}
			later := newHarnessIn(t, layout)
			if strings.Contains(later.logs.String(), "level=WARN") {
				t.Errorf("the next server warns again: %s", later.logs.String())
			}
		})
	}
}

// Whoever can write the session file can add a session, and whoever can read
// it can answer the session proof. A file that other users can read or
// write counts as known to them.
func TestSessionFileThatOthersCanReadIsReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o660, 0o602} {
		t.Run(fmt.Sprintf("mode %o", mode), func(t *testing.T) {
			first := newHarness(t)
			sessionToken := first.signIn()
			if err := os.Chmod(first.sessionsPath(), mode); err != nil {
				t.Fatal(err)
			}

			second := newHarnessIn(t, first.layout)
			wantSignedOut(t, second, withBearer(sessionToken))
			if !strings.Contains(second.logs.String(), "other users of the machine can read or change it") {
				t.Errorf("the log does not give the reason: %s", second.logs.String())
			}
			info, err := os.Stat(second.sessionsPath())
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("mode of the new session file = %o, want 600", got)
			}
		})
	}
}

// A session file is read as this Spork wrote it, and no further: a session
// lasts as long as the rules of this Spork say, whatever the file claims.
func TestSessionFileCannotStretchASession(t *testing.T) {
	now := newFakeClock().Now()
	at := now.Add
	tests := []struct {
		name      string
		entry     savedSession
		wantAlive bool
	}{
		{"a session that is alive", savedSession{CreatedAt: at(-10 * day), LastUsedAt: at(-day), ExpiresAt: at(29 * day)}, true},
		{"a session one second before its end", savedSession{CreatedAt: at(-90*day + time.Second), LastUsedAt: at(-day), ExpiresAt: at(time.Second)}, true},
		{"not used for 30 days", savedSession{CreatedAt: at(-40 * day), LastUsedAt: at(-30 * day), ExpiresAt: at(0)}, false},
		{"not used for 30 days, with an end far away", savedSession{CreatedAt: at(-40 * day), LastUsedAt: at(-30 * day), ExpiresAt: at(3650 * day)}, false},
		{"made 90 days ago, with an end far away", savedSession{CreatedAt: at(-90 * day), LastUsedAt: at(-time.Hour), ExpiresAt: at(3650 * day)}, false},
		{"an end that has passed", savedSession{CreatedAt: at(-2 * day), LastUsedAt: at(-day), ExpiresAt: at(-time.Second)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := layoutWithToken(t)
			sessionToken := "a-session-token-of-the-test"
			tt.entry.Digest = digestOf(sessionToken)
			writeSessionFile(t, layout, savedSessions{Version: 1, Sessions: []savedSession{tt.entry}})

			h := newHarnessIn(t, layout)
			if got := h.use(h.credential(sessionToken, h.host)); got != tt.wantAlive {
				t.Errorf("the session works: %v, want %v", got, tt.wantAlive)
			}
			if strings.Contains(h.logs.String(), "level=WARN") {
				t.Errorf("the server warns about a session file of the known form: %s", h.logs.String())
			}
		})
	}

	t.Run("more sessions than the limit", func(t *testing.T) {
		layout := layoutWithToken(t)
		file := savedSessions{Version: 1}
		for i := range 40 {
			used := at(-time.Duration(i) * time.Hour)
			file.Sessions = append(file.Sessions, savedSession{
				Digest: digestOf(fmt.Sprintf("session-token-%d", i)), CreatedAt: at(-5 * day), LastUsedAt: used, ExpiresAt: used.Add(30 * day),
			})
		}
		writeSessionFile(t, layout, file)

		h := newHarnessIn(t, layout)
		if got := h.sessionCount(); got != 16 {
			t.Fatalf("the server holds %d sessions, want 16", got)
		}
		// The 16 sessions that were used last stay.
		for i := range 40 {
			if got, want := h.srv.auth.sessions.alive(sessionID(publicID(fmt.Sprintf("session-token-%d", i)))), i < 16; got != want {
				t.Errorf("session %d is alive: %v, want %v", i, got, want)
			}
		}
	})
}

// A new admin token ends every session: whoever holds a session got it from
// a holder of the old token.
func TestNewAdminTokenEndsEverySession(t *testing.T) {
	changes := map[string]func(t *testing.T, layout config.Layout){
		"the token file is gone": func(t *testing.T, layout config.Layout) {
			if err := os.Remove(layout.AdminTokenFile()); err != nil {
				t.Fatal(err)
			}
		},
		"the token file does not hold a token": func(t *testing.T, layout config.Layout) {
			if err := os.WriteFile(layout.AdminTokenFile(), []byte("not a token\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t)
			sessionToken := first.signInToken()
			change(t, first.layout)

			second := newHarnessIn(t, first.layout)
			if second.token == first.token {
				t.Fatal("the second server did not make a new admin token")
			}
			if got := second.sessionCount(); got != 0 {
				t.Errorf("the second server holds %d sessions, want 0", got)
			}
			wantSignedOut(t, second, withBearer(second.credential(sessionToken, second.host)))
			wantSignedOut(t, second, withBearer(first.token))
			if got := readSessionFile(t, first.layout).Sessions; len(got) != 0 {
				t.Errorf("the session file holds %d sessions, want 0", len(got))
			}
			if !strings.Contains(second.logs.String(), "ends every session") {
				t.Errorf("the log does not say that the sessions ended: %s", second.logs.String())
			}
			// The session gets no session proof either.
			if got := pingOf(t, second.serve(pingFor(newChallenge(t), publicID(sessionToken)))).SessionProof; got != "" {
				t.Error("a session of the old admin token got a session proof")
			}

			// A third server keeps the new token and the sessions that the
			// second one made.
			freshToken := second.signInToken()
			third := newHarnessIn(t, first.layout)
			if third.token != second.token {
				t.Fatal("the third server made another admin token")
			}
			wantSignedIn(t, third, withBearer(third.credential(freshToken, third.host)))
			wantSignedOut(t, third, withBearer(third.credential(sessionToken, third.host)))
		})
	}
}

// A first start has no session to end, and says nothing about sessions.
func TestFirstStartMakesAnEmptySessionFile(t *testing.T) {
	h := newHarness(t)
	if got := readSessionFile(t, h.layout).Sessions; len(got) != 0 {
		t.Errorf("the session file of a new home holds %d sessions, want 0", len(got))
	}
	if log := h.logs.String(); strings.Contains(log, "session") {
		t.Errorf("the log of a first start talks about sessions: %s", log)
	}
}

// The daemon sets EndSessions when the daemon before it did not stop
// cleanly: another program may have taken the port in between, and a
// workbench may have sent it a session token.
func TestEndSessionsStartsWithAnEmptyList(t *testing.T) {
	first := newHarness(t)
	sessionToken := first.signInToken()
	other := first.signInToken()

	second := newHarnessIn(t, first.layout, func(o *Options) { o.EndSessions = true })
	if second.token != first.token {
		t.Fatal("the second server made a new admin token")
	}
	if got := second.sessionCount(); got != 0 {
		t.Errorf("the second server holds %d sessions, want 0", got)
	}
	for _, token := range []string{sessionToken, other} {
		wantSignedOut(t, second, withBearer(second.credential(token, second.host)))
		if got := pingOf(t, second.serve(pingFor(newChallenge(t), publicID(token)))).SessionProof; got != "" {
			t.Error("a session that ended at the start got a session proof")
		}
	}
	wantSignedIn(t, second, withBearer(first.token))
	// The empty list is saved: a daemon that starts later without the
	// option does not bring the sessions back.
	if got := readSessionFile(t, first.layout).Sessions; len(got) != 0 {
		t.Errorf("the session file holds %d sessions, want 0", len(got))
	}
	if !strings.Contains(second.logs.String(), "ends every session") {
		t.Errorf("the log does not say that the sessions ended: %s", second.logs.String())
	}

	freshToken := second.signInToken()
	third := newHarnessIn(t, first.layout)
	wantSignedOut(t, third, withBearer(third.credential(sessionToken, third.host)))
	wantSignedIn(t, third, withBearer(third.credential(freshToken, third.host)))

	// The option also ends the sessions of a file that cannot be used.
	if err := os.WriteFile(third.sessionsPath(), []byte("not a session file"), 0o600); err != nil {
		t.Fatal(err)
	}
	fourth := newHarnessIn(t, first.layout, func(o *Options) { o.EndSessions = true })
	if strings.Contains(fourth.logs.String(), "level=WARN") {
		t.Errorf("the server warns about a file that it does not read: %s", fourth.logs.String())
	}
	if got := readSessionFile(t, first.layout).Sessions; len(got) != 0 {
		t.Errorf("the session file holds %d sessions, want 0", len(got))
	}
}

// When the sessions must end and the session file can be neither replaced
// nor removed, a later daemon would read the old sessions from it. So the
// server does not start.
func TestNewFailsWhenItCannotEndTheSessions(t *testing.T) {
	t.Run("with the option", func(t *testing.T) {
		first := newHarness(t)
		first.signIn()
		blockSessionFile(t, first.layout)

		srv, err := New(Options{Layout: first.layout, ControlPort: testPort, Logger: quiet(), EndSessions: true})
		if err == nil {
			srv.Close()
			t.Fatal("New built a server although it could not end the sessions")
		}
		if !strings.Contains(err.Error(), "end every session") {
			t.Errorf("error = %q, want it to say what failed", err)
		}
		if strings.Contains(err.Error(), first.token) {
			t.Error("the error holds the admin token")
		}
	})
	t.Run("with a new admin token", func(t *testing.T) {
		layout := newLayout(t)
		blockSessionFile(t, layout)
		srv, err := New(Options{Layout: layout, ControlPort: testPort, Logger: quiet()})
		if err == nil {
			srv.Close()
			t.Fatal("New built a server although it could not end the sessions")
		}
		if !strings.Contains(err.Error(), "end every session") {
			t.Errorf("error = %q, want it to say what failed", err)
		}
		// The token is written after the sessions have ended. So the next
		// start has no token either, and ends the sessions again.
		if _, statErr := os.Stat(layout.AdminTokenFile()); statErr == nil {
			t.Error("New wrote an admin token although it failed")
		}
	})
	t.Run("a session file that can be removed is enough", func(t *testing.T) {
		first := newHarness(t)
		sessionToken := first.signInToken()
		// An empty folder in the place of the file cannot be replaced by a
		// file, and it can be removed.
		if err := os.Remove(first.sessionsPath()); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(first.sessionsPath(), 0o700); err != nil {
			t.Fatal(err)
		}
		second := newHarnessIn(t, first.layout, func(o *Options) { o.EndSessions = true })
		wantSignedOut(t, second, withBearer(second.credential(sessionToken, second.host)))
		// The next sign-in writes the file again.
		fresh := second.signIn()
		if _, saved := savedAs(t, first.layout, fresh); !saved {
			t.Error("the session file does not hold the new session")
		}
	})
}

// A session file that cannot be written does not stop the daemon: the
// sessions work until the daemon stops, and the log says so.
func TestSessionWorksWhenItsFileCannotBeSaved(t *testing.T) {
	h := newHarness(t)
	other := h.signIn()
	blockSessionFile(t, h.layout)
	h.logs.Reset()

	sessionToken := h.signIn()
	wantSignedIn(t, h, withBearer(sessionToken))
	log := h.logs.String()
	if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "session file could not be saved") {
		t.Errorf("the log does not warn about the save: %s", log)
	}
	if strings.Contains(log, sessionToken) || strings.Contains(log, digestOf(sessionToken)) {
		t.Errorf("the log holds the session token or its digest: %s", log)
	}

	// A sign-out that cannot be saved says so: a restart could bring the
	// session back. The session has ended in this daemon all the same.
	rec := h.serve(logout(sessionToken, ""))
	info := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if !strings.Contains(info.Message, "could not save") {
		t.Errorf("message = %q, want it to say what failed", info.Message)
	}
	wantSignedOut(t, h, withBearer(sessionToken))
	wantSignedIn(t, h, withBearer(other))

	rec = h.serve(logout(h.token, `{"all":true}`))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	wantSignedOut(t, h, withBearer(other))
}

// The list of sessions is used by every request of every workbench at the
// same time. The race detector of the CI run checks this test.
func TestSessionListWorksForManyGoroutines(t *testing.T) {
	h := newHarness(t)
	list := h.srv.auth.sessions
	const workers = 8
	errs := make(chan error, workers)
	for range workers {
		go func() {
			for range 8 {
				token, _, err := list.create()
				if err != nil {
					errs <- err
					return
				}
				credential, ok := proof.SessionCredential(token, list.run, testHost)
				if !ok {
					errs <- errors.New("make a credential")
					return
				}
				id, ok, _ := list.use(credential, testHost)
				if !ok || !list.alive(id) {
					errs <- errors.New("a new session is not alive")
					return
				}
				if _, ok := list.prove(id, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), testHost); !ok {
					errs <- errors.New("a new session gives no proof")
					return
				}
				if err := list.end(id); err != nil {
					errs <- err
					return
				}
				if _, ok, _ := list.use(credential, testHost); ok {
					errs <- errors.New("a session that ended is alive")
					return
				}
			}
			errs <- nil
		}()
	}
	for range workers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := h.sessionCount(); got != 0 {
		t.Errorf("the server holds %d sessions, want 0", got)
	}
	if got := readSessionFile(t, h.layout).Sessions; len(got) != 0 {
		t.Errorf("the session file holds %d sessions, want 0", len(got))
	}
}

// networkSessionCount counts the sessions that were made from another
// machine.
func (h *harness) networkSessionCount() int {
	h.t.Helper()
	list := h.srv.auth.sessions
	list.mu.Lock()
	defer list.mu.Unlock()
	return countWhere(list.list, func(e *sessionEntry) bool { return e.network })
}

// TestNetworkSessionsNeverPushOutASessionOfThisMachine: nine sign-ins from the
// network keep at most 8 sessions of the network, and the session of this
// machine that was made before them still works.
func TestNetworkSessionsNeverPushOutASessionOfThisMachine(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	local := h.signInFrom("127.0.0.1:4000")
	for range 20 {
		h.clock.Advance(time.Minute)
		h.signInFrom(testRemote)
	}
	if got := h.networkSessionCount(); got != maxNetworkSessions {
		t.Fatalf("the server holds %d sessions of the network, want %d", got, maxNetworkSessions)
	}
	if got := h.sessionCount(); got != maxNetworkSessions+1 {
		t.Fatalf("the server holds %d sessions, want %d: this machine's and the network's", got, maxNetworkSessions+1)
	}
	wantSignedIn(t, h, withBearer(local), withRemote("127.0.0.1:4000"))
}

// TestTheNinthNetworkSignInEndsTheLeastRecentlyUsed: the session of the
// network that was used least recently ends, and no session of this machine.
func TestTheNinthNetworkSignInEndsTheLeastRecentlyUsed(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	local := h.signInFrom("127.0.0.1:4000")
	var network []string
	for range maxNetworkSessions {
		h.clock.Advance(time.Minute)
		network = append(network, h.signInFrom(testRemote))
	}
	h.clock.Advance(time.Minute)
	ninth := h.signInFrom(testRemote)

	if got := h.networkSessionCount(); got != maxNetworkSessions {
		t.Fatalf("the server holds %d sessions of the network, want %d", got, maxNetworkSessions)
	}
	wantSignedOut(t, h, withBearer(network[0]), withRemote("127.0.0.1:4000"))
	for _, token := range append(network[1:], ninth) {
		wantSignedIn(t, h, withBearer(token), withRemote("127.0.0.1:4000"))
	}
	wantSignedIn(t, h, withBearer(local), withRemote("127.0.0.1:4000"))
}

// TestAFullListMakesRoomFromTheNetworkFirst: when the list is full, a sign-in
// from the network ends a session of the network before any session of this
// machine.
func TestAFullListMakesRoomFromTheNetworkFirst(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	var local []string
	for range maxSessions - 1 {
		h.clock.Advance(time.Minute)
		local = append(local, h.signInFrom("127.0.0.1:4000"))
	}
	h.clock.Advance(time.Minute)
	h.signInFrom(testRemote)
	h.clock.Advance(time.Minute)
	h.signInFrom(testRemote)

	if got := h.sessionCount(); got != maxSessions {
		t.Fatalf("the server holds %d sessions, want %d", got, maxSessions)
	}
	for _, token := range local {
		wantSignedIn(t, h, withBearer(token), withRemote("127.0.0.1:4000"))
	}
	if got := h.networkSessionCount(); got != 1 {
		t.Errorf("the server holds %d sessions of the network, want 1", got)
	}
}

// TestTheSessionFileKeepsTheTransport: a session made over TLS and one made
// over plain HTTP keep their marks through a restart of the daemon.
func TestTheSessionFileKeepsTheTransport(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	plain := h.plainNetworkSessionToken()
	secure := h.signInTokenOverTLSFrom(testRemote)

	if entry, ok := savedAs(t, h.layout, plain); !ok || entry.TLS {
		t.Errorf("the session file marks the plain session tls=%v (present %v), want tls false", entry.TLS, ok)
	}
	if entry, ok := savedAs(t, h.layout, secure); !ok || !entry.TLS {
		t.Errorf("the session file marks the TLS session tls=%v (present %v), want tls true", entry.TLS, ok)
	}

	// A daemon that starts again keeps the session made over HTTPS, and ends
	// the one made over plain HTTP.
	later := newHarnessIn(t, h.layout, onEveryAddress(m))
	if who := later.srv.auth.identify(request(http.MethodGet, "/api/v1/meta", withBearer(later.credential(plain, later.host)))); who.how != noCredential {
		t.Errorf("the plain session survived the restart: how %v, want no session", who.how)
	}
	who := later.srv.auth.identify(request(http.MethodGet, "/api/v1/meta", withBearer(later.credential(secure, later.host))))
	if who.how != bySession || !who.network {
		t.Errorf("the TLS session after a restart: how %v network %v, want a session of the network", who.how, who.network)
	}
	if who.limited {
		t.Error("the TLS session after a restart is limited, want full rights")
	}
}

// TestASessionFileWithoutTheTLSMarkEndsAtLoad: a record of the network that has
// no tls field was made over plain HTTP, so it ends when the file is read. The
// sessions of this machine in the same file stay.
func TestASessionFileWithoutTheTLSMarkEndsAtLoad(t *testing.T) {
	m := newNetworkMachine()
	first := newHarness(t, onEveryAddress(m))
	const token = "a session token of a record without the tls field"
	now := first.clock.Now()
	file := sessionFile{Version: sessionsFileVersion, Sessions: []sessionRecord{{
		Digest:     digestOf(token),
		CreatedAt:  now,
		LastUsedAt: now,
		ExpiresAt:  now.Add(sessionMaxLife),
		Network:    true,
	}}}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first.sessionsPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}

	later := newHarnessIn(t, first.layout, onEveryAddress(m))
	if who := later.srv.auth.identify(request(http.MethodGet, "/api/v1/meta", withBearer(token))); who.how != noCredential {
		t.Errorf("the session of the older file: how %v, want no session: it was made over plain HTTP", who.how)
	}
}

// TestASignInFromTheNetworkEndsALocalSessionOnlyWhenNoNetworkSessionIsLeft: with
// all 16 places held by sessions of this machine, a sign-in from the network
// ends the least recently used of them. After that, the next sign-in from the
// network ends the session of the network, and no session of this machine.
func TestASignInFromTheNetworkEndsALocalSessionOnlyWhenNoNetworkSessionIsLeft(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	var local []string
	for range maxSessions {
		h.clock.Advance(time.Minute)
		local = append(local, h.signInFrom("127.0.0.1:4000"))
	}
	h.clock.Advance(time.Minute)
	first := h.signInFrom(testRemote)

	if got := h.sessionCount(); got != maxSessions {
		t.Fatalf("the server holds %d sessions, want %d", got, maxSessions)
	}
	wantSignedOut(t, h, withBearer(local[0]), withRemote("127.0.0.1:4000"))
	for _, token := range append(local[1:], first) {
		wantSignedIn(t, h, withBearer(token), withRemote("127.0.0.1:4000"))
	}

	h.clock.Advance(time.Minute)
	second := h.signInFrom(testRemote)
	if got := h.networkSessionCount(); got != 1 {
		t.Fatalf("the server holds %d sessions of the network, want 1", got)
	}
	wantSignedOut(t, h, withBearer(first), withRemote("127.0.0.1:4000"))
	for _, token := range append(local[1:], second) {
		wantSignedIn(t, h, withBearer(token), withRemote("127.0.0.1:4000"))
	}
}

// TestPlainNetworkSessionsEndAtLoad: of three records, the session of this
// machine and the session of the network made over HTTPS stay. The session of
// the network made over plain HTTP ends.
func TestPlainNetworkSessionsEndAtLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.json")
	now := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	record := func(digest string, network, overTLS bool) sessionRecord {
		return sessionRecord{Digest: digest, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(sessionMaxLife),
			Network: network, TLS: overTLS}
	}
	file := sessionFile{Version: sessionsFileVersion, Sessions: []sessionRecord{
		record(digestOf("local"), false, false),
		record(digestOf("plain"), true, false),
		record(digestOf("secure"), true, true),
	}}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	list, ended, err := decodeSessions(read, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || ended != 1 {
		t.Errorf("decodeSessions kept %d and ended %d, want 2 kept and 1 ended", len(list), ended)
	}
}

// heldStoreReads fails the reads of a store file while held is set, as a file
// that another program holds does. Otherwise it reads the file.
func heldStoreReads(held *atomic.Bool) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if held.Load() {
			return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("held by another program")}
		}
		return os.ReadFile(path)
	}
}

// A session file that cannot be read keeps its bytes. A new sign-in works, and
// the sessions of the file join the list when the file can be read.
func TestASessionFileThatCannotBeReadIsKept(t *testing.T) {
	first := newHarness(t)
	oldToken := first.signInToken()
	path := first.sessionsPath()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var held atomic.Bool
	held.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
	old := h.credential(oldToken, h.host)
	if h.use(old) {
		t.Error("a session of the file works while the file cannot be read")
	}
	fresh := h.signIn()
	if !h.use(fresh) {
		t.Error("a new sign-in does not work while the file cannot be read")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, before) {
		t.Error("the session file changed while it cannot be read")
	}

	held.Store(false)
	h.clock.Advance(2 * time.Second)
	if !h.use(old) {
		t.Error("the session of the file does not work when the file can be read")
	}
	if !h.use(fresh) {
		t.Error("the new session does not work when the file can be read")
	}
	if got := len(readSessionFile(t, first.layout).Sessions); got != 2 {
		t.Errorf("the session file holds %d sessions, want both", got)
	}
}

// A request that ends every session, while the file cannot be read, replaces
// the file. When the replacement fails, the sessions of the file stay out
// of the list when the file can be read.
func TestEndAllWhileTheFileIsUnknownEndsTheOldSessions(t *testing.T) {
	t.Run("the replacement works", func(t *testing.T) {
		first := newHarness(t)
		oldToken := first.signInToken()
		var held atomic.Bool
		held.Store(true)
		h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
		rec := h.serve(logout(h.token, `{"all":true}`))
		wantStatus(t, rec, http.StatusNoContent)
		if got := len(readSessionFile(t, first.layout).Sessions); got != 0 {
			t.Errorf("the session file holds %d sessions, want none", got)
		}
		held.Store(false)
		h.clock.Advance(2 * time.Second)
		if h.use(h.credential(oldToken, h.host)) {
			t.Error("an ended session works when the file can be read")
		}
	})
	t.Run("the replacement fails", func(t *testing.T) {
		first := newHarness(t)
		oldToken := first.signInToken()
		path := first.sessionsPath()
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var held atomic.Bool
		held.Store(true)
		h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
		// A folder in the place of the file: the replacement cannot write it.
		blockSessionFile(t, first.layout)
		rec := h.serve(logout(h.token, `{"all":true}`))
		wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, before, 0o600); err != nil {
			t.Fatal(err)
		}
		held.Store(false)
		h.clock.Advance(2 * time.Second)
		if h.use(h.credential(oldToken, h.host)) {
			t.Error("a session that was ended works when the file can be read")
		}
		if got := len(readSessionFile(t, first.layout).Sessions); got != 0 {
			t.Errorf("the session file holds %d sessions, want none", got)
		}
	})
}

// A save while the password file cannot be read keeps the sessions of the
// network: their stamp is unknown, so nothing ends them.
func TestASaveKeepsNetworkSessionsWhileThePasswordIsUnread(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	h.signInTokenFrom(testRemote)

	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)
	// A sign-in on this machine saves the list.
	h.signInToken()

	file := readSessionFile(t, h.layout)
	network := 0
	for _, s := range file.Sessions {
		if s.Network {
			network++
		}
	}
	if len(file.Sessions) != 2 || network != 1 {
		t.Errorf("the session file holds %d sessions, %d of the network; want 2 and 1", len(file.Sessions), network)
	}
}

// A session of the network that waits for the password file keeps its proof,
// and it is not alive: an event stream of that session ends.
func TestTheProofStaysWhileThePasswordIsUnread(t *testing.T) {
	h, _ := newNetworkHarness(t)
	fastPasswords(h)
	setPassword(t, h, testPassword)
	token := h.signInTokenFrom(testRemote)
	id := sessionIDOf(token)

	held := holdPasswordFile(h)
	held.Store(true)
	h.clock.Advance(stampLife + time.Second)
	challenge := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	target := "/api/v1/ping?" + apitypes.PingChallengeParameter + "=" + challenge +
		"&" + apitypes.PingSessionParameter + "=" + string(id)
	rec := h.serve(request(http.MethodGet, target, withHost(h.host), withRemote(testRemote), withTLS()))
	wantStatus(t, rec, http.StatusOK)
	var ping apitypes.Ping
	if err := json.Unmarshal(rec.Body.Bytes(), &ping); err != nil {
		t.Fatal(err)
	}
	if ping.SessionProof == "" {
		t.Error("the ping gives no session proof while the password file cannot be read")
	}
	if !ping.PasswordSignIn {
		t.Error("the ping does not say that password sign-in is on while the password file cannot be read")
	}
	if h.srv.auth.sessions.alive(id) {
		t.Error("a session of the network that waits for the password file is alive")
	}
}
