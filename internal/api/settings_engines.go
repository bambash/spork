package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// engineFoldersFeature is the name of the engine folders in Meta.Features.
const engineFoldersFeature = "engine_folders"

// EngineFolders is what the API asks of the engine folders. The daemon
// implements it.
type EngineFolders interface {
	// EngineFolders returns engines.dirs of the config file.
	EngineFolders(ctx context.Context) (apitypes.EngineFolders, error)
	// ApplyEngineFolders checks the folders, probes each new folder with
	// every engine, saves them, and makes the next start and the next list
	// of the engines look in them. A folder that the rules refuse, and a
	// new folder in which no engine finds a copy (the code not_an_engine),
	// is an error that holds config.Problem values with the key
	// engines.dirs, and nothing changes. A save that fails is a
	// config.Problem with the code file_unwritable, and nothing changes.
	ApplyEngineFolders(ctx context.Context, req apitypes.EngineFoldersRequest) (apitypes.EngineFolders, error)
}

func (s *Server) handleEngineFolders(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineFolders
	if service == nil {
		writeNotAvailable(w, engineFoldersFeature)
		return
	}
	out, err := service.EngineFolders(r.Context())
	if err != nil {
		writeEngineFoldersError(w, err, "Spork could not read the engine folders.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleEngineFoldersPut saves the engine folders. The service probes each
// new folder before it saves, so a folder with no engine is refused.
func (s *Server) handleEngineFoldersPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineFolders
	if service == nil {
		writeNotAvailable(w, engineFoldersFeature)
		return
	}
	// An engine folder names programs that Spork starts, so only this
	// machine may change the list.
	if !requireLocal(w, r, "change the engine folders") {
		return
	}
	var in apitypes.EngineFoldersRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.ApplyEngineFolders(r.Context(), in)
	if err != nil {
		writeEngineFoldersError(w, err, "Spork could not change the engine folders.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// writeEngineFoldersError answers for an error of the engine folders. A
// folder that the caller can correct names the field "dirs" in the detail.
// Another problem of the config file goes to the caller with its own code.
// Every other error is a failure of the daemon.
func writeEngineFoldersError(w http.ResponseWriter, err error, failure string) {
	var p config.Problem
	if errors.As(err, &p) {
		if p.Key == "engines.dirs" {
			WriteErrorDetail(w, http.StatusBadRequest, p.Code, p.Message,
				map[string]any{"field": apitypes.EngineFoldersFieldDirs})
			return
		}
		noteError(w, err)
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeFailure(w, err, failure)
}
