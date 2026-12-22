package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// wantSignedIn checks that the request gets the answer of the meta route. The
// probe comes from this machine, so the transport check does not answer it.
func wantSignedIn(t *testing.T, h *harness, changes ...func(*http.Request)) {
	t.Helper()
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", append([]func(*http.Request){withRemote(testLocal)}, changes...)...))
	wantStatus(t, rec, http.StatusOK)
}

// wantSignedOut checks that the request gets 401 in the error shape. The probe
// comes from this machine, so the transport check does not answer it.
func wantSignedOut(t *testing.T, h *harness, changes ...func(*http.Request)) {
	t.Helper()
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", append([]func(*http.Request){withRemote(testLocal)}, changes...)...))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantBearerChallenge(t, rec)
}

// wantBearerChallenge checks that a 401 names the one scheme that the API
// takes, and nothing else.
func wantBearerChallenge(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Values("WWW-Authenticate"); len(got) != 1 || got[0] != "Bearer" {
		t.Errorf("WWW-Authenticate = %q, want the one value Bearer", got)
	}
}

func TestTokenFileIsCreated(t *testing.T) {
	h := newHarness(t)
	data, err := os.ReadFile(h.layout.AdminTokenFile())
	if err != nil {
		t.Fatalf("read the token file: %v", err)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Error("the token file does not end with a line break")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimSuffix(string(data), "\n"))
	if err != nil {
		t.Fatalf("the token is not base64url without padding: %v", err)
	}
	if len(raw) != 32 {
		t.Errorf("the token holds %d bytes, want 32", len(raw))
	}
	if bytes.Equal(raw, make([]byte, 32)) {
		t.Error("the token is all zero bytes")
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(h.layout.AdminTokenFile())
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode of the token file = %o, want 600", got)
		}
	}
}

func TestTokenComesFromTheRandomSource(t *testing.T) {
	source := make([]byte, 96)
	for i := range source {
		source[i] = byte(i)
	}
	h := newHarness(t, func(o *Options) { o.Rand = bytes.NewReader(source) })
	if want := base64.RawURLEncoding.EncodeToString(source[:32]); h.token != want {
		t.Error("the token is not the first 32 bytes of the random source")
	}
	// The run challenge takes the next 32 bytes, and the login code the
	// ones after it.
	if got, want := h.nonce().Nonce, base64.RawURLEncoding.EncodeToString(source[64:]); got != want {
		t.Error("the login code is not the next 32 bytes of the random source")
	}
}

// A session token comes from the random source as well, and a source that
// fails gives no session.
func TestSessionTokenComesFromTheRandomSource(t *testing.T) {
	source := make([]byte, 128)
	for i := range source {
		source[i] = byte(i)
	}
	h := newHarness(t, func(o *Options) { o.Rand = bytes.NewReader(source) })
	session := h.trade(h.nonce().Nonce)
	if want := base64.RawURLEncoding.EncodeToString(source[96:]); session.Token != want {
		t.Error("the session token is not the fourth 32 bytes of the random source")
	}

	// The source is empty now. A request for a login code fails in the
	// open: the server makes no code of fewer random bytes.
	rec := h.serve(request(http.MethodPost, "/api/v1/auth/nonce", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if got := h.sessionCount(); got != 1 {
		t.Errorf("the server holds %d sessions, want 1", got)
	}
}

func TestTwoHomesGetTwoTokens(t *testing.T) {
	a, b := newHarness(t), newHarness(t)
	if a.token == b.token {
		t.Fatal("two home directories got the same admin token")
	}
	wantSignedOut(t, a, withBearer(b.token))
}

func TestTokenFileIsKeptByALaterServer(t *testing.T) {
	first := newHarness(t)
	second := newHarnessIn(t, first.layout)
	if first.token != second.token {
		t.Fatal("the second server on the same home directory made a new token")
	}
	wantSignedIn(t, second, withBearer(first.token))
}

func TestUnusableTokenFileIsReplaced(t *testing.T) {
	const marker = "OLDTOKENCONTENT"
	std := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xff}, 16))
	tests := []struct {
		name    string
		content string
	}{
		{"an empty file", ""},
		{"only white space", " \n\t\n"},
		{"text that is not a token", marker},
		{"a token that is too short", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 31))},
		{"a token that is too long", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 33))},
		{"a token in standard base64", std},
		{"a token with padding", base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))},
		{"two tokens", strings.Repeat(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))+"\n", 2)},
		// The decoder of package base64 skips a line break, and no header
		// can carry one.
		{"a token with a line break in it", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))[:20] + "\n" +
			base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))[20:]},
		{"a very large file", strings.Repeat(marker, 1000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := newLayout(t)
			if err := os.WriteFile(layout.AdminTokenFile(), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newHarnessIn(t, layout)

			raw, err := base64.RawURLEncoding.Strict().DecodeString(h.token)
			if err != nil || len(raw) != 32 {
				t.Fatalf("the new token file does not hold a token: %v", err)
			}
			if strings.TrimSpace(tt.content) != "" && strings.Contains(tt.content, h.token) {
				t.Error("the new token is a part of the old file")
			}
			wantSignedIn(t, h, withBearer(h.token))
			// A line break cannot be in a header at all.
			if old := strings.TrimSpace(tt.content); old != "" && !strings.Contains(old, "\n") {
				wantSignedOut(t, h, withBearer(old))
			}

			log := h.logs.String()
			if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "admin token file is not usable") {
				t.Errorf("the log does not warn about the token file: %s", log)
			}
			if strings.Contains(log, marker) || strings.Contains(log, h.token) {
				t.Errorf("the log quotes a token file: %s", log)
			}
		})
	}
}

