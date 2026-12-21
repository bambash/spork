package api

import (
	"net/http"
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
	{"PUT /api/v1/models/{id}/settings", "sets the launch settings of a model"},
	{"DELETE /api/v1/models/{id}/settings", "clears the launch settings of a model"},
	{"PUT /api/v1/models/{id}/settings/proposal", "saves a proposal of launch settings for a model"},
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
	{"PUT /api/v1/settings/updates", "sets the update check of Spork"},
}

// fillPathValues gives every {name} of a route pattern a value.
func fillPathValues(path string) string {
	return regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(path, "x")
}

// TestEveryWritingRouteDecidesForALimitedSession walks the route table. Every
// route that is not GET must be in localOnly or in openToLimited, so a new
// route fails this test until somebody decides what a limited session may do.
func TestEveryWritingRouteDecidesForALimitedSession(t *testing.T) {
	m := newNetworkMachine()
	// Some handlers check that their service exists before they check the
	// rights. The test gives those services a stub, so each route answers the
	// rights.
	h := newHarness(t, onEveryAddress(m), func(o *Options) {
		o.Services.EngineFolders = &stubEngineFolders{}
		o.Services.EngineInstalls = &stubEngineInstalls{}
	})
	token := h.signInFrom(testRemote) // plain HTTP from the network: limited

	decided := map[string]string{}
	for _, list := range [][]routeRule{localOnly, openToLimited} {
		for _, rule := range list {
			if _, ok := h.srv.access[rule.pattern]; !ok {
				t.Errorf("%s is in a list of the guard test, but no route has it: remove it from the list", rule.pattern)
			}
			if _, dup := decided[rule.pattern]; dup {
				t.Errorf("%s is in both lists, or twice: keep it in one", rule.pattern)
			}
			if rule.reason == "" {
				t.Errorf("%s has no reason: say why a limited session may or may not call it", rule.pattern)
			}
			decided[rule.pattern] = rule.reason
		}
	}
	for pattern, who := range h.srv.access {
		method, _, _ := strings.Cut(pattern, " ")
		if method == http.MethodGet || who != session {
			continue
		}
		if _, ok := decided[pattern]; !ok {
			t.Errorf("%s is in neither localOnly nor openToLimited in routes_test.go: add it to localOnly when it changes what Spork runs, who can connect, or another program; add it to openToLimited with a reason when it manages Spork", pattern)
		}
	}
	for _, rule := range localOnly {
		method, path, _ := strings.Cut(rule.pattern, " ")
		rec := h.serve(request(method, fillPathValues(path), withBearer(token), withRemote(testRemote), withJSON("{}")))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
}
