package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
)

// newChallenge returns a challenge as the Go client and the workbench make
// one.
func newChallenge(t *testing.T) string {
	t.Helper()
	challenge, err := proof.NewChallenge(rand.Reader)
	if err != nil {
		t.Fatalf("make a challenge: %v", err)
	}
	return challenge
}

// serverKey returns the key with which a client that read the admin token
// checks the proof of the daemon.
func serverKey(t *testing.T, token string) *proof.Key {
	t.Helper()
	key, err := proof.ServerKey(token)
	if err != nil {
		t.Fatalf("derive the key of the server proof: %v", err)
	}
	return key
}

// sessionKey returns the key with which a workbench that holds a session
// token checks the session proof of the daemon.
func sessionKey(t *testing.T, sessionToken string) *proof.Key {
	t.Helper()
	key, err := proof.SessionKey(proof.SessionDigest(sessionToken))
	if err != nil {
		t.Fatalf("derive the key of the session proof: %v", err)
	}
	return key
}

// publicID returns the public ID of the session of a session token, as the
// workbench computes it. A credential holds the same ID, so the helper takes
// either form: the ID is the part of the credential before its separator.
func publicID(sessionToken string) string {
	if id, _, ok := proof.SplitCredential(sessionToken); ok {
		return id
	}
	return proof.SessionID(proof.SessionDigest(sessionToken))
}

// pingWith builds a ping with a challenge, without a sign-in.
func pingWith(challenge string, changes ...func(*http.Request)) *http.Request {
	return request(http.MethodGet, "/api/v1/ping?challenge="+url.QueryEscape(challenge), changes...)
}

// pingFor builds a ping with a challenge that names a session by its public
// ID, without a sign-in.
func pingFor(challenge, session string, changes ...func(*http.Request)) *http.Request {
	query := url.Values{"challenge": {challenge}, "session": {session}}
	return request(http.MethodGet, "/api/v1/ping?"+query.Encode(), changes...)
}

// pingOf reads the answer of a ping that the server took.
func pingOf(t *testing.T, rec *httptest.ResponseRecorder) apitypes.Ping {
	t.Helper()
	wantStatus(t, rec, http.StatusOK)
	var ping apitypes.Ping
	if err := json.Unmarshal(rec.Body.Bytes(), &ping); err != nil {
		t.Fatalf("read the answer of the ping: %v", err)
	}
	if ping.App != apitypes.AppName {
		t.Errorf("app = %q, want %q", ping.App, apitypes.AppName)
	}
	return ping
}

// proofOf reads the server proof from the answer of a ping.
func proofOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	ping := pingOf(t, rec)
	if ping.Proof == "" {
		t.Fatalf("the answer of a ping with a challenge has no proof: %s", rec.Body.String())
	}
	return ping.Proof
}

// wantNoProof checks that an answer holds neither proof.
func wantNoProof(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, field := range []string{`"proof"`, `"session_proof"`} {
		if strings.Contains(rec.Body.String(), field) {
			t.Errorf("the answer holds the field %s: %s", field, rec.Body.String())
		}
	}
}

