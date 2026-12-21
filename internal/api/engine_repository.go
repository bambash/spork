package api

import (
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// handleEngineRepository answers GET /api/v1/engines/{engine}/repository.
// Every session may read it: it changes nothing.
func (s *Server) handleEngineRepository(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	out, err := service.Repository(r.Context(), engineID)
	if err != nil {
		writeEngineRepositoryError(w, err, "Spork could not read the repository of the engine.")
		return
	}
	out.CanChange = !limitedCaller(r)
	WriteJSON(w, http.StatusOK, out)
}

// handleEngineRepositoryPut saves the repository of the engine. A repository
// decides which downloaded code an install runs, so only the admin token and
// a session of this machine may change it.
func (s *Server) handleEngineRepositoryPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineInstalls
	if service == nil {
		writeNotAvailable(w, engineInstallFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	if !requireLocal(w, r, "change the repository of an engine") {
		return
	}
	var in apitypes.EngineRepositoryRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.SetRepository(r.Context(), engineID, in)
	if err != nil {
		writeEngineRepositoryError(w, err, "Spork could not save the repository of the engine.")
		return
	}
	out.CanChange = true
	WriteJSON(w, http.StatusOK, out)
}

// writeEngineRepositoryError answers for an error of the repository routes.
// A text that is not a repository names the field "repo" in the detail.
// Another problem of the config file keeps its own code. A refusal of the
// installs keeps its code; every other error is a failure of the daemon.
func writeEngineRepositoryError(w http.ResponseWriter, err error, failure string) {
	var p config.Problem
	if errors.As(err, &p) {
		if p.Code == config.CodeRepoInvalid || p.Code == config.CodeRepoNotHTTPS {
			WriteErrorDetail(w, http.StatusBadRequest, p.Code, p.Message,
				map[string]any{"field": apitypes.EngineRepositoryFieldRepo})
			return
		}
		noteError(w, err)
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeEngineInstallError(w, err, failure)
}
