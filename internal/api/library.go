package api

import (
	"context"
	"errors"
	"net/http"

	"spork/internal/api/apitypes"
	"spork/internal/models"
)

// modelDeleteFeature is the name of the model delete in Meta.Features.
const modelDeleteFeature = "model_delete"

// ModelDelete is what the API asks of the delete of a model. The daemon
// implements it. Both calls take the model ID from the address; the service
// finds the paths itself, and no path comes from the request.
type ModelDelete interface {
	// PreviewDelete lists every path that the delete of the model removes,
	// with the size and a token for DeleteModel. It changes nothing.
	PreviewDelete(ctx context.Context, id string) (apitypes.ModelDeletePreview, error)
	// DeleteModel lists the paths again and removes them when they are the
	// paths of the preview of the token. A refusal or a delete that stopped
	// part way is a *models.Error.
	DeleteModel(ctx context.Context, id, token string) (apitypes.ModelDeleteResult, error)
}

// modelDeleteStatus returns the status of the answer for a code of the
// delete routes, and false for any other code.
func modelDeleteStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeModelNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeModelNotManaged, apitypes.CodeModelInUse, apitypes.CodeModelDownloading,
		apitypes.CodeModelPathLink, apitypes.CodeModelPathOutside, apitypes.CodeModelDeleteStale,
		apitypes.CodeModelDeleteTooLarge, apitypes.CodeModelHoldsAnother:
		return http.StatusConflict, true
	case apitypes.CodeModelDeleteIncomplete:
		return http.StatusInternalServerError, true
	}
	return 0, false
}

// writeModelDeleteError answers for an error of the delete. A delete that
// stopped part way names the paths that are still on the disk.
func writeModelDeleteError(w http.ResponseWriter, err error, failure string) {
	var coded *models.Error
	if errors.As(err, &coded) {
		if status, ok := modelDeleteStatus(coded.Code); ok {
			if coded.Code != apitypes.CodeModelDeleteIncomplete {
				WriteError(w, status, coded.Code, coded.Message)
				return
			}
			noteError(w, err)
			remaining := coded.Remaining
			if remaining == nil {
				remaining = []string{}
			}
			WriteErrorDetail(w, status, coded.Code, coded.Message,
				map[string]any{apitypes.ModelDeleteDetailRemaining: remaining})
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleModelDeletePreview lists the paths of a delete. It is a POST
// because it makes a token; it changes no file.
func (s *Server) handleModelDeletePreview(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelDelete
	if service == nil {
		writeNotAvailable(w, modelDeleteFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	out, err := service.PreviewDelete(r.Context(), id)
	if err != nil {
		writeModelDeleteError(w, err, "Spork could not list the files of the model.")
		return
	}
	if out.Paths == nil {
		out.Paths = []apitypes.ModelDeletePath{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleModelDelete deletes the files of a model with the token of its
// preview.
func (s *Server) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelDelete
	if service == nil {
		writeNotAvailable(w, modelDeleteFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.ModelDeleteRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.DeleteModel(r.Context(), id, in.Token)
	if err != nil {
		writeModelDeleteError(w, err, "Spork could not delete the model.")
		return
	}
	if out.Deleted == nil {
		out.Deleted = []string{}
	}
	WriteJSON(w, http.StatusOK, out)
}