func TestValidTokenFileWithWhiteSpaceIsKept(t *testing.T) {
	layout := newLayout(t)
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if err := os.WriteFile(layout.AdminTokenFile(), []byte("  "+token+"\r\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarnessIn(t, layout)
	if h.token != token {
		t.Fatal("a token file with white space around the token was replaced")
	}
	wantSignedIn(t, h, withBearer(token))
	if strings.Contains(h.logs.String(), "level=WARN") {
		t.Errorf("the log warns about a good token file: %s", h.logs.String())
	}
}

// Another user of the machine must not be able to read the token. A token
// that other users could read counts as known to them.
func TestTokenFileThatOthersCanReadIsReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o660} {
		t.Run(fmt.Sprintf("mode %o", mode), func(t *testing.T) {
			layout := newLayout(t)
			old := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
			if err := os.WriteFile(layout.AdminTokenFile(), []byte(old+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			// WriteFile applies the umask, so set the mode afterwards.
			if err := os.Chmod(layout.AdminTokenFile(), mode); err != nil {
				t.Fatal(err)
			}

			h := newHarnessIn(t, layout)
			if h.token == old {
				t.Fatal("the server kept a token that other users can read")
			}
			wantSignedOut(t, h, withBearer(old))
			info, err := os.Stat(layout.AdminTokenFile())
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("mode of the new token file = %o, want 600", got)
			}
			if !strings.Contains(h.logs.String(), "other users of the machine can read it") {
				t.Errorf("the log does not give the reason: %s", h.logs.String())
			}
		})
	}
}

func TestTokenFileThatCannotBeReadIsAnError(t *testing.T) {
	layout := newLayout(t)
	// A folder in the place of the file: it exists, and it cannot be read
	// as a file or replaced by one.
	if err := os.Mkdir(layout.AdminTokenFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Layout: layout, ControlPort: testPort})
	if err == nil {
		srv.Close()
		t.Fatal("New built a server without an admin token")
	}
	if !strings.Contains(err.Error(), "admin token file") {
		t.Errorf("error = %q, want it to name the admin token file", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, which reads as a missing file", err)
	}
}

func TestBearerToken(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name          string
		authorization string
		ok            bool
	}{
		{"the admin token", "Bearer " + h.token, true},
		{"the scheme in lower case", "bearer " + h.token, true},
		{"the scheme in capitals", "BEARER " + h.token, true},
		{"two spaces after the scheme", "Bearer  " + h.token, true},

		{"no header", "", false},
		{"the scheme alone", "Bearer", false},
		{"the scheme and a space", "Bearer ", false},
		{"the token without a scheme", h.token, false},
		{"the token with the Basic scheme", "Basic " + h.token, false},
		{"the token as a Basic password", "Basic " + base64.StdEncoding.EncodeToString([]byte("spork:"+h.token)), false},
		{"a token of another server", "Bearer " + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)), false},
		{"the token with one more character", "Bearer " + h.token + "A", false},
		{"the token without its last character", "Bearer " + h.token[:len(h.token)-1], false},
		{"the first half of the token", "Bearer " + h.token[:len(h.token)/2], false},
		{"the token in other case", "Bearer " + swapCase(h.token), false},
		{"the token with a space at the end", "Bearer " + h.token + " ", false},
		{"the token twice", "Bearer " + h.token + " " + h.token, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var changes []func(*http.Request)
			if tt.authorization != "" {
				changes = append(changes, withHeader("Authorization", tt.authorization))
			}
			if tt.ok {
				wantSignedIn(t, h, changes...)
			} else {
				wantSignedOut(t, h, changes...)
			}
		})
	}
}

