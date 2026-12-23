package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// routeRule is one route of a list of the guard test and the reason for it.
type routeRule struct {
	pattern string
	reason  string
}

// localOnly are the writing routes that a limited session may not call. Each
// one answers 403 local_session_required to a limited session. These routes
// change what Spork runs, who can connect, or another program.
var localOnly = []routeRule{
	{"PUT /api/v1/auth/password", "sets the workbench password"},
	{"DELETE /api/v1/auth/password", "clears the workbench password"},
	{"PUT /api/v1/settings/control", "changes the workbench address"},
	{"PUT /api/v1/settings/gateway", "changes the address of the gateway"},
	{"POST /api/v1/gateway/keys", "creates a gateway key"},
	{"DELETE /api/v1/gateway/keys/{id}", "revokes a gateway key"},
	{"PUT /api/v1/settings/engines", "changes the engine folders"},
	{"POST /api/v1/engines/{engine}/installs", "starts an engine install, which runs downloaded code"},
	{"DELETE /api/v1/engines/{engine}/installs/{job}", "cancels an engine install"},
	{"PUT /api/v1/engines/{engine}/repository", "changes the repository of an engine"},
	{"DELETE /api/v1/engines/{engine}/installations/{id}", "removes an engine copy, which can delete its folder"},
	{"POST /api/v1/doctor/fixes/{id}/preview", "previews a fix that changes a setting of Windows"},
	{"POST /api/v1/doctor/fixes/{id}/apply", "applies a fix that changes a setting of Windows"},
	{"POST /api/v1/doctor/fixes/{id}/undo", "undoes a fix that changes a setting of Windows"},
	{"POST /api/v1/integrations/{id}/preview", "previews the setup of a coding agent"},
	{"POST /api/v1/integrations/{id}/apply", "sets up a coding agent"},
	{"POST /api/v1/integrations/{id}/undo", "undoes the setup of a coding agent"},
	{"POST /api/v1/integrations/{id}/test", "tests the setup of a coding agent"},
}

// openToLimited are the writing routes that a limited session may call. They
// manage Spork: its models, downloads, settings of its own, benchmarks, usage,
// notifications and the daemon itself.
var openToLimited = []routeRule{
	{"POST /api/v1/auth/logout", "ends the session of the caller"},
	{"POST /api/v1/daemon/stop", "stops Spork, which the workbench of a session may do"},
	{"POST /api/v1/models/{id}/fit", "calculates whether a model fits; it changes nothing on the daemon"},
	{"PUT /api/v1/models/{id}/settings", "sets the launch settings of a model"},
	{"DELETE /api/v1/models/{id}/settings", "clears the launch settings of a model"},
	{"PUT /api/v1/models/{id}/settings/proposal", "saves a proposal of launch settings for a model"},
	{"PUT /api/v1/models/{id}/recipes/{name}", "saves a recipe of a model"},
	{"DELETE /api/v1/models/{id}/recipes/{name}", "deletes a recipe of a model"},
	{"PUT /api/v1/models/{id}/facts", "sets the facts of a model"},
	{"DELETE /api/v1/models/{id}/facts", "clears the facts of a model"},
	{"POST /api/v1/engines/{engine}/default", "sets the default engine copy"},
	{"POST /api/v1/engines/{engine}/installations/{id}/check", "checks an engine copy and reports its problems"},
	{"POST /api/v1/fleet/instances", "starts an instance of a model"},
	{"DELETE /api/v1/fleet/instances/{id}", "stops an instance of a model"},
	{"PUT /api/v1/fleet/policy", "sets the unload rules"},
	{"POST /api/v1/chat/completions", "sends a chat request"},
	{"PUT /api/v1/settings/models", "changes the model folders"},
	{"POST /api/v1/usage/clear", "clears the usage record"},
	{"POST /api/v1/bench", "starts a benchmark"},
	{"POST /api/v1/bench/{id}/cancel", "cancels a benchmark"},
	{"POST /api/v1/bench/report", "builds a report of benchmark runs"},
	{"POST /api/v1/hub/downloads", "adds a download of a model"},
	{"POST /api/v1/hub/downloads/{id}/pause", "pauses a download"},
	{"POST /api/v1/hub/downloads/{id}/resume", "resumes a download"},
	{"POST /api/v1/hub/downloads/{id}/retry", "retries a download"},
	{"POST /api/v1/hub/downloads/{id}/cancel", "cancels a download"},
	{"POST /api/v1/library/{id}/delete/preview", "previews the deletion of a model"},
	{"POST /api/v1/library/{id}/delete", "deletes a model"},
	{"POST /api/v1/notifications/read", "marks every notification as read"},
	{"POST /api/v1/notifications/{id}/read", "marks a notification as read"},
	{"DELETE /api/v1/notifications", "dismisses every notification"},
	{"DELETE /api/v1/notifications/{id}", "dismisses a notification"},
	{"POST /api/v1/chats", "saves a new conversation of the workbench Chat"},
	{"PUT /api/v1/chats/{id}", "saves the title and the messages of a conversation of the workbench Chat"},
	{"DELETE /api/v1/chats", "deletes every conversation of the workbench Chat"},
	{"DELETE /api/v1/chats/{id}", "deletes one conversation of the workbench Chat"},
	{"PUT /api/v1/settings/chat", "sets whether Spork keeps the conversations of the workbench Chat"},
	{"PUT /api/v1/settings/updates", "sets the update check of Spork"},
	{"PUT /api/v1/setup", "saves the choices of the first-run setup; it changes no setting of Spork"},
	{"POST /api/v1/prep/plan", "previews a conversion of a model; it changes nothing"},
	{"POST /api/v1/prep/jobs", "converts a model of the library with the pinned converter; the request names a model and a recipe only"},
	{"POST /api/v1/prep/jobs/{id}/cancel", "cancels a conversion of a model with the pinned converter; the request names a job only"},
}

