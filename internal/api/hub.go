package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/hub"
)

// hubFeature is the name of the Hub client in Meta.Features.
const hubFeature = "hub"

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
