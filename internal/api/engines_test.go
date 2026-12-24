package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/enginemgr"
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
			Folder: "/engines/basalt", Program: "/engines/basalt/bin/basalt", Version: "0.8.0",
			Installations: []apitypes.EngineInstallation{}},
		{ID: "llamacpp", Name: "llama.cpp", Formats: []string{"gguf"}, State: apitypes.EngineStateFailed,
			Folder: "/engines/llama", Program: "/engines/llama/llama-server", Problem: "The program did not answer.",
			Installations: []apitypes.EngineInstallation{}},
		{ID: "vllm", Name: "vLLM", Formats: []string{"safetensors"}, State: apitypes.EngineStateNotFound,
			Installations: []apitypes.EngineInstallation{}},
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

// stubEngineCopies is the engine copy service of a test. It records each
// call as "<action> <engine> <id>".
type stubEngineCopies struct {
	calls []string
	check apitypes.EngineInstallation
	err   error
}

var _ EngineCopies = (*stubEngineCopies)(nil)

func (s *stubEngineCopies) SetDefault(_ context.Context, engineID, id string) error {
	s.calls = append(s.calls, "default "+engineID+" "+id)
	return s.err
}

func (s *stubEngineCopies) Check(_ context.Context, engineID, id string) (apitypes.EngineInstallation, error) {
	s.calls = append(s.calls, "check "+engineID+" "+id)
	return s.check, s.err
}

func (s *stubEngineCopies) Remove(_ context.Context, engineID, id string) error {
	s.calls = append(s.calls, "remove "+engineID+" "+id)
	return s.err
}

// testCopyID is an invented ID of an engine copy.
const testCopyID = "c-0a0b0c0d0e0f1011"

// copyRequests are a request of each route of the engine copies.
func copyRequests(h *harness) []*http.Request {
	return []*http.Request{
		request(http.MethodPost, "/api/v1/engines/basalt/default", withBearer(h.token), withHost(h.host), withJSON(`{"id":"`+testCopyID+`"}`)),
		request(http.MethodPost, "/api/v1/engines/basalt/installations/"+testCopyID+"/check", withBearer(h.token), withHost(h.host)),
		request(http.MethodDelete, "/api/v1/engines/basalt/installations/"+testCopyID, withBearer(h.token), withHost(h.host)),
	}
}

func TestEngineCopyRoutesWithoutTheServiceAreNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, req := range copyRequests(h) {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "engine_copies" {
			t.Errorf("%s detail = %v, want the feature engine_copies", req.URL.Path, info.Detail)
		}
	}
}

func TestEngineCopyRoutesPassTheEngineAndTheID(t *testing.T) {
	stub := &stubEngineCopies{check: apitypes.EngineInstallation{ID: testCopyID, Folder: "/engines/basalt",
		Version: "0.8.0", Adopted: true, Health: apitypes.EngineHealthOK}}
	h := newHarness(t, func(o *Options) { o.Services.EngineCopies = stub })
	reqs := copyRequests(h)

	wantStatus(t, h.serve(reqs[0]), http.StatusNoContent)
	rec := h.serve(reqs[1])
	wantStatus(t, rec, http.StatusOK)
	if body := rec.Body.String(); !strings.Contains(body, `"problems":[]`) || !strings.Contains(body, `"id":"`+testCopyID+`"`) {
		t.Errorf("check body = %s; want the copy with an empty problem list", body)
	}
	wantStatus(t, h.serve(reqs[2]), http.StatusNoContent)

	want := []string{"default basalt " + testCopyID, "check basalt " + testCopyID, "remove basalt " + testCopyID}
	if !reflect.DeepEqual(stub.calls, want) {
		t.Errorf("calls = %q, want %q", stub.calls, want)
	}
}

func TestEngineCopyRefusalsKeepTheirCodes(t *testing.T) {
	tests := []struct {
		name   string
		route  int // the index of the request in copyRequests
		err    error
		status int
		code   string
	}{
		{"not found", 2, &enginemgr.Error{Code: apitypes.CodeEngineCopyNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineCopyNotFound},
		{"broken", 0, &enginemgr.Error{Code: apitypes.CodeEngineCopyBroken, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineCopyBroken},
		{"in use", 2, &enginemgr.Error{Code: apitypes.CodeEngineCopyInUse, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineCopyInUse},
		{"default", 2, &enginemgr.Error{Code: apitypes.CodeEngineCopyDefault, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineCopyDefault},
		{"install running", 2, &enginemgr.Error{Code: apitypes.CodeEngineInstallRunning, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineInstallRunning},
		{"failure", 2, errors.New("example failure"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.Services.EngineCopies = &stubEngineCopies{err: tt.err} })
			rec := h.serve(copyRequests(h)[tt.route])
			info := wantError(t, rec, tt.status, tt.code)
			if tt.status != http.StatusInternalServerError && info.Message != "Example refusal." {
				t.Errorf("message = %q, want the message of the service", info.Message)
			}
		})
	}
}

func TestEnginesRouteGivesListsThatAreNeverNull(t *testing.T) {
	out := apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", Formats: []string{}, State: apitypes.EngineStateNotFound,
			Installations: []apitypes.EngineInstallation{{ID: testCopyID}}},
		{ID: "vllm", Name: "vLLM", Formats: []string{}, State: apitypes.EngineStateNotFound},
	}}
	h := newHarness(t, func(o *Options) { o.Services.Engines = &stubEngines{out: out} })
	rec := h.serve(request(http.MethodGet, "/api/v1/engines", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, `"installations":[]`) || !strings.Contains(body, `"problems":[]`) {
		t.Errorf("body = %s; want empty lists, not null", body)
	}
}

// TestANetworkSessionCannotRemoveAnEngineCopy: a removal may delete the folder
// of a copy, so only this machine removes one, whether Spork installed the copy
// or the owner registered it. A network session may read the engine list.
func TestANetworkSessionCannotRemoveAnEngineCopy(t *testing.T) {
	m := newNetworkMachine()
	copies := &stubEngineCopies{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) {
		o.Services.EngineCopies = copies
		o.Services.Engines = &stubEngines{out: testEngines()}
	})
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	routes := []struct{ method, path, body string }{
		{http.MethodDelete, "/api/v1/engines/basalt/installations/" + testCopyID, ""},
	}
	for _, tt := range routes {
		rec := h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(network), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if len(copies.calls) != 0 {
		t.Errorf("the service got %v, want no call", copies.calls)
	}
	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/engines", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)

	for _, tt := range routes {
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(h.token), withHost(h.host))))
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(local), withRemote("127.0.0.1:4000"))))
	}
	if want := []string{"remove basalt " + testCopyID, "remove basalt " + testCopyID}; !reflect.DeepEqual(copies.calls, want) {
		t.Errorf("remove calls = %q, want %q", copies.calls, want)
	}
}
