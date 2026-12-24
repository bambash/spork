package api

import (
	"net/http"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// routes registers every route of the control plane, one line for each
// route. Add the routes of a service as one block, and keep the list flat.
//
// The second argument says who may call the route:
//
//	open       anybody. Only for a route that tells nothing and changes
//	           nothing without a secret of its own.
//	session    a caller with the admin token or with the session token of
//	           a workbench.
//	tokenOnly  a caller with the admin token. Not the workbench.
//
// A GET route must not change anything. A client may send a GET request
// twice, and an old browser lets any page send one to an open route.
//
// Each route also needs a record in operations_*.go. The server does not start
// without it.
func (s *Server) routes() {
	s.route("GET /api/v1/ping", open, s.handlePing)
	s.route("GET /api/v1/meta", session, s.handleMeta)
	s.route("GET /api/v1/events", session, s.handleEvents)

	s.route("POST /api/v1/auth/nonce", tokenOnly, s.handleNonce)
	// The session route is open because the login code is its secret.
	s.route("POST /api/v1/auth/session", open, s.handleSession)
	s.route("POST /api/v1/auth/logout", session, s.handleLogout)
	// The password route is open because the password is its secret.
	s.route("POST /api/v1/auth/password", open, s.handlePasswordSignIn)
	s.route("PUT /api/v1/auth/password", session, s.handlePasswordSet)
	s.route("DELETE /api/v1/auth/password", session, s.handlePasswordClear)

	s.route("POST /api/v1/daemon/stop", session, s.handleDaemonStop)

	s.route("GET /api/v1/machine", session, s.handleMachine)
	s.route("GET /api/v1/vitals", session, s.handleVitals)
	s.route("GET /api/v1/vitals/history", session, s.handleVitalsHistory)

	s.route("GET /api/v1/models", session, s.handleModels)
	s.route("GET /api/v1/models/fit", session, s.handleModelsFit)
	s.route("POST /api/v1/models/{id}/fit", session, s.handleModelFit)
	s.route("GET /api/v1/models/{id}/settings", session, s.handleModelSettings)
	s.route("PUT /api/v1/models/{id}/settings", session, s.handleModelSettingsPut)
	s.route("DELETE /api/v1/models/{id}/settings", session, s.handleModelSettingsDelete)
	s.route("PUT /api/v1/models/{id}/settings/proposal", session, s.handleModelProposalPut)
	s.route("PUT /api/v1/models/{id}/recipes/{name}", session, s.handleModelRecipePut)
	s.route("DELETE /api/v1/models/{id}/recipes/{name}", session, s.handleModelRecipeDelete)
	s.route("GET /api/v1/models/{id}/facts", session, s.handleModelFacts)
	s.route("PUT /api/v1/models/{id}/facts", session, s.handleModelFactsPut)
	s.route("DELETE /api/v1/models/{id}/facts", session, s.handleModelFactsDelete)
	s.route("GET /api/v1/engines", session, s.handleEngines)
	s.route("POST /api/v1/engines/{engine}/default", session, s.handleEngineDefault)
	s.route("POST /api/v1/engines/{engine}/installations/{id}/check", session, s.handleEngineCheck)
	s.route("DELETE /api/v1/engines/{engine}/installations/{id}", session, s.handleEngineRemove)
	s.route("GET /api/v1/engines/{engine}/releases", session, s.handleEngineReleases)
	s.route("GET /api/v1/engines/{engine}/installs", session, s.handleEngineInstalls)
	s.route("POST /api/v1/engines/{engine}/installs", session, s.handleEngineInstallStart)
	s.route("DELETE /api/v1/engines/{engine}/installs/{job}", session, s.handleEngineInstallCancel)
	s.route("GET /api/v1/engines/{engine}/repository", session, s.handleEngineRepository)
	s.route("PUT /api/v1/engines/{engine}/repository", session, s.handleEngineRepositoryPut)
	s.route("GET /api/v1/fleet", session, s.handleFleet)
	s.route("POST /api/v1/fleet/instances", session, s.handleInstanceStart)
	s.route("DELETE /api/v1/fleet/instances/{id}", session, s.handleInstanceStop)
	s.route("GET /api/v1/fleet/instances/{id}/log", session, s.handleInstanceLog)
	s.route("GET /api/v1/fleet/policy", session, s.handleFleetPolicy)
	s.route("PUT /api/v1/fleet/policy", session, s.handleFleetPolicyPut)
	s.route("POST /api/v1/chat/completions", session, s.handleChat)

	s.route("GET /api/v1/settings/gateway", session, s.handleGatewaySettings)
	s.route("PUT /api/v1/settings/gateway", session, s.handleGatewaySettingsPut)
	s.route("GET /api/v1/gateway/keys", session, s.handleGatewayKeys)
	s.route("POST /api/v1/gateway/keys", session, s.handleGatewayKeyCreate)
	s.route("DELETE /api/v1/gateway/keys/{id}", session, s.handleGatewayKeyRevoke)
	s.route("GET /api/v1/settings/models", session, s.handleModelFolders)
	s.route("PUT /api/v1/settings/models", session, s.handleModelFoldersPut)
	s.route("GET /api/v1/settings/engines", session, s.handleEngineFolders)
	s.route("PUT /api/v1/settings/engines", session, s.handleEngineFoldersPut)
	s.route("GET /api/v1/settings/control", session, s.handleControlSettings)
	s.route("PUT /api/v1/settings/control", session, s.handleControlSettingsPut)

	s.route("GET /api/v1/doctor", session, s.handleDoctor)
	s.route("POST /api/v1/doctor/fixes/{id}/preview", session, s.handleDoctorPreview)
	s.route("POST /api/v1/doctor/fixes/{id}/apply", session, s.handleDoctorApply)
	s.route("POST /api/v1/doctor/fixes/{id}/undo", session, s.handleDoctorUndo)

	s.route("GET /api/v1/usage/requests", session, s.handleUsageRequests)
	s.route("GET /api/v1/usage/history", session, s.handleUsageHistory)
	s.route("POST /api/v1/usage/clear", session, s.handleUsageClear)

	s.route("GET /api/v1/bench", session, s.handleBenchList)
	s.route("POST /api/v1/bench", session, s.handleBenchStart)
	s.route("GET /api/v1/bench/{id}", session, s.handleBenchGet)
	s.route("POST /api/v1/bench/{id}/cancel", session, s.handleBenchCancel)
	s.route("POST /api/v1/bench/report", session, s.handleBenchReport)

	s.route("GET /api/v1/hub/search", session, s.handleHubSearch)
	s.route("GET /api/v1/hub/repo", session, s.handleHubRepo)
	s.route("GET /api/v1/hub/card", session, s.handleHubCard)
	s.route("GET /api/v1/hub/downloads", session, s.handleHubDownloads)
	s.route("POST /api/v1/hub/downloads", session, s.handleHubDownloadAdd)
	s.route("POST /api/v1/hub/downloads/{id}/pause", session, s.handleHubDownloadPause)
	s.route("POST /api/v1/hub/downloads/{id}/resume", session, s.handleHubDownloadResume)
	s.route("POST /api/v1/hub/downloads/{id}/retry", session, s.handleHubDownloadRetry)
	s.route("POST /api/v1/hub/downloads/{id}/cancel", session, s.handleHubDownloadCancel)

	s.route("GET /api/v1/prep", session, s.handlePrep)
	s.route("POST /api/v1/prep/plan", session, s.handlePrepPlan)
	s.route("GET /api/v1/prep/jobs", session, s.handlePrepJobs)
	s.route("POST /api/v1/prep/jobs", session, s.handlePrepStart)
	s.route("POST /api/v1/prep/jobs/{id}/cancel", session, s.handlePrepCancel)
	s.route("GET /api/v1/integrations", session, s.handleIntegrations)
	s.route("POST /api/v1/integrations/{id}/preview", session, s.handleIntegrationPreview)
	s.route("POST /api/v1/integrations/{id}/apply", session, s.handleIntegrationApply)
	s.route("POST /api/v1/integrations/{id}/undo", session, s.handleIntegrationUndo)
	s.route("POST /api/v1/integrations/{id}/test", session, s.handleIntegrationTest)

	s.route("POST /api/v1/library/{id}/delete/preview", session, s.handleModelDeletePreview)
	s.route("POST /api/v1/library/{id}/delete", session, s.handleModelDelete)
	s.route("GET /api/v1/library/storage", session, s.handleLibraryStorage)
	s.route("GET /api/v1/library/notes", session, s.handleLibraryNotes)

	s.route("GET /api/v1/catalog", session, s.handleCatalog)
	s.route("GET /api/v1/catalog/fit", session, s.handleCatalogFit)
	s.route("GET /api/v1/catalog/fit/{id}", session, s.handleCatalogModelFit)

	s.route("GET /api/v1/notifications", session, s.handleNotifications)
	s.route("POST /api/v1/notifications/read", session, s.handleNotificationsRead)
	s.route("POST /api/v1/notifications/{id}/read", session, s.handleNotificationRead)
	s.route("DELETE /api/v1/notifications", session, s.handleNotificationsDismiss)
	s.route("DELETE /api/v1/notifications/{id}", session, s.handleNotificationDismiss)

	s.route("GET /api/v1/chats", session, s.handleChats)
	s.route("POST /api/v1/chats", session, s.handleChatCreate)
	s.route("DELETE /api/v1/chats", session, s.handleChatsDelete)
	s.route("GET /api/v1/chats/{id}", session, s.handleChatGet)
	s.route("PUT /api/v1/chats/{id}", session, s.handleChatPut)
	s.route("DELETE /api/v1/chats/{id}", session, s.handleChatDelete)
	s.route("GET /api/v1/settings/chat", session, s.handleChatSettings)
	s.route("PUT /api/v1/settings/chat", session, s.handleChatSettingsPut)

	s.route("GET /api/v1/settings/updates", session, s.handleUpdateSettings)
	s.route("PUT /api/v1/settings/updates", session, s.handleUpdateSettingsPut)

	s.route("GET /api/v1/setup", session, s.handleSetup)
	s.route("PUT /api/v1/setup", session, s.handleSetupPut)

	requireRecords(s.access)
}

// access says who may call a route.
type access int

const (
	// session is the zero value, so a path without a route needs a session
	// as well.
	session access = iota
	tokenOnly
	open
)

// route registers one route. The pattern names the method and a path under
// /api/: the checks on the origin and on the body cover only that tree. Any
// other pattern is a mistake in routes.go, and the server does not start
// with it.
func (s *Server) route(pattern string, who access, handler http.HandlerFunc) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || method == "" || !isAPIPath(path) {
		panic("api: the route " + pattern + " must name a method and a path under /api/")
	}
	s.mux.HandleFunc(pattern, handler)
	s.access[pattern] = who
}