// swapCase changes the case of every letter, so the result differs from a
// token and has its length.
func swapCase(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z':
			return r - 'A' + 'a'
		case r >= '0' && r <= '8':
			return r + 1
		}
		return r
	}, s)
}

// The only credential is the Authorization header with the Bearer scheme. A
// token in an address ends up in logs and in the history of a browser, and
// a browser sends a cookie to every server on the loopback address.
func TestTokenIsNotAcceptedInOtherPlaces(t *testing.T) {
	h := newHarness(t)
	for name, token := range map[string]string{"the admin token": h.token, "a session token": h.signIn()} {
		t.Run(name, func(t *testing.T) {
			wantSignedIn(t, h, withBearer(token))

			// A token in the query string does not sign in, under any name.
			for _, parameter := range []string{"token", "access_token", "bearer", "authorization", "session", "code", "key"} {
				wantSignedOut(t, h, func(r *http.Request) { r.URL.RawQuery = parameter + "=" + token })
			}
			wantSignedOut(t, h, func(r *http.Request) { r.URL.RawQuery = "authorization=Bearer+" + token })
			wantSignedOut(t, h, func(r *http.Request) { r.URL.Fragment = "token=" + token })
			wantSignedOut(t, h, func(r *http.Request) { r.URL.User = url.UserPassword("spork", token) })

			wantSignedOut(t, h, withHeader("X-Admin-Token", token))
			wantSignedOut(t, h, withHeader("X-Session-Token", token))
			wantSignedOut(t, h, withHeader("X-Api-Key", token))
			wantSignedOut(t, h, withHeader("Proxy-Authorization", "Bearer "+token))
			wantSignedOut(t, h, withCookie(&http.Cookie{Name: "spork_session", Value: token}))
			wantSignedOut(t, h, withCookie(&http.Cookie{Name: "token", Value: token}))

			// No other scheme of the Authorization header signs in.
			for _, scheme := range []string{"Basic", "Token", "Digest", "Negotiate", "Bearer:", "Bearer\t"} {
				wantSignedOut(t, h, withHeader("Authorization", scheme+" "+token))
			}
			wantSignedOut(t, h, withHeader("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(token+":"))))

			// A body does not sign in either.
			rec := h.serve(request(http.MethodPost, "/api/v1/daemon/stop", withJSON(`{"token":"`+token+`"}`)))
			wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
		})
	}
	if got := h.daemon.Stops(); got != 0 {
		t.Errorf("a request without a bearer token stopped the daemon %d times", got)
	}
}

func TestNonceAnswer(t *testing.T) {
	h := newHarness(t)
	nonce := h.nonce()

	raw, err := base64.RawURLEncoding.Strict().DecodeString(nonce.Nonce)
	if err != nil || len(raw) != 32 {
		t.Errorf("the nonce is not 32 bytes in base64url: %v", err)
	}
	if want := "http://" + testHost + "/#code=" + nonce.Nonce; nonce.LoginURL != want {
		t.Errorf("login_url = %q, want %q", nonce.LoginURL, want)
	}
	if want := h.clock.Now().Add(60 * time.Second); !nonce.ExpiresAt.Equal(want) {
		t.Errorf("expires_at = %v, want %v", nonce.ExpiresAt, want)
	}
	if nonce.Nonce == h.token {
		t.Error("the nonce is the admin token")
	}
	if other := h.nonce(); other.Nonce == nonce.Nonce {
		t.Error("two requests got the same nonce")
	}

	// The login address always names the one origin of the server, on every
	// control port: the workbench keeps its session in the storage of that
	// origin.
	elsewhere := newHarness(t, func(o *Options) { o.ControlPort = 49152 })
	if got, want := elsewhere.nonce().LoginURL, "http://127.0.0.1:49152/#code="; !strings.HasPrefix(got, want) {
		t.Errorf("login_url = %q, want it to start with %q", got, want)
	}
}

// A browser sends the fragment of an address to no server. So the login
// code is in no request line, no Referer header and no log of any server.
// A code in the path or in the query would be in all three.
func TestLoginAddressHoldsTheCodeOnlyInItsFragment(t *testing.T) {
	h := newHarness(t)
	nonce := h.nonce()

	address, err := url.Parse(nonce.LoginURL)
	if err != nil {
		t.Fatalf("the login address %q is not an address: %v", nonce.LoginURL, err)
	}
	if address.Scheme != "http" || address.Host != testHost || address.Path != "/" {
		t.Errorf("the login address is %q, want the first page of the workbench", nonce.LoginURL)
	}
	if address.RawQuery != "" || address.ForceQuery {
		t.Errorf("the login address has the query %q, want none", address.RawQuery)
	}
	if strings.Contains(address.Path, nonce.Nonce) || address.User != nil {
		t.Errorf("the login address holds the code outside of its fragment: %q", nonce.LoginURL)
	}
	fragment, err := url.ParseQuery(address.Fragment)
	if err != nil {
		t.Fatalf("the fragment %q does not read as parameters: %v", address.Fragment, err)
	}
	if got := fragment.Get(apitypes.LoginCodeParameter); got != nonce.Nonce || len(fragment) != 1 {
		t.Errorf("the fragment is %q, want only the code under the name %q", address.Fragment, apitypes.LoginCodeParameter)
	}
	// The workbench reads the code from the fragment and trades it.
	h.trade(fragment.Get("code"))
}

// Only the holder of the admin token gets a login code. A session of the
// workbench cannot make itself a new session.
func TestNonceNeedsTheAdminToken(t *testing.T) {
	h := newHarness(t)
	session := h.signIn()

	rec := h.serve(request(http.MethodPost, "/api/v1/auth/nonce"))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)

	rec = h.serve(request(http.MethodPost, "/api/v1/auth/nonce", withBearer(session), withHeader("Origin", testOrigin)))
	info := wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if !strings.Contains(info.Message, "admin token") {
		t.Errorf("message = %q, want it to name the admin token", info.Message)
	}
	if got := len(h.srv.auth.nonces); got != 0 {
		t.Errorf("%d login codes wait after refused requests, want 0", got)
	}

	rec = h.serve(request(http.MethodGet, "/api/v1/auth/nonce", withBearer(h.token)))
	wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
}

func TestNonceWorksOnce(t *testing.T) {
	h := newHarness(t)
	nonce := h.nonce()

	first := h.trade(nonce.Nonce)
	wantSignedIn(t, h, withBearer(h.credential(first.Token, h.host)))

	// The second use comes from somebody who read the address in the
	// history of the browser.
	wantCodeRefused(t, h.serve(tradeRequest(nonce.Nonce)))
	if got := h.sessionCount(); got != 1 {
		t.Errorf("the server holds %d sessions, want 1", got)
	}
}

func TestNonceExpires(t *testing.T) {
	h := newHarness(t)

	inTime := h.nonce()
	h.clock.Advance(59 * time.Second)
	h.trade(inTime.Nonce)

	tooLate := h.nonce()
	h.clock.Advance(60 * time.Second)
	wantCodeRefused(t, h.serve(tradeRequest(tooLate.Nonce)))

	// A code that expired is gone. It does not start to work again when the
	// clock of the machine is set back.
	h.clock.Advance(-30 * time.Second)
	wantCodeRefused(t, h.serve(tradeRequest(tooLate.Nonce)))
}

// A code that is wrong, a code that was used and a code that is too old get
// one answer. So the answer tells nobody whether a code ever existed.
func TestWrongUsedAndLateCodesGetTheSameAnswer(t *testing.T) {
	h := newHarness(t)
	used := h.nonce()
	h.trade(used.Nonce)
	late := h.nonce()
	h.clock.Advance(61 * time.Second)
	wrong := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))

	var answers []string
	for _, code := range []string{wrong, used.Nonce, late.Nonce} {
		rec := h.serve(tradeRequest(code))
		wantCodeRefused(t, rec)
		wantBearerChallenge(t, rec)
		answers = append(answers, fmt.Sprint(rec.Code, rec.Header(), rec.Body.String()))
	}
	if answers[0] != answers[1] || answers[1] != answers[2] {
		t.Errorf("the three answers differ:\nwrong: %s\nused:  %s\nlate:  %s", answers[0], answers[1], answers[2])
	}
}

