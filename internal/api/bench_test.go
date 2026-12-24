package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
)

// fakeBench is the Bench service of the tests.
type fakeBench struct {
	run  apitypes.BenchRun
	list apitypes.BenchListResponse
	err  error
	// id is the ID of the last Get or Cancel.
	id string
}

func (f *fakeBench) Start(context.Context) (apitypes.BenchRun, error) { return f.run, f.err }
func (f *fakeBench) List(context.Context) (apitypes.BenchListResponse, error) {
	return f.list, f.err
}
func (f *fakeBench) Get(_ context.Context, id string) (apitypes.BenchRun, error) {
	f.id = id
	return f.run, f.err
}
func (f *fakeBench) Cancel(_ context.Context, id string) (apitypes.BenchRun, error) {
	f.id = id
	return f.run, f.err
}

func benchHarness(t *testing.T, service Bench) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Bench = service })
}

// benchRun is a run in the state running, as the service returns it.
func benchRun() apitypes.BenchRun {
	return apitypes.BenchRun{
		ID:        "b-20260101-000000-0a0b0c0d",
		State:     apitypes.BenchRunning,
		StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Cases:     []apitypes.BenchCaseResult{},
		Target:    apitypes.BenchTarget{LaunchSettings: map[string]any{}},
	}
}

func TestBenchStartAnswersTheRunningRun(t *testing.T) {
	h := benchHarness(t, &fakeBench{run: benchRun()})
	rec := h.serve(request(http.MethodPost, "/api/v1/bench", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusAccepted)
	got := decode[apitypes.BenchRun](t, rec)
	if got.ID != "b-20260101-000000-0a0b0c0d" || got.State != apitypes.BenchRunning {
		t.Errorf("run = %s %q, want the running run", got.ID, got.State)
	}
}

func TestBenchListAnswersTheRunningRunAndTheResults(t *testing.T) {
	running := benchRun()
	service := &fakeBench{list: apitypes.BenchListResponse{
		Running: &running,
		Results: []apitypes.BenchSummary{{ID: "b-20251231-235959-01020304", State: apitypes.BenchDone}},
		Keep:    200,
	}}
	h := benchHarness(t, service)
	rec := h.serve(request(http.MethodGet, "/api/v1/bench", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchListResponse](t, rec)
	if got.Running == nil {
		t.Error("running = null, want the running run")
	}
	if len(got.Results) != 1 {
		t.Errorf("results = %d, want 1", len(got.Results))
	}
	if got.Keep != 200 {
		t.Errorf("keep = %d, want 200", got.Keep)
	}
}

func TestBenchGetAndCancelPassTheID(t *testing.T) {
	const id = "b-20260101-000000-0a0b0c0d"
	service := &fakeBench{run: benchRun()}
	h := benchHarness(t, service)

	rec := h.serve(request(http.MethodGet, "/api/v1/bench/"+id, withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if service.id != id {
		t.Errorf("Get got the ID %q, want %q", service.id, id)
	}

	service.id = ""
	rec = h.serve(request(http.MethodPost, "/api/v1/bench/"+id+"/cancel", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if service.id != id {
		t.Errorf("Cancel got the ID %q, want %q", service.id, id)
	}
}

func TestBenchErrorsKeepTheirCodes(t *testing.T) {
	// Each case goes through a route that the service answers with its code.
	const run = "/api/v1/bench/b-20260101-000000-0a0b0c0d"
	tests := []struct {
		name   string
		method string
		path   string
		err    error
		status int
		code   string
	}{
		{name: "busy", method: http.MethodPost, path: "/api/v1/bench", err: &bench.Error{Code: apitypes.CodeBenchBusy, Message: "example"}, status: http.StatusConflict, code: apitypes.CodeBenchBusy},
		{name: "no model", method: http.MethodPost, path: "/api/v1/bench", err: &bench.Error{Code: apitypes.CodeNoModelLoaded, Message: "example"}, status: http.StatusConflict, code: apitypes.CodeNoModelLoaded},
		{name: "not running", method: http.MethodPost, path: run + "/cancel", err: &bench.Error{Code: apitypes.CodeBenchNotRunning, Message: "example"}, status: http.StatusConflict, code: apitypes.CodeBenchNotRunning},
		{name: "not found", method: http.MethodGet, path: run, err: &bench.Error{Code: apitypes.CodeBenchNotFound, Message: "example"}, status: http.StatusNotFound, code: apitypes.CodeBenchNotFound},
		{name: "a daemon failure", method: http.MethodGet, path: "/api/v1/bench", err: errors.New("disk"), status: http.StatusInternalServerError, code: "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := benchHarness(t, &fakeBench{err: tt.err})
			rec := h.serve(request(tt.method, tt.path, withBearer(h.token), withHost(h.host)))
			wantError(t, rec, tt.status, tt.code)
		})
	}
}

func TestBenchWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/bench", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/bench", withBearer(h.token), withHost(h.host)),
		request(http.MethodGet, "/api/v1/bench/b-20260101-000000-0a0b0c0d", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/bench/b-20260101-000000-0a0b0c0d/cancel", withBearer(h.token), withHost(h.host)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != benchFeature {
			t.Errorf("%s %s: detail %v, want feature %s", req.Method, req.URL.Path, info.Detail, benchFeature)
		}
	}
}
