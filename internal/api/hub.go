package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/hub"
)

// hubFeature is the name of the Hub client in Meta.Features.
const hubFeature = "hub"

// downloadsFeature is the name of the download manager in Meta.Features.
const downloadsFeature = "downloads"

// Hub is what the API asks of the Hub client. *hub.Client has these
// methods. Each call sends requests to the Hugging Face Hub, so a route
// calls it only for a request of its caller.
type Hub interface {
	// Search returns the repos that fit the query.
	Search(ctx context.Context, query hub.SearchQuery) (apitypes.HubSearchResponse, error)
	// Repo returns a repo at a revision, with its files grouped into
	// choices. An empty revision means main.
	Repo(ctx context.Context, repo, revision string) (apitypes.HubRepo, error)
	// Card returns the model card of a repo at a revision.
	Card(ctx context.Context, repo, revision string) (apitypes.HubCard, error)
}

// HubDownloads is what the API asks of the download manager of the Hub.
// *hub.Downloads has these methods. Only Add sends a request to the Hub at
// once; the downloads run in the background, one at a time.
type HubDownloads interface {
	// List returns the downloads in the order they were added.
	List(ctx context.Context) (apitypes.HubDownloadList, error)
	// Add reads the repo from the Hub, and puts a download of the choice in
	// the list.
	Add(ctx context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error)
	// Pause stops a download that runs or waits.
	Pause(ctx context.Context, id string) (apitypes.HubDownload, error)
	// Resume puts a paused download back in the queue.
	Resume(ctx context.Context, id string) (apitypes.HubDownload, error)
	// Retry puts a failed or cancelled download back in the queue.
	Retry(ctx context.Context, id string) (apitypes.HubDownload, error)
	// Cancel ends a download, and with removeFiles removes its folder.
	Cancel(ctx context.Context, id string, removeFiles bool) (apitypes.HubDownload, error)
}

// hubStatus returns the status of the answer for a code of the Hub client.
// It returns false for any other code. No code answers 401: the workbench
// reads a 401 as the end of its session.
func hubStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeInvalidRequest:
		return http.StatusBadRequest, true
	case apitypes.CodeHubGated:
		return http.StatusForbidden, true
	case apitypes.CodeHubNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeHubRateLimited:
		return http.StatusTooManyRequests, true
	case apitypes.CodeHubOffline, apitypes.CodeHubAnswerTooLarge, apitypes.CodeHubBadAnswer:
		return http.StatusBadGateway, true
	case apitypes.CodeHubDownloadNotFound, apitypes.CodeHubChoiceNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeHubDownloadState, apitypes.CodeHubChoiceIncomplete, apitypes.CodeHubDownloadExists,
		apitypes.CodeHubQueueFull, apitypes.CodeHubNoModelsFolder, apitypes.CodeHubFolderRefused, apitypes.CodeHubNoSpace:
		return http.StatusConflict, true
	}
	return 0, false
}

