package client_test

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// hubCase is one call of the typed download calls, against a stub that gives
// one answer.
type hubCase struct {
	name       string
	method     string
	path       string // the escaped path, with no query
	query      string // the raw query, or "" for none
	status     int
	answer     string
	call       func(t *testing.T, c *client.Client) error
	body       string // the wanted body of the request, or "" for none
	wantStatus int    // the status of a *client.Error
	wantCode   string // the code of a *client.Error, or "" for no error
}

// TestHubCalls checks the method, the escaped path, the query, the body, the
// decoded answer, a null list, and a coded error of each download call.
func TestHubCalls(t *testing.T) {
	tests := []hubCase{
		{
			name: "catalog", method: http.MethodGet, path: "/api/v1/catalog", status: http.StatusOK,
			answer: `{"schema_version":1,"version":3,"families":[{"id":"tern-9b","name":"Tern 9B"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				cat, err := c.Catalog(testContext(t))
				if err == nil && (cat.Version != 3 || len(cat.Families) != 1 || cat.Families[0].Name != "Tern 9B") {
					t.Errorf("catalog = %+v", cat)
				}
				return err
			},
		},
		{
			name: "catalog fit with a null list", method: http.MethodGet, path: "/api/v1/catalog/fit", status: http.StatusOK,
			answer: `{"models":null,"truncated":false,"basis":null}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.CatalogFit(testContext(t))
				if err == nil && list.Models == nil {
					t.Error("models is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "library storage", method: http.MethodGet, path: "/api/v1/library/storage", status: http.StatusOK,
			answer: `{"folders":[{"path":"/models/main","managed":true,"model_bytes":1024,"free_bytes":2048,"total_bytes":4096,"models":[]}],"duplicates":null,"partial":false,"measured_at":"2026-12-23T10:00:00Z"}`,
			call: func(t *testing.T, c *client.Client) error {
				st, err := c.LibraryStorage(testContext(t))
				if err == nil && (len(st.Folders) != 1 || !st.Folders[0].Managed || st.Folders[0].FreeBytes == nil || *st.Folders[0].FreeBytes != 2048) {
					t.Errorf("storage = %+v", st)
				}
				return err
			},
		},
		{
			name: "hub repo at a revision", method: http.MethodGet, path: "/api/v1/hub/repo", query: "repo=example%2FTern-9B-Basalt&revision=main", status: http.StatusOK,
			answer: `{"id":"example/Tern-9B-Basalt","revision":"main","commit":"","choices":null}`,
			call: func(t *testing.T, c *client.Client) error {
				repo, err := c.HubRepo(testContext(t), "example/Tern-9B-Basalt", "main")
				if err == nil && (repo.ID != "example/Tern-9B-Basalt" || repo.Choices == nil) {
					t.Errorf("repo = %+v", repo)
				}
				return err
			},
		},
		{
			name: "hub repo without a revision", method: http.MethodGet, path: "/api/v1/hub/repo", query: "repo=example%2FTern-9B-Basalt", status: http.StatusOK,
			answer: `{"id":"example/Tern-9B-Basalt","revision":"","commit":"","choices":[]}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.HubRepo(testContext(t), "example/Tern-9B-Basalt", "")
				return err
			},
		},
		{
			name: "hub repo that is not found", method: http.MethodGet, path: "/api/v1/hub/repo", query: "repo=example%2Fmissing", status: http.StatusNotFound,
			answer: `{"error":{"code":"hub_not_found","message":"The Hub has no repo of that name."}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.HubRepo(testContext(t), "example/missing", "")
				return err
			},
			wantStatus: http.StatusNotFound, wantCode: apitypes.CodeHubNotFound,
		},
		{
			name: "hub downloads", method: http.MethodGet, path: "/api/v1/hub/downloads", status: http.StatusOK,
			answer: `{"downloads":[{"id":"d-1a2b3c4d","repo":"example/Tern-9B-Basalt","state":"running"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.HubDownloads(testContext(t))
				if err == nil && (len(list) != 1 || list[0].ID != "d-1a2b3c4d" || list[0].State != apitypes.HubDownloadRunning) {
					t.Errorf("downloads = %+v", list)
				}
				return err
			},
		},
		{
			name: "hub downloads with a null list", method: http.MethodGet, path: "/api/v1/hub/downloads", status: http.StatusOK,
			answer: `{"downloads":null}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.HubDownloads(testContext(t))
				if err == nil && list == nil {
					t.Error("downloads is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "add a download", method: http.MethodPost, path: "/api/v1/hub/downloads", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"queued"}`,
			body:   `{"repo":"example/Tern-9B-Basalt","revision":"0123456789abcdef0123456789abcdef01234567","choice":"gguf:tern-9b.Q4.gguf"}`,
			call: func(t *testing.T, c *client.Client) error {
				job, err := c.AddHubDownload(testContext(t), apitypes.HubDownloadRequest{
					Repo: "example/Tern-9B-Basalt", Revision: "0123456789abcdef0123456789abcdef01234567", Choice: "gguf:tern-9b.Q4.gguf",
				})
				if err == nil && (job.ID != "d-1a2b3c4d" || job.State != apitypes.HubDownloadQueued) {
					t.Errorf("job = %+v", job)
				}
				return err
			},
		},
		{
			name: "add a download while the Hub is offline", method: http.MethodPost, path: "/api/v1/hub/downloads", status: http.StatusServiceUnavailable,
			answer: `{"error":{"code":"hub_offline","message":"The Hub cannot be reached."}}`,
			body:   `{"repo":"example/Tern-9B-Basalt","revision":"","choice":"gguf:tern-9b.Q4.gguf"}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.AddHubDownload(testContext(t), apitypes.HubDownloadRequest{Repo: "example/Tern-9B-Basalt", Choice: "gguf:tern-9b.Q4.gguf"})
				return err
			},
			wantStatus: http.StatusServiceUnavailable, wantCode: apitypes.CodeHubOffline,
		},
		{
			name: "pause a download", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/pause", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"paused"}`,
			call: func(t *testing.T, c *client.Client) error {
				job, err := c.PauseHubDownload(testContext(t), "d-1a2b3c4d")
				if err == nil && job.State != apitypes.HubDownloadPaused {
					t.Errorf("job = %+v", job)
				}
				return err
			},
		},
		{
			name: "resume a download", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/resume", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"queued"}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.ResumeHubDownload(testContext(t), "d-1a2b3c4d")
				return err
			},
		},
		{
			name: "retry a download", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/retry", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"queued"}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.RetryHubDownload(testContext(t), "d-1a2b3c4d")
				return err
			},
		},
		{
			name: "cancel a download and keep its files", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/cancel", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"cancelled"}`,
			body:   `{"remove_files":false}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.CancelHubDownload(testContext(t), "d-1a2b3c4d", false)
				return err
			},
		},
		{
			name: "cancel a download and remove its files", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/cancel", status: http.StatusOK,
			answer: `{"id":"d-1a2b3c4d","state":"cancelled"}`,
			body:   `{"remove_files":true}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.CancelHubDownload(testContext(t), "d-1a2b3c4d", true)
				return err
			},
		},
		{
			name: "an ID with a slash is escaped", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1%2F2/pause", status: http.StatusOK,
			answer: `{"id":"d-1/2","state":"paused"}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.PauseHubDownload(testContext(t), "d-1/2")
				return err
			},
		},
		{
			name: "a download that is not in its state", method: http.MethodPost, path: "/api/v1/hub/downloads/d-1a2b3c4d/resume", status: http.StatusConflict,
			answer: `{"error":{"code":"hub_download_state","message":"The download is not paused."}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.ResumeHubDownload(testContext(t), "d-1a2b3c4d")
				return err
			},
			wantStatus: http.StatusConflict, wantCode: apitypes.CodeHubDownloadState,
		},
		{
			name: "a download that does not exist", method: http.MethodPost, path: "/api/v1/hub/downloads/d-missing/cancel", status: http.StatusNotFound,
			answer: `{"error":{"code":"hub_download_not_found","message":"No such download."}}`,
			body:   `{"remove_files":false}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.CancelHubDownload(testContext(t), "d-missing", false)
				return err
			},
			wantStatus: http.StatusNotFound, wantCode: apitypes.CodeHubDownloadNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			escaped := ""
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				mu.Lock()
				escaped = r.URL.EscapedPath()
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			})
			c := newClient(t, stubLayout(t, s.addr))
			err := tt.call(t, c)

			var req seen
			for _, r := range s.seen() {
				if !r.isPing() {
					req = r
				}
			}
			if req.method != tt.method {
				t.Errorf("method = %s, want %s", req.method, tt.method)
			}
			mu.Lock()
			gotPath := escaped
			mu.Unlock()
			if gotPath != tt.path {
				t.Errorf("escaped path = %s, want %s", gotPath, tt.path)
			}
			if req.query != tt.query {
				t.Errorf("query = %q, want %q", req.query, tt.query)
			}
			if tt.body != "" {
				assertSameJSON(t, req.body, tt.body)
			}
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			var ce *client.Error
			if !errors.As(err, &ce) {
				t.Fatalf("error = %v, want a *client.Error", err)
			}
			if ce.Status != tt.wantStatus || ce.Code != tt.wantCode {
				t.Errorf("error = %d %s, want %d %s", ce.Status, ce.Code, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

// TestHubRejectsAnEmptyID checks that the download calls that need a repo or
// an ID refuse an empty one before they send a request.
func TestHubRejectsAnEmptyID(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx := testContext(t)
	if _, err := c.HubRepo(ctx, "", ""); err == nil {
		t.Error("HubRepo with an empty repo gave no error")
	}
	if _, err := c.AddHubDownload(ctx, apitypes.HubDownloadRequest{Choice: "checkpoint"}); err == nil {
		t.Error("AddHubDownload with an empty repo gave no error")
	}
	if _, err := c.PauseHubDownload(ctx, ""); err == nil {
		t.Error("PauseHubDownload with an empty ID gave no error")
	}
	if _, err := c.CancelHubDownload(ctx, "", true); err == nil {
		t.Error("CancelHubDownload with an empty ID gave no error")
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}
