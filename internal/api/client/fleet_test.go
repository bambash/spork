package client_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// fleetCase is one call of the typed fleet calls, against a stub that gives
// one answer.
type fleetCase struct {
	name       string
	method     string
	path       string // the escaped path, with no query
	status     int
	answer     string
	call       func(t *testing.T, c *client.Client) error
	body       string // the wanted body of the request, or "" for none
	wantErr    bool
	wantStatus int    // the status of a *client.Error
	wantCode   string // the code of a *client.Error
}

// TestFleetCalls checks the method, the path, the body, the decoded answer,
// and a coded error of each typed fleet call.
func TestFleetCalls(t *testing.T) {
	tests := []fleetCase{
		{
			name: "models", method: http.MethodGet, path: "/api/v1/models", status: http.StatusOK,
			answer: `{"models":[{"id":"demo-mirepoix-9b","name":"Mirepoix 9B"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				models, err := c.Models(testContext(t))
				if err == nil && (len(models) != 1 || models[0].ID != "demo-mirepoix-9b" || models[0].Name != "Mirepoix 9B") {
					t.Errorf("models = %+v", models)
				}
				return err
			},
		},
		{
			name: "models with a null list", method: http.MethodGet, path: "/api/v1/models", status: http.StatusOK,
			answer: `{"models":null}`,
			call: func(t *testing.T, c *client.Client) error {
				models, err := c.Models(testContext(t))
				if err == nil && models == nil {
					t.Error("models is nil, want an empty list")
				}
				return err
			},
		},
		{
			name: "fleet", method: http.MethodGet, path: "/api/v1/fleet", status: http.StatusOK,
			answer: `{"instances":[{"id":"i-1","model":"demo-mirepoix-9b","state":"ready"}]}`,
			call: func(t *testing.T, c *client.Client) error {
				list, err := c.Fleet(testContext(t))
				if err == nil && (len(list) != 1 || list[0].ID != "i-1" || list[0].State != apitypes.InstanceReady) {
					t.Errorf("fleet = %+v", list)
				}
				return err
			},
		},
		{
			name: "start an instance", method: http.MethodPost, path: "/api/v1/fleet/instances", status: http.StatusAccepted,
			answer: `{"id":"i-2","model":"demo-mirepoix-9b","state":"starting"}`,
			// The field is null without launch settings, and the daemon reads it as none.
			body: `{"model":"demo-mirepoix-9b","options":null}`,
			call: func(t *testing.T, c *client.Client) error {
				inst, err := c.StartInstance(testContext(t), apitypes.StartInstanceRequest{Model: "demo-mirepoix-9b"})
				if err == nil && (inst.ID != "i-2" || inst.State != apitypes.InstanceStarting) {
					t.Errorf("start = %+v", inst)
				}
				return err
			},
		},
		{
			name: "a start that is busy", method: http.MethodPost, path: "/api/v1/fleet/instances", status: http.StatusConflict,
			answer: `{"error":{"code":"busy","message":"Another model is loaded.","detail":{"instance":"i-1"}}}`,
			// The field is null without launch settings, and the daemon reads it as none.
			body: `{"model":"demo-mirepoix-9b","options":null}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.StartInstance(testContext(t), apitypes.StartInstanceRequest{Model: "demo-mirepoix-9b"})
				return err
			},
			wantErr: true, wantStatus: http.StatusConflict, wantCode: apitypes.CodeBusy,
		},
		{
			name: "a start refused with advice", method: http.MethodPost, path: "/api/v1/fleet/instances", status: http.StatusUnprocessableEntity,
			answer: `{"error":{"code":"launch_refused","message":"The engine cannot start.","detail":{"key":"context","advice":{"code":"x","cause":"The context is too long.","next_step":"Lower it."}}}}`,
			// The field is null without launch settings, and the daemon reads it as none.
			body: `{"model":"demo-mirepoix-9b","options":null}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.StartInstance(testContext(t), apitypes.StartInstanceRequest{Model: "demo-mirepoix-9b"})
				var ce *client.Error
				if errors.As(err, &ce) {
					advice, _ := ce.Detail["advice"].(map[string]any)
					if advice["next_step"] != "Lower it." {
						t.Errorf("detail = %v, want the advice", ce.Detail)
					}
				}
				return err
			},
			wantErr: true, wantStatus: http.StatusUnprocessableEntity, wantCode: apitypes.CodeLaunchRefused,
		},
		{
			name: "stop an instance with an escaped ID", method: http.MethodDelete, path: "/api/v1/fleet/instances/i-a%2Fb", status: http.StatusAccepted,
			answer: `{"id":"i-a/b","model":"demo-mirepoix-9b","state":"stopping"}`,
			call: func(t *testing.T, c *client.Client) error {
				inst, err := c.StopInstance(testContext(t), "i-a/b")
				if err == nil && inst.State != apitypes.InstanceStopping {
					t.Errorf("stop = %+v", inst)
				}
				return err
			},
		},
		{
			name: "stop an instance that is gone", method: http.MethodDelete, path: "/api/v1/fleet/instances/i-9", status: http.StatusNotFound,
			answer: `{"error":{"code":"instance_not_found","message":"No such instance."}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.StopInstance(testContext(t), "i-9")
				return err
			},
			wantErr: true, wantStatus: http.StatusNotFound, wantCode: apitypes.CodeInstanceNotFound,
		},
		{
			name: "read the policy", method: http.MethodGet, path: "/api/v1/fleet/policy", status: http.StatusOK,
			answer: `{"idle_unload_minutes":5,"pinned":["demo-brioche-27b"]}`,
			call: func(t *testing.T, c *client.Client) error {
				p, err := c.FleetPolicy(testContext(t))
				if err == nil && (p.IdleUnloadMinutes != 5 || len(p.Pinned) != 1 || p.Pinned[0] != "demo-brioche-27b") {
					t.Errorf("policy = %+v", p)
				}
				return err
			},
		},
		{
			name: "replace the policy", method: http.MethodPut, path: "/api/v1/fleet/policy", status: http.StatusOK,
			answer: `{"idle_unload_minutes":5,"pinned":["demo-brioche-27b","demo-mirepoix-9b"]}`,
			body:   `{"idle_unload_minutes":5,"pinned":["demo-brioche-27b","demo-mirepoix-9b"]}`,
			call: func(t *testing.T, c *client.Client) error {
				p, err := c.SetFleetPolicy(testContext(t), apitypes.FleetPolicy{
					IdleUnloadMinutes: 5, Pinned: []string{"demo-brioche-27b", "demo-mirepoix-9b"},
				})
				if err == nil && len(p.Pinned) != 2 {
					t.Errorf("policy = %+v", p)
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
			if ce.Status != tt.wantStatus || ce.Code != tt.wantCode {
				t.Errorf("error = %d %s, want %d %s", ce.Status, ce.Code, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

// assertSameJSON checks that two texts hold the same JSON value.
func assertSameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("body %q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Errorf("body = %s, want %s", gb, wb)
	}
}

// TestInstanceLog checks the path, the lines parameter, and the list of the
// log call. A count of 0 sends no parameter, and a null list is an empty list.
// TestCancelLoadSendsTheCondition: the cancel sends the DELETE of the instance
// with the parameter while=queued, and reads the instance that the daemon
// answers.
func TestCancelLoadSendsTheCondition(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotQuery string
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		gotPath, gotQuery = r.URL.EscapedPath(), r.URL.RawQuery
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"i-a/b","model":"demo-mirepoix-9b","state":"stopping"}`)
	})
	c := newClient(t, stubLayout(t, s.addr))
	inst, err := c.CancelLoad(testContext(t), "i-a/b")
	if err != nil {
		t.Fatalf("CancelLoad: %v", err)
	}
	if inst.State != apitypes.InstanceStopping {
		t.Errorf("answer = %+v, want stopping", inst)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/api/v1/fleet/instances/i-a%2Fb" {
		t.Errorf("path = %s", gotPath)
	}
	if gotQuery != "while=queued" {
		t.Errorf("query = %q, want while=queued", gotQuery)
	}
	if _, err := c.CancelLoad(testContext(t), ""); err == nil {
		t.Error("CancelLoad with an empty ID gave no error")
	}
}

func TestInstanceLog(t *testing.T) {
	tests := []struct {
		name   string
		lines  int
		answer string
		query  string // the raw query that the request must carry, or "" for none
		want   int    // the number of lines in the answer
	}{
		{name: "the default", lines: 0, answer: `{"lines":["one","two"]}`, query: "", want: 2},
		{name: "a count", lines: 40, answer: `{"lines":["one","two"]}`, query: "lines=40", want: 2},
		{name: "a null list", lines: 5, answer: `{"lines":null}`, query: "lines=5", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var gotPath, gotQuery string
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				mu.Lock()
				gotPath, gotQuery = r.URL.EscapedPath(), r.URL.RawQuery
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.answer)
			})
			c := newClient(t, stubLayout(t, s.addr))
			lines, err := c.InstanceLog(testContext(t), "i-1", tt.lines)
			if err != nil {
				t.Fatalf("InstanceLog: %v", err)
			}
			if lines == nil || len(lines) != tt.want {
				t.Errorf("lines = %q, want %d lines", lines, tt.want)
			}
			mu.Lock()
			defer mu.Unlock()
			if gotPath != "/api/v1/fleet/instances/i-1/log" {
				t.Errorf("path = %s", gotPath)
			}
			if gotQuery != tt.query {
				t.Errorf("query = %q, want %q", gotQuery, tt.query)
			}
		})
	}
}