func TestSessionRouteRefusesWhatIsNotACode(t *testing.T) {
	h := newHarness(t)
	real := h.nonce()
	session := h.signIn()
	codes := map[string]string{
		"an empty code":               "",
		"a made-up code":              base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		"the admin token":             h.token,
		"a session token":             session,
		"a code with a character":     real.Nonce + "A",
		"the start of a code":         real.Nonce[:20],
		"a code with a space":         real.Nonce + " ",
		"a code in other case":        swapCase(real.Nonce),
		"the login address as a code": real.LoginURL,
	}
	for name, code := range codes {
		t.Run(name, func(t *testing.T) {
			wantCodeRefused(t, h.serve(tradeRequest(code)))
		})
	}
	t.Run("a body without the code", func(t *testing.T) {
		wantCodeRefused(t, h.serve(tradeRequest("", withJSON(`{}`))))
	})
	t.Run("the code under another name", func(t *testing.T) {
		rec := h.serve(tradeRequest("", withJSON(`{"nonce":"`+real.Nonce+`"}`)))
		wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	})
	t.Run("a code that is not a string", func(t *testing.T) {
		rec := h.serve(tradeRequest("", withJSON(`{"code":12345}`)))
		wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	})
	t.Run("no body", func(t *testing.T) {
		rec := h.serve(request(http.MethodPost, "/api/v1/auth/session", withHeader("Origin", testOrigin)))
		wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	})
	t.Run("the code in the query", func(t *testing.T) {
		rec := h.serve(request(http.MethodPost, "/api/v1/auth/session?code="+real.Nonce, withJSON(`{}`), withHeader("Origin", testOrigin)))
		wantCodeRefused(t, rec)
	})
	t.Run("a GET with the code in the query", func(t *testing.T) {
		// Only the POST is an open route. Without a sign-in the answer does
		// not say which methods a path has.
		rec := h.serve(request(http.MethodGet, "/api/v1/auth/session?code="+real.Nonce))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
		rec = h.serve(request(http.MethodGet, "/api/v1/auth/session?code="+real.Nonce, withBearer(h.token)))
		wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
	})

	if got := h.sessionCount(); got != 1 {
		t.Errorf("the server holds %d sessions after refused trades, want 1", got)
	}
	// None of the tries used the real code up.
	h.trade(real.Nonce)
}

