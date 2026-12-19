package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"spork/internal/api/apitypes"
)

// stubEngines is the engine list of a test.
type stubEngines struct {
	out apitypes.EnginesResponse
	err error
}

var _ Engines = (*stubEngines)(nil)

func (s *stubEngines) Engines(context.Context) (apitypes.EnginesResponse, error) { return s.out, s.err }

// testEngines is an engine list with each state. Invented values.
func testEngines() apitypes.EnginesResponse {
	return apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", Formats: []string{"basalt_pack"}, State: apitypes.EngineStateWorking,
			Folder: "/engines/basalt", Program: "/engines/basalt/bin/basalt", Version: "0.8.0"},
		{ID: "llamacpp", Name: "llama.cpp", Formats: []string{"gguf"}, State: apitypes.EngineStateFailed,
			Folder: "/engines/llama", Program: "/engines/llama/llama-server", Problem: "The program did not answer."},
		{ID: "vllm", Name: "vLLM", Formats: []string{"safetensors"}, State: apitypes.EngineStateNotFound},
	}}
}

func TestEnginesRouteWithoutTheService(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withBearer(h.token), withHost(h.host)))
	info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
	if info.Detail["feature"] != "engines" {
		t.Errorf("detail = %v, want the feature engines", info.Detail)
	}
}

func TestEnginesRouteNeedsASignIn(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Services.Engines = &stubEngines{out: testEngines()} })
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withHost(h.host)))
	wantError(t, rec, http.StatusUnauthorized, "unauthorized")
}

func TestEnginesRouteTakesTheSessionOfAWorkbench(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Services.Engines = &stubEngines{out: testEngines()} })
	session := h.signIn()
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withBearer(session), withHeader("Origin", testOrigin)))
	wantStatus(t, rec, http.StatusOK)
}

func TestEnginesRouteGivesTheList(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Services.Engines = &stubEngines{out: testEngines()} })
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.EnginesResponse](t, rec); !reflect.DeepEqual(got, testEngines()) {
		t.Errorf("engines = %+v, want %+v", got, testEngines())
	}
}

func TestEnginesRouteFailure(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Services.Engines = &stubEngines{err: errors.New("boom")} })
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withBearer(h.token), withHost(h.host)))
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
}
