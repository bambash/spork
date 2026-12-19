package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/hub"
)

// fakeHub is the Hub service of the tests. It records the arguments of the
// last call and returns the values and the error it holds.
type fakeHub struct {
	mu sync.Mutex
	// query is the query of the last search.
	query hub.SearchQuery
	// repo and revision are the arguments of the last repo or card call.
	repo, revision string
	search         apitypes.HubSearchResponse
	detail         apitypes.HubRepo
	card           apitypes.HubCard
	err            error
}

func (f *fakeHub) Search(_ context.Context, query hub.SearchQuery) (apitypes.HubSearchResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query = query
	return f.search, f.err
}

func (f *fakeHub) Repo(_ context.Context, repo, revision string) (apitypes.HubRepo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repo, f.revision = repo, revision
	return f.detail, f.err
}

func (f *fakeHub) Card(_ context.Context, repo, revision string) (apitypes.HubCard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repo, f.revision = repo, revision
	return f.card, f.err
}

func hubHarness(t *testing.T, service Hub) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Hub = service })
}

func TestHubRoutesAnswerNotAvailableWithoutTheClient(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{
		"/api/v1/hub/search?q=heron",
		"/api/v1/hub/repo?repo=mapleworks/heron-7b",
		"/api/v1/hub/card?repo=mapleworks/heron-7b",
	} {
		rec := h.serve(request(http.MethodGet, path, withBearer(h.token), withHost(h.host)))
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != hubFeature {
			t.Errorf("%s: detail %v, want feature %s", path, info.Detail, hubFeature)
		}
	}
}

func TestHubSearchPassesTheQuery(t *testing.T) {
	service := &fakeHub{search: apitypes.HubSearchResponse{
		Results: []apitypes.HubRepoSummary{{ID: "mapleworks/heron-7b-gguf", Formats: []apitypes.HubFormat{apitypes.HubFormatGGUF}}},
	}}
	h := hubHarness(t, service)
	rec := h.serve(request(http.MethodGet, "/api/v1/hub/search?q=heron&format=gguf&task=text-generation&sort=likes",
		withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	want := hub.SearchQuery{Text: "heron", Format: apitypes.HubFormatGGUF, Task: "text-generation", Sort: apitypes.HubSortLikes}
	if service.query != want {
		t.Errorf("query = %+v, want %+v", service.query, want)
	}
	got := decode[apitypes.HubSearchResponse](t, rec)
	if len(got.Results) != 1 || got.Results[0].ID != "mapleworks/heron-7b-gguf" {
		t.Errorf("results = %+v, want the fake results", got.Results)
	}
}

func TestHubRepoAndCardPassTheRepoAndTheRevision(t *testing.T) {
	service := &fakeHub{detail: apitypes.HubRepo{ID: "mapleworks/heron-7b", Revision: "v1"}, card: apitypes.HubCard{Present: true, Text: "# Heron"}}
	h := hubHarness(t, service)
	rec := h.serve(request(http.MethodGet, "/api/v1/hub/repo?repo=mapleworks/heron-7b&revision=v1",
		withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if service.repo != "mapleworks/heron-7b" || service.revision != "v1" {
		t.Errorf("repo call got %q at %q, want mapleworks/heron-7b at v1", service.repo, service.revision)
	}
	rec = h.serve(request(http.MethodGet, "/api/v1/hub/card?repo=mapleworks/heron-7b&revision=v1",
		withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if service.repo != "mapleworks/heron-7b" || service.revision != "v1" {
		t.Errorf("card call got %q at %q, want mapleworks/heron-7b at v1", service.repo, service.revision)
	}
}

func TestHubErrorsHaveTheirStatus(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		detail map[string]string
	}{
		{
			name:   "a repo ID that is not valid",
			err:    &hub.Error{Code: apitypes.CodeInvalidRequest, Parameter: apitypes.HubRepoParameter, Message: "example"},
			status: http.StatusBadRequest, code: apitypes.CodeInvalidRequest,
			detail: map[string]string{"parameter": apitypes.HubRepoParameter},
		},
		{
			name:   "gated",
			err:    &hub.Error{Code: apitypes.CodeHubGated, Message: "example"},
			status: http.StatusForbidden, code: apitypes.CodeHubGated,
		},
		{
			name:   "not found",
			err:    &hub.Error{Code: apitypes.CodeHubNotFound, Message: "example"},
			status: http.StatusNotFound, code: apitypes.CodeHubNotFound,
		},
		{
			name:   "rate limited with a time",
			err:    &hub.Error{Code: apitypes.CodeHubRateLimited, Message: "example", RetryAt: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)},
			status: http.StatusTooManyRequests, code: apitypes.CodeHubRateLimited,
			detail: map[string]string{"retry_at": "2031-03-04T05:06:07Z"},
		},
		{
			name:   "offline",
			err:    &hub.Error{Code: apitypes.CodeHubOffline, Message: "example"},
			status: http.StatusBadGateway, code: apitypes.CodeHubOffline,
		},
		{
			name:   "answer too large",
			err:    &hub.Error{Code: apitypes.CodeHubAnswerTooLarge, Message: "example"},
			status: http.StatusBadGateway, code: apitypes.CodeHubAnswerTooLarge,
		},
		{
			name:   "bad answer",
			err:    &hub.Error{Code: apitypes.CodeHubBadAnswer, Message: "example"},
			status: http.StatusBadGateway, code: apitypes.CodeHubBadAnswer,
		},
		{
			name:   "a daemon failure",
			err:    errors.New("disk"),
			status: http.StatusInternalServerError, code: "internal_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := hubHarness(t, &fakeHub{err: tt.err})
			rec := h.serve(request(http.MethodGet, "/api/v1/hub/repo?repo=mapleworks/heron-7b",
				withBearer(h.token), withHost(h.host)))
			info := wantError(t, rec, tt.status, tt.code)
			for key, want := range tt.detail {
				if info.Detail[key] != want {
					t.Errorf("detail %s = %v, want %s", key, info.Detail[key], want)
				}
			}
			if rec.Code == http.StatusUnauthorized {
				t.Error("a Hub error answered 401")
			}
		})
	}
}
