package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/integrations"
)

// fakeIntegrations is the integrations service of the tests. It records the
// arguments of the last call and answers with fixed values or err.
type fakeIntegrations struct {
	list   apitypes.IntegrationList
	err    error
	id     string
	token  string
	called []string
}

func (f *fakeIntegrations) List(context.Context) (apitypes.IntegrationList, error) {
	f.called = append(f.called, "list")
	return f.list, f.err
}

func (f *fakeIntegrations) Preview(_ context.Context, id string) (apitypes.IntegrationPreview, error) {
	f.called, f.id = append(f.called, "preview"), id
	return apitypes.IntegrationPreview{Integration: apitypes.Integration{ID: id}, Notes: []string{}, Token: "example-token"}, f.err
}

func (f *fakeIntegrations) Apply(_ context.Context, id, token string) (apitypes.IntegrationResult, error) {
	f.called, f.id, f.token = append(f.called, "apply"), id, token
	return apitypes.IntegrationResult{Integration: apitypes.Integration{ID: id}}, f.err
}

func (f *fakeIntegrations) Undo(_ context.Context, id string) (apitypes.IntegrationResult, error) {
	f.called, f.id = append(f.called, "undo"), id
	return apitypes.IntegrationResult{Integration: apitypes.Integration{ID: id}}, f.err
}

func (f *fakeIntegrations) Test(_ context.Context, id string) (apitypes.IntegrationTestResult, error) {
	f.called, f.id = append(f.called, "test"), id
	return apitypes.IntegrationTestResult{OK: true, Model: "example-model-7b", Status: http.StatusOK}, f.err
}

func integrationsHarness(t *testing.T, service Integrations) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Integrations = service })
}

func TestIntegrationsWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, build := range []func(...func(*http.Request)) *http.Request{
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodGet, "/api/v1/integrations", c...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/integrations/claude-code/preview", c...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/integrations/claude-code/apply", append(c, withJSON(`{"token":"x"}`))...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/integrations/claude-code/undo", c...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/integrations/claude-code/test", c...)
		},
	} {
		rec := h.serve(build(withBearer(h.token)))
		got := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if got.Detail["feature"] != "integrations" {
			t.Errorf("detail = %v, want the feature integrations", got.Detail)
		}
	}
}

func TestIntegrationsListAnswers(t *testing.T) {
	fake := &fakeIntegrations{list: apitypes.IntegrationList{GatewayURL: "http://127.0.0.1:7775", ReadOnly: true}}
	h := integrationsHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/integrations", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.IntegrationList](t, rec)
	if got.GatewayURL != "http://127.0.0.1:7775" || !got.ReadOnly {
		t.Errorf("list = %+v, want the fake list", got)
	}
	if got.Integrations == nil {
		t.Error("the integrations are null, want an empty list")
	}
}

func TestIntegrationApplyPassesTheToken(t *testing.T) {
	fake := &fakeIntegrations{}
	h := integrationsHarness(t, fake)
	rec := h.serve(request(http.MethodPost, "/api/v1/integrations/claude-code/apply",
		withBearer(h.token), withJSON(`{"token":"example-token"}`)))
	wantStatus(t, rec, http.StatusOK)
	if fake.id != "claude-code" || fake.token != "example-token" {
		t.Errorf("apply got id %q, token %q", fake.id, fake.token)
	}
	if got := decode[apitypes.IntegrationResult](t, rec); got.Notes == nil {
		t.Error("the notes are null, want an empty list")
	}
}

func TestIntegrationTestAnswers(t *testing.T) {
	fake := &fakeIntegrations{}
	h := integrationsHarness(t, fake)
	rec := h.serve(request(http.MethodPost, "/api/v1/integrations/claude-code/test", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.IntegrationTestResult](t, rec); !got.OK || got.Model != "example-model-7b" {
		t.Errorf("test = %+v, want the fake answer", got)
	}
}

func TestIntegrationErrorsKeepTheirCodes(t *testing.T) {
	// Each code goes through a route that the service answers with it.
	const tool = "/api/v1/integrations/claude-code/"
	tests := []struct {
		code   string
		status int
		route  string
	}{
		{apitypes.CodeIntegrationNotFound, http.StatusNotFound, "apply"},
		{apitypes.CodeIntegrationTokenInvalid, http.StatusBadRequest, "apply"},
		{apitypes.CodeIntegrationNotApplied, http.StatusConflict, "undo"},
		{apitypes.CodeIntegrationFileChanged, http.StatusConflict, "undo"},
		{apitypes.CodeIntegrationApplied, http.StatusConflict, "preview"},
		{apitypes.CodeIntegrationCannotApply, http.StatusConflict, "apply"},
		{apitypes.CodeIntegrationNoModel, http.StatusConflict, "apply"},
		{apitypes.CodeIntegrationReadOnly, http.StatusConflict, "apply"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			fake := &fakeIntegrations{err: &integrations.Error{Code: tt.code, Message: "Example message."}}
			h := integrationsHarness(t, fake)
			var rec *httptest.ResponseRecorder
			if tt.route == "apply" {
				rec = h.serve(request(http.MethodPost, tool+"apply", withBearer(h.token), withJSON(`{"token":"x"}`)))
			} else {
				rec = h.serve(request(http.MethodPost, tool+tt.route, withBearer(h.token)))
			}
			wantError(t, rec, tt.status, tt.code)
		})
	}

	fake := &fakeIntegrations{err: errors.New("Example failure")}
	h := integrationsHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/integrations", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if body := rec.Body.String(); strings.Contains(body, "Example failure") {
		t.Errorf("the body %q holds the cause of the failure", body)
	}
}

// TestANetworkSessionCannotChangeACodingAgent: the setup of a coding agent
// writes the settings file of another program, so only this machine changes
// it. A network session may list the integrations.
func TestANetworkSessionCannotChangeACodingAgent(t *testing.T) {
	m := newNetworkMachine()
	fake := &fakeIntegrations{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.Integrations = fake })
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	routes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/integrations/claude-code/preview", ""},
		{http.MethodPost, "/api/v1/integrations/claude-code/apply", `{"token":"example-token"}`},
		{http.MethodPost, "/api/v1/integrations/claude-code/undo", ""},
		{http.MethodPost, "/api/v1/integrations/claude-code/test", ""},
	}
	for _, tt := range routes {
		rec := h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(network), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if len(fake.called) != 0 {
		t.Errorf("the service got %v, want no call", fake.called)
	}
	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/integrations", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)

	for _, tt := range routes {
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(h.token), withHost(h.host))))
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(local), withRemote("127.0.0.1:4000"))))
	}
}