// isAPIPath reports whether the path belongs to the API and not to the
// workbench files.
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

// dispatch authenticates the request for its route and runs the route. The
// handler of the route finds the caller with callerOf.
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	// The pattern is empty when no route takes the request. The map then
	// gives the zero value, which is session.
	fallback, pattern := s.mux.Handler(r)
	who, ok := s.authorize(w, r, s.access[pattern])
	if !ok {
		return
	}
	if pattern == "" {
		s.noRoute(w, r, fallback)
		return
	}
	s.mux.ServeHTTP(w, withCaller(r, who))
}

// noRoute answers a request that no route takes, in the error shape: 405
// when the path has a route for another method, 404 otherwise. The fallback
// is the handler that the mux gives for the request. It would answer the
// same in plain text, so it runs against a writer that only keeps the status
// and the headers.
func (s *Server) noRoute(w http.ResponseWriter, r *http.Request, fallback http.Handler) {
	probe := &probeWriter{header: make(http.Header)}
	fallback.ServeHTTP(probe, r)
	if probe.status == http.StatusMethodNotAllowed {
		if allow := probe.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		WriteError(w, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed,
			"This route does not take the method "+r.Method+".")
		return
	}
	WriteError(w, http.StatusNotFound, apitypes.CodeNotFound, "The admin API has no such route.")
}

// probeWriter keeps the status and the headers of an answer and drops the
// body.
type probeWriter struct {
	header http.Header
	status int
}

// Header returns the headers that the probed handler sets.
func (p *probeWriter) Header() http.Header { return p.header }

// WriteHeader keeps the first status.
func (p *probeWriter) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

// Write drops the bytes. A write without a status is a 200, as for every
// ResponseWriter.
func (p *probeWriter) Write(b []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}
	return len(b), nil
}

// serveStatic serves a path outside the API: a file of the workbench.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if s.static == nil {
		WriteError(w, http.StatusNotFound, apitypes.CodeNotFound, "This server does not hold the workbench.")
		return
	}
	s.static.ServeHTTP(w, r)
}