// The session route needs no sign-in, and the checks in front of the API
// cover it. A page of another site that learned a login code cannot trade
// it, and cannot use it up.
func TestSessionRouteIsNotForAPageOfAnotherOrigin(t *testing.T) {
	h := newHarness(t)
	nonce := h.nonce()
	body := `{"code":"` + nonce.Nonce + `"}`
	tests := []struct {
		name     string
		req      *http.Request
		wantCode string
		status   int
	}{
		{
			"cross-site POST from a web page",
			tradeRequest(nonce.Nonce, withHeader("Origin", "https://attacker.example"), withHeader("Sec-Fetch-Site", "cross-site")),
			apitypes.CodeForbiddenOrigin, http.StatusForbidden,
		},
		{
			"cross-site POST that hides its origin",
			request(http.MethodPost, "/api/v1/auth/session", withJSON(body), withHeader("Sec-Fetch-Site", "cross-site")),
			apitypes.CodeForbiddenOrigin, http.StatusForbidden,
		},
		{
			"another local app on another port",
			tradeRequest(nonce.Nonce, withHeader("Origin", "http://127.0.0.1:5173"), withHeader("Sec-Fetch-Site", "same-site")),
			apitypes.CodeForbiddenOrigin, http.StatusForbidden,
		},
		{
			"DNS rebinding",
			tradeRequest(nonce.Nonce, withHost("attacker.example:7776"), withHeader("Origin", "http://attacker.example:7776")),
			apitypes.CodeForbiddenHost, http.StatusForbidden,
		},
		{
			"a page under localhost that another program serves",
			tradeRequest(nonce.Nonce, withHost("localhost:7776"), withHeader("Origin", "http://localhost:7776")),
			apitypes.CodeForbiddenHost, http.StatusForbidden,
		},
		{
			"a page under localhost that sends the code to the right address",
			tradeRequest(nonce.Nonce, withHeader("Origin", "http://localhost:7776"), withHeader("Sec-Fetch-Site", "cross-site")),
			apitypes.CodeForbiddenOrigin, http.StatusForbidden,
		},
		{
			"a preflight for the trade",
			request(http.MethodOptions, "/api/v1/auth/session", withHeader("Origin", "https://attacker.example"),
				withHeader("Access-Control-Request-Method", "POST"), withHeader("Access-Control-Request-Headers", "content-type")),
			apitypes.CodeMethodNotAllowed, http.StatusMethodNotAllowed,
		},
		{
			"a form post with text/plain",
			request(http.MethodPost, "/api/v1/auth/session", withBody("text/plain", body), withHeader("Origin", testOrigin)),
			apitypes.CodeUnsupportedMediaType, http.StatusUnsupportedMediaType,
		},
		{
			"a form post with URL encoding",
			request(http.MethodPost, "/api/v1/auth/session", withBody("application/x-www-form-urlencoded", "code="+nonce.Nonce)),
			apitypes.CodeUnsupportedMediaType, http.StatusUnsupportedMediaType,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := h.serve(tt.req)
			wantError(t, rec, tt.status, tt.wantCode)
			if strings.Contains(rec.Body.String(), `"token"`) {
				t.Errorf("the refused request got a session: %s", rec.Body.String())
			}
		})
	}
	if got := h.sessionCount(); got != 0 {
		t.Fatalf("the server holds %d sessions after refused requests, want 0", got)
	}
	// The code still works for the workbench.
	h.trade(nonce.Nonce)
}

