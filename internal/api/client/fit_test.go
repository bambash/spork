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

// TestFitCalls checks the method, the escaped path, the body, the decoded
// answer, a null list, a coded error, and an empty ID of the fit calls.
func TestFitCalls(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		path     string
		answer   string
		status   int
		call     func(t *testing.T, c *client.Client) error
		body     string
		wantErr  bool
		wantCode string
	}{
		{
			name: "fit list", method: http.MethodGet, path: "/api/v1/models/fit", status: http.StatusOK,
			answer: `{"models":[{"model":"demo-mirepoix-9b","label":"fits","unavailable":null}],"truncated":false,"basis":"current"}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.FitList(testContext(t))
				if err == nil && (len(list.Models) != 1 || list.Models[0].Model != "demo-mirepoix-9b" || list.Models[0].Label == nil || *list.Models[0].Label != apitypes.FitLabelFits) {
					t.Errorf("list = %+v", list)
				}
				return err
			},
		},
		{
			name: "fit list with a null list", method: http.MethodGet, path: "/api/v1/models/fit", status: http.StatusOK,
			answer: `{"models":null,"truncated":false,"basis":null}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.FitList(testContext(t))
				if err == nil && list.Models == nil {
					t.Error("models is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "fit without options", method: http.MethodPost, path: "/api/v1/models/demo-mirepoix-9b/fit", status: http.StatusOK,
			answer: `{"model":"demo-mirepoix-9b","engine":"fake","basis":"current","verdict":null,"unavailable":"machine_settling","shown":null}`,
			body:   `{"options":null}`,
			call: func(t *testing.T, c *client.Client) error {
				ans, err := c.Fit(testContext(t), "demo-mirepoix-9b", nil)
				if err == nil && (ans.Unavailable == nil || *ans.Unavailable != apitypes.FitUnavailableMachineSettling) {
					t.Errorf("answer = %+v, want machine_settling", ans)
				}
				return err
			},
		},
		{
			name: "fit with options", method: http.MethodPost, path: "/api/v1/models/demo-mirepoix-9b/fit", status: http.StatusOK,
			answer: `{"model":"demo-mirepoix-9b","engine":"fake","basis":null,"verdict":null,"unavailable":"no_idle_reading","shown":null}`,
			body:   `{"options":{"max-context":32768}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.Fit(testContext(t), "demo-mirepoix-9b", map[string]any{"max-context": 32768})
				return err
			},
		},
		{
			name: "fit of an unknown model", method: http.MethodPost, path: "/api/v1/models/demo-x/fit", status: http.StatusNotFound,
			answer: `{"error":{"code":"model_not_found","message":"no such model"}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.Fit(testContext(t), "demo-x", nil)
				return err
			},
			wantErr: true, wantCode: "model_not_found",
		},
		{
			name: "settings", method: http.MethodGet, path: "/api/v1/models/demo-a%2Fb/settings", status: http.StatusOK,
			answer: `{"model":"demo-a/b","engine":"fake","engine_name":"Fake engine","context_length":0,"context_key":"","context_default":0,"settings":[],"saved":{},"saved_problems":[],"effective":[],"proposal":{}}`,
			call: func(t *testing.T, c *client.Client) error {
				s, err := c.ModelSettings(testContext(t), "demo-a/b")
				if err == nil && s.Model != "demo-a/b" {
					t.Errorf("model = %q, want demo-a/b", s.Model)
				}
				return err
			},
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
			if ce.Code != tt.wantCode {
				t.Errorf("code = %s, want %s", ce.Code, tt.wantCode)
			}
		})
	}
}

// TestFitRejectsAnEmptyID checks that the calls that name a model refuse an
// empty ID before they send a request.
func TestFitRejectsAnEmptyID(t *testing.T) {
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
	if _, err := c.Fit(testContext(t), "", nil); err == nil {
		t.Error("Fit with an empty ID gave no error")
	}
	if _, err := c.ModelSettings(testContext(t), ""); err == nil {
		t.Error("ModelSettings with an empty ID gave no error")
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}