// The daemon proves that it knows the admin token, so a client can check
// the program at the address of the run file before it sends the token.
func TestPingProvesThatTheDaemonKnowsTheAdminToken(t *testing.T) {
	h := newHarness(t)
	key := serverKey(t, h.token)

	challenge := newChallenge(t)
	rec := h.serve(pingWith(challenge))
	if !key.Check(challenge, testHost, proofOf(t, rec)) {
		t.Fatal("the proof of the daemon does not pass the check of a client with the same token file")
	}
	// The route needs no sign-in, so its answer must hold nothing of the
	// token.
	if strings.Contains(rec.Body.String(), h.token) {
		t.Error("the answer of the ping holds the admin token")
	}
	if strings.Contains(rec.Body.String(), `"session_proof"`) {
		t.Errorf("a ping that names no session got a session proof: %s", rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// A program that kept the answer of the daemon to one challenge cannot
// answer the challenge of a client with it.
func TestPingProofForOneChallengeIsUselessForAnother(t *testing.T) {
	h := newHarness(t)
	key := serverKey(t, h.token)

	first, second := newChallenge(t), newChallenge(t)
	old := proofOf(t, h.serve(pingWith(first)))
	if key.Check(second, testHost, old) {
		t.Error("the proof for one challenge passes for another challenge")
	}
	fresh := proofOf(t, h.serve(pingWith(second)))
	if fresh == old {
		t.Error("two challenges got the same proof")
	}
	if !key.Check(second, testHost, fresh) {
		t.Error("the proof for the second challenge does not pass")
	}
	// The same challenge gets the same proof: the daemon keeps no state
	// for the route.
	if again := proofOf(t, h.serve(pingWith(first))); again != old {
		t.Error("one challenge got two proofs")
	}
}

// A daemon of another home, or of another user, has another token file. It
// answers the ping as Spork, and its proof must not pass.
func TestPingProofOfAServerWithAnotherTokenFileFails(t *testing.T) {
	h, other := newHarness(t), newHarness(t)
	key := serverKey(t, h.token)

	challenge := newChallenge(t)
	if key.Check(challenge, testHost, proofOf(t, other.serve(pingWith(challenge)))) {
		t.Error("the proof of a server with another token file passes")
	}
}

// Relay: a program on the port of a stale run file passes the challenge of a
// client on to the daemon of the same home, which now listens on another
// port. The daemon signs the host that it answers under, and that is its own
// address. So its proof does not pass for the address that the client
// talks to, and the daemon refuses to answer under that address.
func TestPingProofRelayedFromADaemonOnAnotherPortFails(t *testing.T) {
	layout := newLayout(t)
	h := newHarnessIn(t, layout)
	elsewhere := newHarnessIn(t, layout, func(o *Options) { o.ControlPort = testPort + 1 })
	if h.token != elsewhere.token {
		t.Fatal("two servers on one home have two admin tokens")
	}
	key := serverKey(t, h.token)
	challenge := newChallenge(t)

	// The relay asks the daemon under the address of the daemon.
	relayed := proofOf(t, elsewhere.serve(pingWith(challenge, withHost(elsewhere.host))))
	if key.Check(challenge, testHost, relayed) {
		t.Error("the proof of the daemon on port 7777 passes for a client that talks to port 7776")
	}
	if !key.Check(challenge, elsewhere.host, relayed) {
		t.Error("the proof of the daemon on port 7777 does not pass for its own address")
	}

	// The relay asks the daemon under the address that the client talks to.
	rec := elsewhere.serve(pingWith(challenge, withHost(testHost)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	wantNoProof(t, rec)
}

// Another user of the machine binds the IPv6 loopback address with the
// control port. A browser that opens localhost can reach that program
// first. Its page then passes a challenge on to the daemon under the host
// localhost. The daemon must not sign for that host: the page would hold a
// proof for its own origin.
func TestPingUnderLocalhostGetsNoProof(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	challenge := newChallenge(t)
	hosts := map[string]string{
		"localhost":                 "localhost:7776",
		"localhost in capitals":     "LOCALHOST:7776",
		"the IPv6 loopback address": "[::1]:7776",
	}
	for name, host := range hosts {
		t.Run(name, func(t *testing.T) {
			for what, req := range map[string]*http.Request{
				"a ping":                  request(http.MethodGet, "/api/v1/ping", withHost(host)),
				"a ping with a challenge": pingWith(challenge, withHost(host)),
				"a ping for a session":    pingFor(challenge, publicID(sessionToken), withHost(host)),
				"a ping from its own page": pingFor(challenge, publicID(sessionToken), withHost(host),
					withHeader("Origin", "http://"+strings.ToLower(host)), withHeader("Sec-Fetch-Site", "same-origin")),
			} {
				rec := h.serve(req)
				info := wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
				if !strings.Contains(info.Message, testOrigin) {
					t.Errorf("%s: message = %q, want it to name the right address %s", what, info.Message, testOrigin)
				}
				wantNoProof(t, rec)
				if strings.Contains(rec.Body.String(), `"app"`) {
					t.Errorf("%s: the refused ping says that this is Spork: %s", what, rec.Body.String())
				}
			}
		})
	}
}

// The route needs no sign-in. So the daemon answers nothing but a challenge
// of the right size, and a caller cannot make it sign a text.
func TestPingRefusesWhatIsNotAChallenge(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	raw := bytes.Repeat([]byte{0xfb, 0xff}, 16)
	tests := map[string]string{
		"an empty challenge":             "",
		"a challenge of 31 bytes":        base64.RawURLEncoding.EncodeToString(raw[:31]),
		"a challenge of 33 bytes":        base64.RawURLEncoding.EncodeToString(append(bytes.Clone(raw), 1)),
		"a challenge with padding":       base64.URLEncoding.EncodeToString(raw),
		"a challenge in standard base64": base64.RawStdEncoding.EncodeToString(raw),
		"a challenge with a line break":  base64.RawURLEncoding.EncodeToString(raw) + "\n",
		"a challenge with a line in it":  base64.RawURLEncoding.EncodeToString(raw)[:42] + "\nx",
		"text":                           "please sign this",
	}
	for name, challenge := range tests {
		t.Run(name, func(t *testing.T) {
			for _, req := range []*http.Request{pingWith(challenge), pingFor(challenge, publicID(sessionToken))} {
				rec := h.serve(req)
				info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
				if info.Detail["parameter"] != "challenge" {
					t.Errorf("detail = %v, want the name of the parameter", info.Detail)
				}
				wantNoProof(t, rec)
			}
		})
	}
}

// A page of another site cannot make the daemon answer challenges either:
// the checks on the origin cover the open routes.
func TestPingProofIsNotForAPageOfAnotherOrigin(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	challenge := newChallenge(t)
	for name, change := range map[string]func(*http.Request){
		"a page of another site":       withHeader("Origin", "https://attacker.example"),
		"a script tag of another site": withHeader("Sec-Fetch-Site", "cross-site"),
		"another local app":            withHeader("Origin", "http://127.0.0.1:5173"),
		"a page under localhost":       withHeader("Origin", "http://localhost:7776"),
		"DNS rebinding":                withHost("attacker.example:7776"),
	} {
		t.Run(name, func(t *testing.T) {
			for _, req := range []*http.Request{pingWith(challenge, change), pingFor(challenge, publicID(sessionToken), change)} {
				rec := h.serve(req)
				wantStatus(t, rec, http.StatusForbidden)
				wantNoProof(t, rec)
			}
		})
	}
}

// The run challenge comes with a session proof and with nothing else. It is
// the same for every answer of one run, and it differs for the next run.
func TestPingGivesTheRunOnlyWithASession(t *testing.T) {
	h := newHarness(t)
	token := h.signInToken()
	id := publicID(token)
	challenge := newChallenge(t)

	cases := map[string]*http.Request{
		"no challenge":               request(http.MethodGet, "/api/v1/ping"),
		"a challenge and no session": pingWith(challenge),
		"a session that is unknown":  pingFor(challenge, publicID("no-session-has-this-token")),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if got := pingOf(t, h.serve(req)).Run; got != "" {
				t.Errorf("the ping gives a run: %q", got)
			}
		})
	}

	known := pingOf(t, h.serve(pingFor(challenge, id)))
	if known.Run == "" || known.Run != h.srv.auth.sessions.run {
		t.Fatalf("the ping with a session gives the run %q, want the run of this daemon", known.Run)
	}
	if !proof.ValidChallenge(known.Run) {
		t.Errorf("the run %q is not a challenge", known.Run)
	}
	if again := pingOf(t, h.serve(pingFor(newChallenge(t), id))).Run; again != known.Run {
		t.Error("the run differs between two answers of one run")
	}

	next := newHarnessIn(t, h.layout)
	if got := pingOf(t, next.serve(pingFor(challenge, id))).Run; got == known.Run || got == "" {
		t.Error("the run of the next daemon is the run of the old one")
	}
	if strings.Contains(h.logs.String(), known.Run) || strings.Contains(next.logs.String(), known.Run) {
		t.Error("the run challenge is in the log")
	}
}

// The log of the daemon holds no query string, so it holds no challenge and
// no public ID of a session.
func TestPingChallengeIsNotInTheLog(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	h.logs.Reset()
	challenge := newChallenge(t)
	ping := pingOf(t, h.serve(pingFor(challenge, publicID(sessionToken))))
	if ping.Proof == "" || ping.SessionProof == "" {
		t.Fatalf("the ping got no proofs: %+v", ping)
	}
	log := h.logs.String()
	if !strings.Contains(log, "path=/api/v1/ping status=200") {
		t.Fatalf("the log lacks the record of the ping: %s", log)
	}
	for name, text := range map[string]string{
		"the challenge":                challenge,
		"the proof":                    ping.Proof,
		"the session proof":            ping.SessionProof,
		"the public ID of the session": publicID(sessionToken),
	} {
		if strings.Contains(log, text) {
			t.Errorf("the log holds %s: %s", name, log)
		}
	}
}

// The daemon proves to a workbench that it knows the session of the
// workbench, so a page never sends its session token to another program
// that took the port.
func TestPingProvesThatTheDaemonKnowsTheSession(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signInToken()
	key := sessionKey(t, sessionToken)

	challenge := newChallenge(t)
	rec := h.serve(pingFor(challenge, publicID(sessionToken),
		withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin")))
	ping := pingOf(t, rec)
	if !key.Check(challenge, testHost, ping.SessionProof) {
		t.Fatalf("the session proof does not pass the check of the workbench: %s", rec.Body.String())
	}
	// The answer still holds the server proof, for a caller that checks
	// both.
	if !serverKey(t, h.token).Check(challenge, testHost, ping.Proof) {
		t.Error("the server proof of a ping that names a session does not pass")
	}
	if ping.Proof == ping.SessionProof {
		t.Error("the server proof and the session proof are the same text")
	}
	// The route needs no sign-in, so its answer must hold nothing that
	// signs in.
	for name, secret := range map[string]string{"the session token": sessionToken, "the admin token": h.token} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("the answer of the ping holds %s", name)
		}
	}
}

// A program that kept a session proof cannot answer another challenge with
// it, and the proof of one session says nothing about another session.
func TestSessionProofIsForOneChallengeAndOneSession(t *testing.T) {
	h := newHarness(t)
	first, second := h.signInToken(), h.signInToken()
	challenge, other := newChallenge(t), newChallenge(t)

	proofOfFirst := pingOf(t, h.serve(pingFor(challenge, publicID(first)))).SessionProof
	proofOfSecond := pingOf(t, h.serve(pingFor(challenge, publicID(second)))).SessionProof
	if proofOfFirst == "" || proofOfSecond == "" {
		t.Fatal("a session that is alive got no session proof")
	}
	if !sessionKey(t, first).Check(challenge, testHost, proofOfFirst) {
		t.Error("the proof of the first session does not pass for its workbench")
	}
	if sessionKey(t, second).Check(challenge, testHost, proofOfFirst) {
		t.Error("the proof of one session passes for the workbench of another session")
	}
	if sessionKey(t, first).Check(other, testHost, proofOfFirst) {
		t.Error("the session proof for one challenge passes for another challenge")
	}
	// The admin token is not a session: its key does not check a session
	// proof, and the session key does not check the server proof.
	if serverKey(t, h.token).Check(challenge, testHost, proofOfFirst) {
		t.Error("the session proof passes as the server proof")
	}
	if sessionKey(t, first).Check(challenge, testHost, proofOf(t, h.serve(pingWith(challenge)))) {
		t.Error("the server proof passes as a session proof")
	}
}

// A session proof relayed from a daemon on another port fails for the same
// reason as the server proof: the daemon signs its own address.
func TestSessionProofRelayedFromADaemonOnAnotherPortFails(t *testing.T) {
	layout := newLayout(t)
	h := newHarnessIn(t, layout)
	sessionToken := h.signInToken()
	// A daemon on the same home knows the session.
	elsewhere := newHarnessIn(t, layout, func(o *Options) { o.ControlPort = testPort + 1 })
	key := sessionKey(t, sessionToken)
	challenge := newChallenge(t)

	relayed := pingOf(t, elsewhere.serve(pingFor(challenge, publicID(sessionToken), withHost(elsewhere.host)))).SessionProof
	if relayed == "" {
		t.Fatal("the daemon on the same home does not know the session")
	}
	if key.Check(challenge, testHost, relayed) {
		t.Error("the session proof of the daemon on port 7777 passes for a workbench at port 7776")
	}
	if !key.Check(challenge, elsewhere.host, relayed) {
		t.Error("the session proof of the daemon on port 7777 does not pass for its own address")
	}
}

// A session that the daemon does not know gets no session proof and no
// error. The answer is the one of a ping that names no session.
func TestPingForAnUnknownSessionGetsNoSessionProofAndNoError(t *testing.T) {
	// The random source is fixed, so the public ID of the session is the
	// same in every run, and it holds lower-case letters.
	h := newHarness(t, func(o *Options) { o.Rand = &countingBytes{} })
	sessionToken := h.signIn()
	if id := publicID(sessionToken); strings.ToUpper(id) == id {
		t.Fatalf("the public ID %q has no lower-case letter, so the test cannot change its case", id)
	}
	challenge := newChallenge(t)
	plain := h.serve(pingWith(challenge)).Body.String()
	if known := h.serve(pingFor(challenge, publicID(sessionToken))).Body.String(); known == plain {
		t.Fatal("the session of the test got no session proof")
	}

	unknown := map[string]string{
		"the ID of a session that never was": publicID("no-session-has-this-token"),
		"an empty value":                     "",
		"text":                               "not-an-id",
		"the session token itself":           sessionToken,
		"the digest of the token in hex":     strings.Repeat("ab", 32),
		"the ID with a letter more":          publicID(sessionToken) + "A",
		"the ID in capitals":                 strings.ToUpper(publicID(sessionToken)),
		"a very long value":                  strings.Repeat("A", 4096),
	}
	for name, session := range unknown {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(pingFor(challenge, session))
			wantStatus(t, rec, http.StatusOK)
			if got := rec.Body.String(); got != plain {
				t.Errorf("answer = %s, want the answer of a ping that names no session: %s", got, plain)
			}
		})
	}

	// Without a challenge there is nothing to sign.
	rec := h.serve(request(http.MethodGet, "/api/v1/ping?session="+publicID(sessionToken)))
	wantStatus(t, rec, http.StatusOK)
	wantNoProof(t, rec)
}

// A session that has ended gets no session proof: its workbench learns that
// it must sign in again, and sends its old token to nobody.
func TestSessionThatEndedGetsNoSessionProof(t *testing.T) {
	challenge := newChallenge(t)
	sessionProof := func(h *harness, sessionToken string) string {
		h.t.Helper()
		return pingOf(h.t, h.serve(pingFor(challenge, publicID(sessionToken)))).SessionProof
	}

	t.Run("signed out", func(t *testing.T) {
		h := newHarness(t)
		gone, stays := h.signIn(), h.signIn()
		wantStatus(t, h.serve(logout(gone, "")), http.StatusNoContent)
		if got := sessionProof(h, gone); got != "" {
			t.Error("a session that signed out got a session proof")
		}
		if got := sessionProof(h, stays); got == "" {
			t.Error("the other session got no session proof")
		}
	})
	t.Run("every session ended by the admin token", func(t *testing.T) {
		h := newHarness(t)
		gone := h.signIn()
		wantStatus(t, h.serve(logout(h.token, `{"all": true}`)), http.StatusNoContent)
		if got := sessionProof(h, gone); got != "" {
			t.Error("a session that the admin token ended got a session proof")
		}
	})
	t.Run("not used for 30 days", func(t *testing.T) {
		h := newHarness(t)
		gone := h.signIn()
		h.clock.Advance(30*24*time.Hour - time.Second)
		if got := sessionProof(h, gone); got == "" {
			t.Fatal("a session got no session proof one second before it ends")
		}
		h.clock.Advance(time.Second)
		if got := sessionProof(h, gone); got != "" {
			t.Error("a session that ran out got a session proof")
		}
	})
	t.Run("ended at the start of the daemon", func(t *testing.T) {
		layout := newLayout(t)
		gone := newHarnessIn(t, layout).signIn()
		h := newHarnessIn(t, layout, func(o *Options) { o.EndSessions = true })
		if got := sessionProof(h, gone); got != "" {
			t.Error("a session that the new daemon ended got a session proof")
		}
	})
}

// Whoever knows the public ID of a session can ask for its proof. That must
// not keep the session alive: only its token does.
func TestPingForASessionIsNotAUseOfTheSession(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	challenge := newChallenge(t)

	// A ping every day, for 29 days and 23 hours.
	for range 29 {
		h.clock.Advance(24 * time.Hour)
		if pingOf(t, h.serve(pingFor(challenge, publicID(sessionToken)))).SessionProof == "" {
			t.Fatal("a session that is alive got no session proof")
		}
	}
	h.clock.Advance(23 * time.Hour)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(sessionToken)))
	wantStatus(t, rec, http.StatusOK)

	// The same again, and one hour more: no token came for 30 days.
	other := h.signIn()
	for range 29 {
		h.clock.Advance(24 * time.Hour)
		h.serve(pingFor(challenge, publicID(other)))
	}
	h.clock.Advance(24 * time.Hour)
	rec = h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(other)))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