// fillPathValues gives every {name} of a route pattern a value.
func fillPathValues(path string) string {
	return regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(path, "x")
}

// outsideSessionClass are the writing routes of the classes open and tokenOnly.
// No session calls them, so the rule for a limited session does not reach
// them. Each one is listed with its reason, and a new one must be listed too.
var outsideSessionClass = []routeRule{
	{"POST /api/v1/auth/nonce", "makes a login code; only the admin token calls it"},
	{"POST /api/v1/auth/session", "trades a login code for a session; the code is the secret"},
	{"POST /api/v1/auth/password", "signs in with the workbench password; the password is the secret"},
}

// refusedForSession reports whether an answer refused a request because of its
// session.
func refusedForSession(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), apitypes.CodeLocalSessionRequired)
}

// TestEveryWritingRouteDecidesForALimitedSession walks the route table. Every
// writing route must be in one of the three lists, so a new route fails this
// test until somebody decides what a limited session may do. Each route of
// localOnly must refuse a limited session, and each route of openToLimited
// must accept one.
func TestEveryWritingRouteDecidesForALimitedSession(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	// A session of the network that signed in over plain HTTP: limited. The
	// transport check refuses its plain requests first, so the calls below
	// go under that check, where requireLocal is the second line.
	token := h.plainNetworkSession()

	decided := map[string]string{} // pattern -> the name of its list
	for _, list := range []struct {
		name  string
		rules []routeRule
	}{
		{"localOnly", localOnly},
		{"openToLimited", openToLimited},
		{"outsideSessionClass", outsideSessionClass},
	} {
		for _, rule := range list.rules {
			access, ok := h.srv.access[rule.pattern]
			if !ok {
				t.Errorf("%s is in %s, but no route has it: remove it from the list", rule.pattern, list.name)
			}
			if prev, dup := decided[rule.pattern]; dup {
				t.Errorf("%s is in %s and in %s: keep it in one list", rule.pattern, prev, list.name)
			}
			if rule.reason == "" {
				t.Errorf("%s has no reason in %s: say why it is in the list", rule.pattern, list.name)
			}
			wantSession := list.name != "outsideSessionClass"
			if ok && (access == session) != wantSession {
				t.Errorf("%s is in %s, but the route's class does not fit that list: move it", rule.pattern, list.name)
			}
			decided[rule.pattern] = list.name
		}
	}
	for pattern, who := range h.srv.access {
		method, _, _ := strings.Cut(pattern, " ")
		if method == http.MethodGet {
			continue
		}
		if _, ok := decided[pattern]; ok {
			continue
		}
		if who == session {
			t.Errorf("%s is in neither localOnly nor openToLimited in routes_test.go: add it to localOnly when it changes what Spork runs, who can connect, or another program; add it to openToLimited with a reason when it manages Spork", pattern)
		} else {
			t.Errorf("%s takes no session and is in neither list in routes_test.go: add it to outsideSessionClass with the reason that no session calls it", pattern)
		}
	}

	for _, rule := range localOnly {
		method, path, _ := strings.Cut(rule.pattern, " ")
		rec := h.serveBelowTransport(request(method, fillPathValues(path), withBearer(token), withRemote(testRemote), withJSON("{}")))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	// Each route of openToLimited gets a session of its own, because a route
	// may end the session that calls it. The body is empty: a handler that
	// starts work refuses it, and a handler that needs the service answers
	// that it is not there. The harness holds fakes or nothing.
	for _, rule := range openToLimited {
		method, path, _ := strings.Cut(rule.pattern, " ")
		own := h.plainNetworkSession()
		rec := h.serveBelowTransport(request(method, fillPathValues(path), withBearer(own), withRemote(testRemote), withJSON("{}")))
		if refusedForSession(rec) {
			t.Errorf("%s refuses a limited session with %s: the route is in openToLimited, so it must accept one: %s",
				rule.pattern, apitypes.CodeLocalSessionRequired, rec.Body.String())
		}
	}
}

// TestEveryLocalOnlyRouteAcceptsASessionOverTLS: a session that signed in over
// HTTPS has every right of a session of this machine, so no route of the
// local-only list refuses it for its session.
func TestEveryLocalOnlyRouteAcceptsASessionOverTLS(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	for _, rule := range localOnly {
		own := h.signInOverTLSFrom(testRemote)
		method, path, _ := strings.Cut(rule.pattern, " ")
		rec := h.serve(request(method, fillPathValues(path), withBearer(own), withRemote(testRemote), withTLS(), withJSON("{}")))
		if refusedForSession(rec) {
			t.Errorf("%s refuses a session over HTTPS with %s: %s", rule.pattern, apitypes.CodeLocalSessionRequired, rec.Body.String())
		}
	}
}

// authSnapshot is what a refused request must not move: the sessions, the login
// codes, the wrong tries of the password, and the stops of the daemon.
type authSnapshot struct {
	sessions, nonces, tries, stops int
}

func (h *harness) snapshot() authSnapshot {
	h.t.Helper()
	a := h.srv.auth
	a.mu.Lock()
	nonces := len(a.nonces)
	a.mu.Unlock()
	g := a.passwords
	g.mu.Lock()
	tries := g.tries
	g.mu.Unlock()
	return authSnapshot{sessions: h.sessionCount(), nonces: nonces, tries: tries, stops: h.daemon.Stops()}
}

// TestEveryWritingRouteRefusesPlainHTTPFromTheNetworkAtTheTransportCheck goes
// through the whole handler. For every writing route of the three lists, a
// plain request from another machine is refused with https_required, whether
// it has no credential, a session cookie, the admin token, a session token, or
// both. No session is made, no login code is made, no password try counts, and
// the daemon does not stop.
func TestEveryWritingRouteRefusesPlainHTTPFromTheNetworkAtTheTransportCheck(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	setPassword(t, h, testPassword)
	session := h.signInOverTLSFrom(testRemote)
	cookie := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "spork_session", Value: session})
	}
	variants := []struct {
		name    string
		changes []func(*http.Request)
	}{
		{"no credential", nil},
		{"a session cookie", []func(*http.Request){cookie}},
		{"the admin token", []func(*http.Request){withBearer(h.token)}},
		{"a session token", []func(*http.Request){withBearer(session)}},
		{"the admin token and a session cookie", []func(*http.Request){withBearer(h.token), cookie}},
	}
	var routes []routeRule
	routes = append(routes, localOnly...)
	routes = append(routes, openToLimited...)
	routes = append(routes, outsideSessionClass...)
	if len(routes) == 0 {
		t.Fatal("the route lists are empty")
	}
	for _, rule := range routes {
		method, path, _ := strings.Cut(rule.pattern, " ")
		if method == http.MethodGet {
			continue
		}
		for _, v := range variants {
			before := h.snapshot()
			changes := append([]func(*http.Request){withRemote(testRemote), withJSON("{}")}, v.changes...)
			rec := h.serve(request(method, fillPathValues(path), changes...))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), apitypes.CodeHTTPSRequired) {
				t.Errorf("%s with %s: status %d, want 403 %s: %s", rule.pattern, v.name, rec.Code, apitypes.CodeHTTPSRequired, rec.Body.String())
			}
			if after := h.snapshot(); after != before {
				t.Errorf("%s with %s moved the auth state: before %+v, after %+v", rule.pattern, v.name, before, after)
			}
		}
	}
}
