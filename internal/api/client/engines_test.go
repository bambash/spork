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

// engineCase is one call of the typed engine calls, against a stub that gives
// one answer.
type engineCase struct {
	name       string
	method     string
	path       string // the escaped path, with no query
	status     int
	answer     string
	call       func(t *testing.T, c *client.Client) error
	body       string // the wanted body of the request, or "" for none
	wantErr    bool
	wantStatus int
	wantCode   string
}

// TestEngineCalls checks the method, the escaped path, the body, the decoded
// answer, and a coded error of each typed engine call.
func TestEngineCalls(t *testing.T) {
	tests := []engineCase{
		{
			name: "engines", method: http.MethodGet, path: "/api/v1/engines", status: http.StatusOK,
			answer: `{"engines":[{"id":"basalt","name":"Basalt","state":"working"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.Engines(testContext(t))
				if err == nil && (len(list) != 1 || list[0].ID != "basalt" || list[0].Name != "Basalt") {
					t.Errorf("engines = %+v", list)
				}
				return err
			},
		},
		{
			name: "engines with a null list", method: http.MethodGet, path: "/api/v1/engines", status: http.StatusOK,
			answer: `{"engines":null}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.Engines(testContext(t))
				if err == nil && list == nil {
					t.Error("engines is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "releases of an engine with a slash", method: http.MethodGet, path: "/api/v1/engines/a%2Fb/releases", status: http.StatusOK,
			answer: `{"engine":"a/b","latest":"0.11.0","releases":null}`,
			call: func(t *testing.T, c *client.Client) error {
				rel, err := c.EngineReleases(testContext(t), "a/b", false)
				if err == nil && (rel.Latest != "0.11.0" || rel.Releases == nil) {
					t.Errorf("releases = %+v, want latest 0.11.0 and an empty list", rel)
				}
				return err
			},
		},
		{
			name: "installs of an engine", method: http.MethodGet, path: "/api/v1/engines/basalt/installs", status: http.StatusOK,
			answer: `{"installs":[{"id":"j-1","engine":"basalt","version":"0.11.0","state":"running"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				jobs, err := c.EngineInstalls(testContext(t), "basalt")
				if err == nil && (len(jobs) != 1 || jobs[0].ID != "j-1") {
					t.Errorf("installs = %+v", jobs)
				}
				return err
			},
		},
		{
			name: "installs with a null list", method: http.MethodGet, path: "/api/v1/engines/basalt/installs", status: http.StatusOK,
			answer: `{"installs":null}`,
			call: func(t *testing.T, c *client.Client) error {
				jobs, err := c.EngineInstalls(testContext(t), "basalt")
				if err == nil && jobs == nil {
					t.Error("installs is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "start an install", method: http.MethodPost, path: "/api/v1/engines/basalt/installs", status: http.StatusAccepted,
			answer: `{"id":"j-2","engine":"basalt","version":"0.11.0","state":"running"}`,
			call: func(t *testing.T, c *client.Client) error {
				job, err := c.InstallEngine(testContext(t), "basalt", apitypes.EngineInstallRequest{Version: "0.11.0", MakeDefault: true, Confirm: true})
				if err == nil && job.ID != "j-2" {
					t.Errorf("job = %+v", job)
				}
				return err
			},
			body: `{"version":"0.11.0","make_default":true,"confirm":true}`,
		},
		{
			name: "refused install", method: http.MethodPost, path: "/api/v1/engines/basalt/installs", status: http.StatusConflict,
			answer: `{"error":{"code":"engine_install_running","message":"An install runs already."}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.InstallEngine(testContext(t), "basalt", apitypes.EngineInstallRequest{Version: "0.11.0"})
				return err
			},
			body: `{"version":"0.11.0","make_default":false}`, wantErr: true, wantStatus: http.StatusConflict, wantCode: "engine_install_running",
		},
		{
			name: "cancel an install", method: http.MethodDelete, path: "/api/v1/engines/basalt/installs/j-2", status: http.StatusOK,
			answer: `{"id":"j-2","engine":"basalt","state":"cancelled"}`,
			call: func(t *testing.T, c *client.Client) error {
				job, err := c.CancelEngineInstall(testContext(t), "basalt", "j-2")
				if err == nil && job.State != apitypes.EngineInstallCancelled {
					t.Errorf("job = %+v, want cancelled", job)
				}
				return err
			},
		},
		{
			name: "set the default copy", method: http.MethodPost, path: "/api/v1/engines/basalt/default", status: http.StatusNoContent,
			answer: "",
			call: func(t *testing.T, c *client.Client) error {
				return c.SetDefaultEngineCopy(testContext(t), "basalt", "c-1a2b3c")
			},
			body: `{"id":"c-1a2b3c"}`,
		},
		{
			name: "check a copy", method: http.MethodPost, path: "/api/v1/engines/basalt/installations/c-1a2b3c/check", status: http.StatusOK,
			answer: `{"id":"c-1a2b3c","version":"0.10.0","health":"ok","problems":[]}`,
			call: func(t *testing.T, c *client.Client) error {
				out, err := c.CheckEngineCopy(testContext(t), "basalt", "c-1a2b3c")
				if err == nil && (out.ID != "c-1a2b3c" || out.Health != apitypes.EngineHealthOK) {
					t.Errorf("copy = %+v", out)
				}
				return err
			},
		},
		{
			name: "remove a copy", method: http.MethodDelete, path: "/api/v1/engines/basalt/installations/c-1a2b3c", status: http.StatusNoContent,
			answer: "",
			call: func(t *testing.T, c *client.Client) error {
				return c.RemoveEngineCopy(testContext(t), "basalt", "c-1a2b3c")
			},
		},
		{
			name: "remove a copy that is not there", method: http.MethodDelete, path: "/api/v1/engines/basalt/installations/c-9", status: http.StatusNotFound,
			answer: `{"error":{"code":"engine_copy_not_found","message":"No such copy."}}`,
			call: func(t *testing.T, c *client.Client) error {
				return c.RemoveEngineCopy(testContext(t), "basalt", "c-9")
			},
			wantErr: true, wantStatus: http.StatusNotFound, wantCode: apitypes.CodeEngineCopyNotFound,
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
			if tt.body != "" {
				assertSameJSON(t, req.body, tt.body)
			}
			if !tt.wantErr {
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

// TestEngineReleasesRefreshOnlyWhenAsked checks that the query carries
// refresh=true for a call that asks the publisher, and no query otherwise.
func TestEngineReleasesRefreshOnlyWhenAsked(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"engine":"basalt","releases":[]}`)
	})
	c := newClient(t, stubLayout(t, s.addr))
	if _, err := c.EngineReleases(testContext(t), "basalt", false); err != nil {
		t.Fatalf("EngineReleases without refresh: %v", err)
	}
	if _, err := c.EngineReleases(testContext(t), "basalt", true); err != nil {
		t.Fatalf("EngineReleases with refresh: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 || queries[0] != "" || queries[1] != "refresh=true" {
		t.Errorf("queries = %q, want an empty query and refresh=true", queries)
	}
}

// TestEngineCallsSendNothingForAnEmptyID checks that every engine call with an
// empty engine, job or copy ID is an error before any request.
func TestEngineCallsSendNothingForAnEmptyID(t *testing.T) {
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
		_, _ = io.WriteString(w, `{}`)
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx := testContext(t)
	calls := map[string]func() error{
		"releases":       func() error { _, err := c.EngineReleases(ctx, "", false); return err },
		"installs":       func() error { _, err := c.EngineInstalls(ctx, ""); return err },
		"install":        func() error { _, err := c.InstallEngine(ctx, "", apitypes.EngineInstallRequest{}); return err },
		"cancel, no job": func() error { _, err := c.CancelEngineInstall(ctx, "basalt", ""); return err },
		"cancel, engine": func() error { _, err := c.CancelEngineInstall(ctx, "", "j-1"); return err },
		"default":        func() error { return c.SetDefaultEngineCopy(ctx, "", "c-1") },
		"default, copy":  func() error { return c.SetDefaultEngineCopy(ctx, "basalt", "") },
		"check":          func() error { _, err := c.CheckEngineCopy(ctx, "", "c-1"); return err },
		"check, copy":    func() error { _, err := c.CheckEngineCopy(ctx, "basalt", ""); return err },
		"remove":         func() error { return c.RemoveEngineCopy(ctx, "", "c-1") },
		"remove, copy":   func() error { return c.RemoveEngineCopy(ctx, "basalt", "") },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s with an empty ID gave no error", name)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want none", requests)
	}
}