func TestNonceCap(t *testing.T) {
	h := newHarness(t)
	var nonces []apitypes.NonceResponse
	for range maxNonces + 1 {
		nonces = append(nonces, h.nonce())
	}
	if got := len(h.srv.auth.nonces); got != maxNonces {
		t.Fatalf("%d codes wait, want %d", got, maxNonces)
	}

	// The oldest code made room for the newest one.
	wantCodeRefused(t, h.serve(tradeRequest(nonces[0].Nonce)))
	for i, nonce := range nonces[1:] {
		rec := h.serve(tradeRequest(nonce.Nonce))
		if rec.Code != http.StatusOK {
			t.Fatalf("code %d of the last %d: status = %d, want 200", i+1, maxNonces, rec.Code)
		}
	}
	if got := len(h.srv.auth.nonces); got != 0 {
		t.Errorf("%d codes wait after all were used, want 0", got)
	}
}

// A code that expired takes no place under the cap.
func TestNonceCapCountsOnlyCodesThatStillWork(t *testing.T) {
	h := newHarness(t)
	for range maxNonces {
		h.nonce()
	}
	h.clock.Advance(nonceLife)

	var fresh []apitypes.NonceResponse
	for range maxNonces {
		fresh = append(fresh, h.nonce())
	}
	if got := len(h.srv.auth.nonces); got != maxNonces {
		t.Fatalf("%d codes wait, want %d", got, maxNonces)
	}
	for i, nonce := range fresh {
		rec := h.serve(tradeRequest(nonce.Nonce))
		if rec.Code != http.StatusOK {
			t.Fatalf("fresh code %d: status = %d, want 200", i, rec.Code)
		}
	}
}

// The log of a whole sign-in must hold no token and no login code.
func TestLogHoldsNoSecret(t *testing.T) {
	h := newHarness(t)
	h.logs.Reset()

	nonce := h.nonce()
	session := h.trade(nonce.Nonce).Token
	h.serve(tradeRequest(nonce.Nonce))
	h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(session)))
	h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	h.serve(request(http.MethodGet, "/api/v1/meta", withBearer("WRONGTOKEN")))
	h.serve(request(http.MethodGet, "/api/v1/meta", withCookie(&http.Cookie{Name: "spork_session", Value: "WRONGCOOKIE"})))
	h.serve(request(http.MethodPost, "/api/v1/auth/logout", withBearer(session), withHeader("Origin", testOrigin)))
	h.serve(request(http.MethodPost, "/api/v1/daemon/stop", withBearer(h.token)))

	log := h.logs.String()
	if got := strings.Count(log, "msg=request"); got != 9 {
		t.Fatalf("the log has %d request records, want 9: %s", got, log)
	}
	secrets := map[string]string{
		"the admin token":           h.token,
		"the login code":            nonce.Nonce,
		"the session token":         session,
		"the digest of the session": fmt.Sprintf("%x", sha256.Sum256([]byte(session))),
		"a wrong token":             "WRONGTOKEN",
		"a wrong cookie":            "WRONGCOOKIE",
		"a body":                    `"code"`,
	}
	for name, secret := range secrets {
		if strings.Contains(log, secret) {
			t.Errorf("the log holds %s: %s", name, log)
		}
	}
}