// countingBytes is a random source for the vectors: it gives the bytes
// first, first+1 and so on.
type countingBytes struct{ next byte }

func (c *countingBytes) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = c.next
		c.next++
	}
	return len(p), nil
}

// The test vectors of package proof, as the server gives them. The workbench
// checks the same values with the crypto of the browser, so the two sides
// agree byte for byte. The inputs are counting bytes: the admin token holds
// the bytes 0x00 to 0x1f, the session token 0x20 to 0x3f, and the challenge
// 0x40 to 0x5f.
func TestPingGivesTheTestVectorsOfTheProofs(t *testing.T) {
	const (
		adminToken   = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
		sessionToken = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8"
		sessionID    = "dj6Wt7EcokS60BUMF76kHw"
		challenge    = "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8"
	)
	tests := []struct {
		port             int
		wantProof        string
		wantSessionProof string
	}{
		{7776, "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8", "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo"},
		{49152, "Jo5SZgQ2GNYQPf7d2krwgvxbS9p8c822hh_uu23k7sE", "E4bIRcX6ubTPWoshmxVAAqj3HyosYz6ORZCzwsTm1XI"},
	}
	for _, tt := range tests {
		layout := newLayout(t)
		if err := os.WriteFile(layout.AdminTokenFile(), []byte(adminToken+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// The run challenge and the login code take the first 64 random
		// bytes, and the session token the next 32.
		random := io.MultiReader(bytes.NewReader(make([]byte, 64)), &countingBytes{next: 0x20})
		h := newHarnessIn(t, layout, func(o *Options) {
			o.ControlPort = tt.port
			o.Rand = random
		})
		if h.token != adminToken {
			t.Fatal("the server did not take the admin token of the vectors")
		}
		if got := h.signInToken(); got != sessionToken {
			t.Fatalf("session token = %q, want the one of the vectors", got)
		}
		if got := publicID(sessionToken); got != sessionID {
			t.Fatalf("public ID = %q, want %q", got, sessionID)
		}

		ping := pingOf(t, h.serve(pingFor(challenge, sessionID, withHost(h.host))))
		if ping.Proof != tt.wantProof {
			t.Errorf("port %d: proof = %q, want %q", tt.port, ping.Proof, tt.wantProof)
		}
		if ping.SessionProof != tt.wantSessionProof {
			t.Errorf("port %d: session proof = %q, want %q", tt.port, ping.SessionProof, tt.wantSessionProof)
		}
	}
}
