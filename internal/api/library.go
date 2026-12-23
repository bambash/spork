package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models"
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

// modelStorageFeature is the name of the storage view in Meta.Features.
const modelStorageFeature = "model_storage"

// ModelStorage is what the API asks of the storage view of the model
// folders. The daemon implements it.
type ModelStorage interface {
	// Storage returns the space on disk of the models of each model folder,
	// the free space of its disk, the models that Spork downloaded from one
	// repo more than once, and the last use of each model. It reads sizes
	// only and changes nothing.
	Storage(ctx context.Context) (apitypes.LibraryStorage, error)
}

// handleLibraryStorage answers the storage view of the model folders. Every
// list of the answer is a list in JSON, never null.
func (s *Server) handleLibraryStorage(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelStorage
	if service == nil {
		writeNotAvailable(w, modelStorageFeature)
		return
	}
	out, err := service.Storage(r.Context())
	if err != nil {
		writeFailure(w, err, "Spork could not measure the model folders.")
		return
	}
	if out.Folders == nil {
		out.Folders = []apitypes.StorageFolder{}
	}
	if out.Duplicates == nil {
		out.Duplicates = []apitypes.StorageDuplicate{}
	}
	for i := range out.Folders {
		if out.Folders[i].Models == nil {
			out.Folders[i].Models = []apitypes.StorageModel{}
		}
	}
	for i := range out.Duplicates {
		if out.Duplicates[i].Models == nil {
			out.Duplicates[i].Models = []string{}
		}
	}
	WriteJSON(w, http.StatusOK, out)
}

// modelNotesFeature is the name of the notes of the model folders in
// Meta.Features.
const modelNotesFeature = "model_notes"

// ModelNotes is what the API asks of the items of the model folders that the
// model list leaves out. The daemon implements it.
type ModelNotes interface {
	// Notes scans the model folders, as a list of the models does, and returns
	// the items that the list leaves out, with their reasons. It changes
	// nothing.
	Notes(ctx context.Context) (apitypes.LibraryNotes, error)
}

// handleLibraryNotes answers what the model list leaves out. The list of
// items is a list in JSON, never null.
func (s *Server) handleLibraryNotes(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelNotes
	if service == nil {
		writeNotAvailable(w, modelNotesFeature)
		return
	}
	out, err := service.Notes(r.Context())
	if err != nil {
		writeFailure(w, err, "Spork could not read the model folders.")
		return
	}
	if out.Unlisted == nil {
		out.Unlisted = []apitypes.UnlistedEntry{}
	}
	if out.Counts == nil {
		out.Counts = map[apitypes.UnlistedReason]int{}
	}
	if out.SlowFolders == nil {
		out.SlowFolders = []string{}
	}
	WriteJSON(w, http.StatusOK, out)
}
