package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/enginemgr"
)

// engineInstallFeature is the name of the engine installs in Meta.Features.
const engineInstallFeature = "engine_install"

// EngineInstalls is what the API asks of the installs of engine releases.
// *enginemgr.Installer implements it. A refusal is an *enginemgr.Error with
// a code of package apitypes.
type EngineInstalls interface {
	// Releases returns the releases of the channel of the engine. Without
	// refresh it reads the cache only and sends no request.
	Releases(ctx context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error)
	// Install starts a job and returns it as it starts.
	Install(ctx context.Context, engineID string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error)
	// Installs returns the jobs of the engine since the daemon started.
	Installs(ctx context.Context, engineID string) (apitypes.EngineInstallList, error)
	// Cancel ends a running job and returns it.
	Cancel(ctx context.Context, engineID, jobID string) (apitypes.EngineInstall, error)
	// Repository returns the repository setting of the engine and the
	// repository that it follows now.
	Repository(ctx context.Context, engineID string) (apitypes.EngineRepository, error)
	// SetRepository saves the repository of the engine and the acceptance of
	// installs that Spork cannot verify from it. A text that is not a
	// repository is a config.Problem with the code repo_invalid or
	// repo_not_https.
	SetRepository(ctx context.Context, engineID string, req apitypes.EngineRepositoryRequest) (apitypes.EngineRepository, error)
}

// engineInstallStatus returns the status of the answer for a code of the
// install routes, and false for any other code.
func engineInstallStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeEngineChannelNotFound, apitypes.CodeEngineReleaseNotFound, apitypes.CodeEngineInstallNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeEngineVersionInvalid:
		return http.StatusBadRequest, true
	case apitypes.CodeEngineVersionInstalled, apitypes.CodeEngineInstallRunning, apitypes.CodeEngineInstallEnded,
		apitypes.CodeEngineRepoInvalid, apitypes.CodeEngineInstallUnconfirmed, apitypes.CodeEngineRepositoryChanged:
		return http.StatusConflict, true
	case apitypes.CodeEngineFeedFailed:
		return http.StatusBadGateway, true
	}
	return 0, false
}

// writeEngineInstallError answers for an error of the installs. A refusal
// goes to the caller with its code, its message and its detail. Every other
// error is a failure of the daemon.
func writeEngineInstallError(w http.ResponseWriter, err error, failure string) {
	var coded *enginemgr.Error
	if errors.As(err, &coded) {
		if status, ok := engineInstallStatus(coded.Code); ok {
			if coded.Detail != nil {
				WriteErrorDetail(w, status, coded.Code, coded.Message, coded.Detail)
			} else {
				WriteError(w, status, coded.Code, coded.Message)
			}
			return
		}
	}
	writeFailure(w, err, failure)
}

// limitedCaller reports whether the request comes with a limited session: one
// that was made from another machine, or whose request comes from another
// machine over plain HTTP.
func limitedCaller(r *http.Request) bool {
	who := callerOf(r)
	return who.how == bySession && who.limited
}

// normalInstall makes every list of a job a list in JSON, never null.
func normalInstall(j *apitypes.EngineInstall) {
	if j.Steps == nil {
		j.Steps = []apitypes.EngineInstallStep{}
	}
	if j.LogTail == nil {
		j.LogTail = []string{}
	}
	if j.Warnings == nil {
		j.Warnings = []string{}
	}
}

// handleEngineReleases answers with the releases of the channel of the
// engine. refresh=true asks the publisher; otherwise the answer comes from
// the cache. The route is open to every session: it changes nothing.
func (s *Server) handleEngineReleases(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	// Only a session of this machine asks the publisher: a network session
	// gets the cached answer, as for a request without refresh.
	refresh := r.URL.Query().Get("refresh") == "true" && !limitedCaller(r)
	out, err := service.Releases(r.Context(), engineID, refresh)
	if err != nil {
		writeEngineInstallError(w, err, "Spork could not read the releases.")
		return
	}
	if out.Releases == nil {
		out.Releases = []apitypes.EngineRelease{}
	}
	if out.Install.Hosts == nil {
		out.Install.Hosts = []string{}
	}
	out.CanInstall = !limitedCaller(r)
	WriteJSON(w, http.StatusOK, out)
}

// handleEngineInstallStart starts an install. It runs downloaded code, so a
// session that was made from another machine may not start one.
func (s *Server) handleEngineInstallStart(w http.ResponseWriter, r *http.Request) {
	if !requireLocal(w, r, "install an engine") {
		return
	}
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	var in apitypes.EngineInstallRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	job, err := service.Install(r.Context(), engineID, in)
	if err != nil {
		writeEngineInstallError(w, err, "Spork could not start the install.")
		return
	}
	normalInstall(&job)
	WriteJSON(w, http.StatusAccepted, job)
}

// handleEngineInstalls answers with the jobs of the engine since the start
// of the daemon.
func (s *Server) handleEngineInstalls(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	out, err := service.Installs(r.Context(), engineID)
	if err != nil {
		writeEngineInstallError(w, err, "Spork could not list the installs.")
		return
	}
	if out.Installs == nil {
		out.Installs = []apitypes.EngineInstall{}
	}
	for i := range out.Installs {
		normalInstall(&out.Installs[i])
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleEngineInstallCancel cancels a running install. A session that was
// made from another machine may not.
func (s *Server) handleEngineInstallCancel(w http.ResponseWriter, r *http.Request) {
	if !requireLocal(w, r, "cancel the install of an engine") {
		return
	}
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	jobID, ok := PathValue(w, r, "job")
	if !ok {
		return
	}
	job, err := service.Cancel(r.Context(), engineID, jobID)
	if err != nil {
		writeEngineInstallError(w, err, "Spork could not cancel the install.")
		return
	}
	normalInstall(&job)
	WriteJSON(w, http.StatusOK, job)
}
