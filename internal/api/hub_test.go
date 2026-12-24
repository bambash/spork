package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/hub"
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

// fakeDownloads is the download manager of the tests. It records the
// arguments of the last call and returns the download and the error it
// holds.
type fakeDownloads struct {
	mu          sync.Mutex
	req         apitypes.HubDownloadRequest
	id, action  string
	removeFiles bool
	job         apitypes.HubDownload
	err         error
}

func (f *fakeDownloads) List(context.Context) (apitypes.HubDownloadList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return apitypes.HubDownloadList{Downloads: []apitypes.HubDownload{}}, f.err
}

func (f *fakeDownloads) Add(_ context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.req = req
	return f.job, f.err
}

func (f *fakeDownloads) record(action, id string) (apitypes.HubDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.action, f.id = action, id
	return f.job, f.err
}

func (f *fakeDownloads) Pause(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.record("pause", id)
}

func (f *fakeDownloads) Resume(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.record("resume", id)
}

func (f *fakeDownloads) Retry(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.record("retry", id)
}

func (f *fakeDownloads) Cancel(_ context.Context, id string, removeFiles bool) (apitypes.HubDownload, error) {
	f.mu.Lock()
	f.removeFiles = removeFiles
	f.mu.Unlock()
	return f.record("cancel", id)
}

func downloadsHarness(t *testing.T, service HubDownloads) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Downloads = service })
}

func TestHubDownloadRoutesAnswerNotAvailableWithoutTheManager(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/hub/downloads", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/hub/downloads", withBearer(h.token), withHost(h.host),
			withJSON(`{"repo":"mapleworks/heron-7b","revision":"","choice":"checkpoint"}`)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/pause", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/resume", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/retry", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/cancel", withBearer(h.token), withHost(h.host)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != downloadsFeature {
			t.Errorf("%s %s: detail %v, want feature %s", req.Method, req.URL.Path, info.Detail, downloadsFeature)
		}
	}
}

func TestHubDownloadAddPassesTheRequest(t *testing.T) {
	service := &fakeDownloads{job: apitypes.HubDownload{ID: "d-0a0b0c0d", State: apitypes.HubDownloadQueued}}
	h := downloadsHarness(t, service)
	rec := h.serve(request(http.MethodPost, "/api/v1/hub/downloads", withBearer(h.token), withHost(h.host),
		withJSON(`{"repo":"mapleworks/heron-7b","revision":"v1","choice":"gguf:heron-7b-Q4_K_M.gguf"}`)))
	wantStatus(t, rec, http.StatusAccepted)
	want := apitypes.HubDownloadRequest{Repo: "mapleworks/heron-7b", Revision: "v1", Choice: "gguf:heron-7b-Q4_K_M.gguf"}
	if service.req != want {
		t.Errorf("request = %+v, want %+v", service.req, want)
	}
}

func TestHubDownloadActionsPassTheID(t *testing.T) {
	tests := []struct {
		path, body, action string
		remove             bool
	}{
		{"/api/v1/hub/downloads/d-0a0b0c0d/pause", "", "pause", false},
		{"/api/v1/hub/downloads/d-0a0b0c0d/resume", "", "resume", false},
		{"/api/v1/hub/downloads/d-0a0b0c0d/retry", "", "retry", false},
		{"/api/v1/hub/downloads/d-0a0b0c0d/cancel", "", "cancel", false},
		{"/api/v1/hub/downloads/d-0a0b0c0d/cancel", `{"remove_files":true}`, "cancel", true},
	}
	for _, tt := range tests {
		service := &fakeDownloads{job: apitypes.HubDownload{ID: "d-0a0b0c0d"}}
		h := downloadsHarness(t, service)
		changes := []func(*http.Request){withBearer(h.token), withHost(h.host)}
		if tt.body != "" {
			changes = append(changes, withJSON(tt.body))
		}
		rec := h.serve(request(http.MethodPost, tt.path, changes...))
		wantStatus(t, rec, http.StatusOK)
		if service.action != tt.action || service.id != "d-0a0b0c0d" || service.removeFiles != tt.remove {
			t.Errorf("%s %s: action %q, id %q, remove %v", tt.path, tt.body, service.action, service.id, service.removeFiles)
		}
	}
}

func TestHubDownloadErrorsHaveTheirStatus(t *testing.T) {
	// A code is sent through the route whose service answers it: the codes of
	// a download by its ID through pause, and the codes of adding a download
	// through the add route.
	const pause = "/api/v1/hub/downloads/d-0a0b0c0d/pause"
	const add = "/api/v1/hub/downloads"
	tests := []struct {
		code   string
		status int
		path   string
		body   string
	}{
		{apitypes.CodeHubDownloadNotFound, http.StatusNotFound, pause, ""},
		{apitypes.CodeHubDownloadState, http.StatusConflict, pause, ""},
		{apitypes.CodeHubChoiceNotFound, http.StatusNotFound, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubChoiceIncomplete, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubDownloadExists, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubQueueFull, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubNoModelsFolder, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubFolderRefused, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
		{apitypes.CodeHubNoSpace, http.StatusConflict, add, `{"repo":"mapleworks/heron-7b","choice":"checkpoint"}`},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			h := downloadsHarness(t, &fakeDownloads{err: &hub.Error{Code: tt.code, Message: "The download cannot go on."}})
			opts := []func(*http.Request){withBearer(h.token), withHost(h.host)}
			if tt.body != "" {
				opts = append(opts, withJSON(tt.body))
			}
			rec := h.serve(request(http.MethodPost, tt.path, opts...))
			wantError(t, rec, tt.status, tt.code)
		})
	}
}
