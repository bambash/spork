package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// modelFoldersFeature is the name of the model folders in Meta.Features.
const modelFoldersFeature = "model_folders"

// ModelFolders is what the API asks of the model library: the folders that
// it scans. The daemon implements it.
type ModelFolders interface {
	// ModelFolders returns models.dir and models.extra_dirs of the config
	// file.
	ModelFolders(ctx context.Context) (apitypes.ModelFolders, error)
	// ApplyModelFolders checks the folders, saves them, and makes the model
	// library scan them from the next list on. A folder that the rules
	// refuse is an error that holds config.Problem values with the key
	// models.dir or models.extra_dirs, and nothing changes. A save that
	// fails is a config.Problem with the code file_unwritable, and nothing
	// changes.
	ApplyModelFolders(ctx context.Context, req apitypes.ModelFoldersRequest) (apitypes.ModelFolders, error)
}

func (s *Server) handleModelFolders(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelFolders
	if service == nil {
		writeNotAvailable(w, modelFoldersFeature)
		return
	}
	out, err := service.ModelFolders(r.Context())
	if err != nil {
		writeModelFoldersError(w, err, "Spork could not read the model folders.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleModelFoldersPut saves the model folders. The answer does not run a
// scan: the next list of the models scans the new folders.
func (s *Server) handleModelFoldersPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelFolders
	if service == nil {
		writeNotAvailable(w, modelFoldersFeature)
		return
	}
	// The model folders say where Spork reads and writes on the disk, so
	// only this machine may change them.
	if !requireLocal(w, r, "change the model folders") {
		return
	}
	var in apitypes.ModelFoldersRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.ApplyModelFolders(r.Context(), in)
	if err != nil {
		writeModelFoldersError(w, err, "Spork could not change the model folders.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// modelFolderField returns the field of the request that holds a setting,
// or an empty text for a setting that the request does not hold.
func modelFolderField(key string) string {
	switch key {
	case "models.dir":
		return apitypes.ModelFoldersFieldDir
	case "models.extra_dirs":
		return apitypes.ModelFoldersFieldExtraDirs
	}
	return ""
}

// writeModelFoldersError answers for an error of the model folders. A value
// that the caller can correct names its field in the detail. Another
// problem of the config file goes to the caller with its own code. Every
// other error is a failure of the daemon.
func writeModelFoldersError(w http.ResponseWriter, err error, failure string) {
	var p config.Problem
	if errors.As(err, &p) {
		if field := modelFolderField(p.Key); field != "" {
			WriteErrorDetail(w, http.StatusBadRequest, p.Code, p.Message, map[string]any{"field": field})
			return
		}
		noteError(w, err)
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeFailure(w, err, failure)
}