// An answer must not hand the admin token back. Only the session route
// answers with a session token, once.
func TestAnswersHoldNoSecret(t *testing.T) {
	h := newHarness(t)
	session := h.signIn()
	requests := []*http.Request{
		request(http.MethodGet, "/api/v1/meta", withBearer(h.token)),
		request(http.MethodGet, "/api/v1/meta", withBearer(session)),
		request(http.MethodGet, "/api/v1/meta", withBearer(h.token+"x")),
		request(http.MethodGet, "/api/v1/meta", withBearer(session+"x")),
		request(http.MethodPost, "/api/v1/auth/nonce", withBearer(h.token)),
		request(http.MethodPost, "/api/v1/auth/nonce", withBearer(session)),
		tradeRequest(h.nonce().Nonce),
		tradeRequest(session),
		tradeRequest(h.token),
		request(http.MethodGet, "/api/v1/ping"),
		pingWith(newChallenge(t)),
		request(http.MethodPost, "/api/v1/auth/logout", withBearer(session), withJSON(`{"all":true}`)),
		request(http.MethodPost, "/api/v1/auth/logout", withBearer(session)),
		request(http.MethodPost, "/api/v1/auth/logout", withBearer(h.token), withJSON(`{"all":true}`)),
	}
	for _, req := range requests {
		rec := h.serve(req)
		answer := rec.Body.String() + fmt.Sprint(rec.Header())
		if strings.Contains(answer, h.token) {
			t.Errorf("%s %s answers with the admin token", req.Method, req.URL.Path)
		}
		if strings.Contains(answer, session) {
			t.Errorf("%s %s answers with the session token of the caller", req.Method, req.URL.Path)
		}
	}
}

// wantNotRefusedForSession checks that a request was not refused because of
// its session. Other answers, such as a bad body, are not this test's business.
func wantNotRefusedForSession(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), apitypes.CodeLocalSessionRequired) {
		t.Errorf("the request was refused for its session: %s", rec.Body.String())
	}
}

// TestASessionMadeOverTLSFromTheNetworkHasEveryRight: a session that signs in
// over HTTPS may change what a session of this machine may change.
func TestASessionMadeOverTLSFromTheNetworkHasEveryRight(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	token := h.signInOverTLSFrom(testRemote)

	put := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withTLS(), withJSON("{}")))
	wantNotRefusedForSession(t, put)
	if got := controlSettingsOfServer(t, h, withBearer(token), withRemote(testRemote), withTLS()); !got.CanChange {
		t.Error("can_change is false for a session made over HTTPS")
	}
}

// TestASessionMadeOverPlainHTTPFromTheNetworkIsLimited: a session that signed
// in over plain HTTP from the network stays limited, also when a later request
// comes over TLS. A plain request from the network never reaches a handler: the
// transport check answers it first. Below that check, requireLocal refuses it.
func TestASessionMadeOverPlainHTTPFromTheNetworkIsLimited(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	token := h.plainNetworkSession()

	put := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, put, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	below := h.serveBelowTransport(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, below, http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	overTLS := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withTLS(), withJSON("{}")))
	wantError(t, overTLS, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
}

// TestALocalSessionUsedOverPlainHTTPFromTheNetworkIsLimited: a session of this
// machine that another device sends over plain HTTP is limited (F10): the
// transport check refuses the request, and requireLocal refuses it below.
func TestALocalSessionUsedOverPlainHTTPFromTheNetworkIsLimited(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	token := h.signInFrom("127.0.0.1:4000")

	fromHere := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote("127.0.0.1:4000"), withJSON("{}")))
	wantNotRefusedForSession(t, fromHere)

	fromNetwork := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, fromNetwork, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	below := h.serveBelowTransport(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, below, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
}

// TestATLSSessionUsedOverPlainHTTPFromTheNetworkIsLimited: a session made over
// TLS is not limited for a request over TLS. A plain request from the network
// never reaches a handler, so the check below it is the one that sees it.
func TestATLSSessionUsedOverPlainHTTPFromTheNetworkIsLimited(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	token := h.signInOverTLSFrom(testRemote)

	put := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, put, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	below := h.serveBelowTransport(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, below, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
}

// TestTheAdminTokenIsNeverLimited: the admin token passes from the network, as
// it does on the machine, over HTTPS.
func TestTheAdminTokenIsNeverLimited(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))

	put := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withRemote(testRemote), withTLS(), withJSON("{}")))
	wantNotRefusedForSession(t, put)
}