// writeHubError answers for an error of the Hub client. An error with a
// code goes to the caller with its code, its message and its detail. Every
// other error is a failure of the daemon.
func writeHubError(w http.ResponseWriter, err error, failure string) {
	var coded *hub.Error
	if errors.As(err, &coded) {
		if status, ok := hubStatus(coded.Code); ok {
			noteError(w, err)
			detail := map[string]any{}
			if coded.Parameter != "" {
				detail["parameter"] = coded.Parameter
			}
			if !coded.RetryAt.IsZero() {
				detail["retry_at"] = coded.RetryAt.UTC().Format(time.RFC3339)
			}
			WriteErrorDetail(w, status, coded.Code, coded.Message, detail)
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleHubSearch answers with the repos of a search. The query parameters
// are q, format, task and sort.
func (s *Server) handleHubSearch(w http.ResponseWriter, r *http.Request) {
	service := s.services.Hub
	if service == nil {
		writeNotAvailable(w, hubFeature)
		return
	}
	query := r.URL.Query()
	result, err := service.Search(r.Context(), hub.SearchQuery{
		Text:   query.Get(apitypes.HubQueryParameter),
		Format: apitypes.HubFormat(query.Get(apitypes.HubFormatParameter)),
		Task:   query.Get(apitypes.HubTaskParameter),
		Sort:   apitypes.HubSort(query.Get(apitypes.HubSortParameter)),
	})
	if err != nil {
		writeHubError(w, err, "Spork could not search the Hugging Face Hub.")
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// handleHubRepo answers with a repo and its choices. The query parameters
// are repo and revision.
func (s *Server) handleHubRepo(w http.ResponseWriter, r *http.Request) {
	service := s.services.Hub
	if service == nil {
		writeNotAvailable(w, hubFeature)
		return
	}
	query := r.URL.Query()
	result, err := service.Repo(r.Context(), query.Get(apitypes.HubRepoParameter), query.Get(apitypes.HubRevisionParameter))
	if err != nil {
		writeHubError(w, err, "Spork could not read the repo from the Hugging Face Hub.")
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// handleHubCard answers with the model card of a repo. The query
// parameters are repo and revision.
func (s *Server) handleHubCard(w http.ResponseWriter, r *http.Request) {
	service := s.services.Hub
	if service == nil {
		writeNotAvailable(w, hubFeature)
		return
	}
	query := r.URL.Query()
	result, err := service.Card(r.Context(), query.Get(apitypes.HubRepoParameter), query.Get(apitypes.HubRevisionParameter))
	if err != nil {
		writeHubError(w, err, "Spork could not read the model card from the Hugging Face Hub.")
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// handleHubDownloads answers with the downloads.
func (s *Server) handleHubDownloads(w http.ResponseWriter, r *http.Request) {
	service := s.services.Downloads
	if service == nil {
		writeNotAvailable(w, downloadsFeature)
		return
	}
	list, err := service.List(r.Context())
	if err != nil {
		writeHubError(w, err, "Spork could not list the downloads.")
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// handleHubDownloadAdd puts a download of a choice in the list. The answer
// is 202 with the download in the state queued: it runs in the background.
func (s *Server) handleHubDownloadAdd(w http.ResponseWriter, r *http.Request) {
	service := s.services.Downloads
	if service == nil {
		writeNotAvailable(w, downloadsFeature)
		return
	}
	var in apitypes.HubDownloadRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	job, err := service.Add(r.Context(), in)
	if err != nil {
		writeHubError(w, err, "Spork could not add the download.")
		return
	}
	WriteJSON(w, http.StatusAccepted, job)
}

// hubDownloadAction answers a route that changes one download: pause,
// resume or retry.
func (s *Server) hubDownloadAction(w http.ResponseWriter, r *http.Request,
	act func(HubDownloads, context.Context, string) (apitypes.HubDownload, error), failure string) {
	service := s.services.Downloads
	if service == nil {
		writeNotAvailable(w, downloadsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	job, err := act(service, r.Context(), id)
	if err != nil {
		writeHubError(w, err, failure)
		return
	}
	WriteJSON(w, http.StatusOK, job)
}

// handleHubDownloadPause pauses a download.
func (s *Server) handleHubDownloadPause(w http.ResponseWriter, r *http.Request) {
	s.hubDownloadAction(w, r, HubDownloads.Pause, "Spork could not pause the download.")
}

// handleHubDownloadResume resumes a paused download.
func (s *Server) handleHubDownloadResume(w http.ResponseWriter, r *http.Request) {
	s.hubDownloadAction(w, r, HubDownloads.Resume, "Spork could not resume the download.")
}

// handleHubDownloadRetry retries a failed or cancelled download.
func (s *Server) handleHubDownloadRetry(w http.ResponseWriter, r *http.Request) {
	s.hubDownloadAction(w, r, HubDownloads.Retry, "Spork could not retry the download.")
}

// handleHubDownloadCancel cancels a download. The body, which can be left
// out, says whether its files go too.
func (s *Server) handleHubDownloadCancel(w http.ResponseWriter, r *http.Request) {
	service := s.services.Downloads
	if service == nil {
		writeNotAvailable(w, downloadsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.HubDownloadCancelRequest
	if !decodeJSON(w, r, &in, bodyCanBeLeftOut) {
		return
	}
	job, err := service.Cancel(r.Context(), id, in.RemoveFiles)
	if err != nil {
		writeHubError(w, err, "Spork could not cancel the download.")
		return
	}
	WriteJSON(w, http.StatusOK, job)
}
