package client_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// benchRunJSON is a saved run with the fields that the client reads.
const benchRunJSON = `{"id":"b-20261224-101500-0a1b2c3d","state":"done","started_at":"2026-12-24T10:15:00Z","ended_at":"2026-12-24T10:17:00Z","failure":null,"progress":{"step":16,"steps":16,"case":"","run":0,"runs":3},"suite":"v1","settings":{"temperature":0,"runs":3,"warmup_runs":1},"target":{"instance_id":"i-1","model":"demo-a/b","model_name":"Demo A/B","served_name":"demo-a-b","engine":"fake","engine_name":"Fake engine","engine_version":"0.1.0","context_length":4096,"launch_settings":{}},"machine":{"maker":"","product":"","gpu":"","driver_version":"","gpu_memory_share_bytes":0},"warmup":null,"cases":[]}`

// TestBenchCalls checks the method, the escaped path, the empty body, the
// decoded answer and the coded errors of the benchmark calls.
func TestBenchCalls(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		path     string
		status   int
		answer   string
		call     func(t *testing.T, c *client.Client) error
		wantErr  bool
		wantCode string
	}{
		{
			name: "list the benchmarks", method: http.MethodGet, path: "/api/v1/bench", status: http.StatusOK,
			answer: `{"running":null,"results":[],"keep":10}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.BenchList(testContext(t))
				return err
			},
		},
		{
			name: "start a benchmark", method: http.MethodPost, path: "/api/v1/bench", status: http.StatusAccepted,
			answer: benchRunJSON,
			call: func(t *testing.T, c *client.Client) error {
				run, err := c.StartBench(testContext(t))
				if err == nil && run.ID != "b-20261224-101500-0a1b2c3d" {
					t.Errorf("run ID = %q, want the saved one", run.ID)
				}
				return err
			},
		},
		{
			name: "read a benchmark with a slash in its ID", method: http.MethodGet, path: "/api/v1/bench/b%2F1", status: http.StatusOK,
			answer: benchRunJSON,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.BenchByID(testContext(t), "b/1")
				return err
			},
		},
		{
			name: "cancel a benchmark with a slash in its ID", method: http.MethodPost, path: "/api/v1/bench/b%2F1/cancel", status: http.StatusOK,
			answer: benchRunJSON,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.CancelBench(testContext(t), "b/1")
				return err
			},
		},
		{
			name: "start while a benchmark runs", method: http.MethodPost, path: "/api/v1/bench", status: http.StatusConflict,
			answer: `{"error":{"code":"bench_busy","message":"a benchmark runs"}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.StartBench(testContext(t))
				return err
			},
			wantErr: true, wantCode: "bench_busy",
		},
		{
			name: "cancel a benchmark that has ended", method: http.MethodPost, path: "/api/v1/bench/b-1/cancel", status: http.StatusConflict,
			answer: `{"error":{"code":"bench_not_running","message":"the run has ended"}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.CancelBench(testContext(t), "b-1")
				return err
			},
			wantErr: true, wantCode: "bench_not_running",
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
			if req.body != "" {
				t.Errorf("body = %q, want none", req.body)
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

// TestBenchCallsRefuseAnEmptyID: an empty ID sends no request.
func TestBenchCallsRefuseAnEmptyID(t *testing.T) {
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
	if _, err := c.BenchByID(ctx, ""); err == nil {
		t.Error("BenchByID with an empty ID gave no error")
	}
	if _, err := c.CancelBench(ctx, ""); err == nil {
		t.Error("CancelBench with an empty ID gave no error")
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want none", requests)
	}
}

// TestBenchListReadsANullListAsEmpty: a daemon that sends a null list gives an
// empty one, so a caller can range over it.
func TestBenchListReadsANullListAsEmpty(t *testing.T) {
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"running":null,"results":null,"keep":10}`)
	})
	c := newClient(t, stubLayout(t, s.addr))
	list, err := c.BenchList(testContext(t))
	if err != nil {
		t.Fatalf("BenchList: %v", err)
	}
	if list.Results == nil || len(list.Results) != 0 {
		t.Errorf("results = %#v, want an empty list", list.Results)
	}
	if list.Running != nil {
		t.Errorf("running = %+v, want none", list.Running)
	}
}

// TestBenchReport checks the path, the body of the runs and the answer. An
// empty list of runs is sent as an empty list, not as null.
func TestBenchReport(t *testing.T) {
	tests := []struct {
		name string
		runs []string
		body string
	}{
		{name: "one run", runs: []string{"b-1"}, body: `{"runs":["b-1"]}`},
		{name: "no runs", runs: []string{}, body: `{"runs":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got apitypes.BenchReport
			sent, err := sentBy(t, http.StatusOK,
				`{"markdown":"Example.","form_url":"https://example.invalid/form","form_complete":true}`,
				func(ctx context.Context, c *client.Client) error {
					var err error
					got, err = c.BenchReport(ctx, apitypes.BenchReportRequest{Runs: tt.runs})
					return err
				})
			if err != nil {
				t.Fatalf("BenchReport: %v", err)
			}
			wantOneRequest(t, sent, http.MethodPost, "/api/v1/bench/report", tt.body)
			if got.Markdown != "Example." || !got.FormComplete {
				t.Errorf("report = %+v", got)
			}
		})
	}
}