// TestTheLimitedMessageNamesHTTPS: a limited caller reads the rule, and the
// rule names the way that is allowed.
func TestTheLimitedMessageNamesHTTPS(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	token := h.plainNetworkSession()
	rec := h.serveBelowTransport(request(http.MethodPut, "/api/v1/settings/control", withBearer(token), withRemote(testRemote), withJSON("{}")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	if !strings.Contains(rec.Body.String(), "HTTPS") {
		t.Errorf("the message does not name HTTPS: %s", rec.Body.String())
	}
}

// TestASessionSetsNoCookie: the API sets no cookie, over TLS or over plain HTTP
// on loopback, so there is no cookie to mark Secure, HttpOnly or SameSite. A
// session works only as the bearer token of the Authorization header.
func TestASessionSetsNoCookie(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	for _, rec := range []*httptest.ResponseRecorder{
		h.serve(tradeRequest(h.nonce().Nonce, withRemote(testRemote), withTLS())),
		h.serve(tradeRequest(h.nonce().Nonce, withRemote(testLocal))),
	} {
		wantStatus(t, rec, http.StatusOK)
		if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Errorf("a sign-in set cookies: %q", got)
		}
	}
	token := h.signInOverTLSFrom(testRemote)
	onlyCookie := h.serve(request(http.MethodGet, "/api/v1/meta", withRemote(testLocal), withTLS(),
		withCookie(&http.Cookie{Name: "spork_session", Value: token})))
	wantError(t, onlyCookie, http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

// An admin token file that cannot be read stops the start with a
// *store.NotReadError. Neither file changes, and the error names neither the
// path nor the token. The next start works with the same token.
func TestAnUnreadAdminTokenIsKept(t *testing.T) {
	first := newHarness(t)
	first.signInToken()
	tokenBefore := mustReadAuthFile(t, first.layout.AdminTokenFile())
	sessionsBefore := mustReadAuthFile(t, first.sessionsPath())

	var held atomic.Bool
	held.Store(true)
	_, err := New(Options{Layout: first.layout, ControlPort: testPort,
		seams: storeSeams{readToken: heldStoreReads(&held)}})
	if err == nil {
		t.Fatal("New built a server while the admin token file cannot be read")
	}
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("error = %v, want a *store.NotReadError", err)
	}
	if want := filepath.Join("run", "admin.token"); unread.File != want {
		t.Errorf("file = %q, want %q", unread.File, want)
	}
	if strings.Contains(err.Error(), first.layout.Home) {
		t.Error("the error names the home folder")
	}
	if strings.Contains(err.Error(), first.token) {
		t.Error("the error holds the admin token")
	}
	if got := mustReadAuthFile(t, first.layout.AdminTokenFile()); !bytes.Equal(got, tokenBefore) {
		t.Error("the token file changed while it cannot be read")
	}
	if got := mustReadAuthFile(t, first.sessionsPath()); !bytes.Equal(got, sessionsBefore) {
		t.Error("the session file changed while the token file cannot be read")
	}

	held.Store(false)
	srv, err := New(Options{Layout: first.layout, ControlPort: testPort})
	if err != nil {
		t.Fatalf("the next start: %v", err)
	}
	srv.Close()
}

// mustReadAuthFile returns the bytes of a file of the test home.
func mustReadAuthFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// While the admin token file cannot be read, a request that presents a token
// gets 503 state_unreadable: the right token, a wrong one and a token that is no
// session. A session works, and a request without a token gets 401 as before.
// The file is read at most once every tokenReadGap. The answer comes back when
// the file reads again, and a missing file does not stop the token.
func TestAnUnreadAdminTokenAnswers503ToATokenRequest(t *testing.T) {
	first := newHarness(t)
	signIn := first.signInToken()
	var held atomic.Bool
	var reads atomic.Int32
	h := newHarnessIn(t, first.layout, func(o *Options) {
		o.seams = storeSeams{readToken: func(path string) ([]byte, error) {
			reads.Add(1)
			return heldStoreReads(&held)(path)
		}}
	})
	session := h.credential(signIn, h.host)
	wantFile := filepath.Join("run", "admin.token")
	held.Store(true)

	for _, c := range []struct{ name, token string }{
		{"the admin token", h.token},
		{"a token that is no session", "invented-wrong-token"},
	} {
		rec := h.serve(request(http.MethodGet, "/api/v1/meta", withRemote(testLocal), withBearer(c.token)))
		info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
		if got := info.Detail["file"]; got != wantFile {
			t.Errorf("%s: detail file = %v, want %q", c.name, got, wantFile)
		}
		if strings.Contains(rec.Body.String(), h.token) {
			t.Errorf("%s: the answer holds the admin token", c.name)
		}
	}
	if !h.use(session) {
		t.Error("a session does not work while the admin token file cannot be read")
	}
	wantSignedOut(t, h)

	// Within the gap, the last answer stays and the file is not read again.
	held.Store(false)
	before := reads.Load()
	h.clock.Advance(tokenReadGap / 2)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withRemote(testLocal), withBearer(h.token)))
	wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
	if got := reads.Load(); got != before {
		t.Errorf("the file was read %d more times within the gap, want none", got-before)
	}

	h.clock.Advance(tokenReadGap)
	wantSignedIn(t, h, withBearer(h.token))

	if err := os.Remove(h.layout.AdminTokenFile()); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(tokenReadGap)
	wantSignedIn(t, h, withBearer(h.token))
}
