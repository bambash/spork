package api

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

const factsPath = "/api/v1/models/demo-mirepoix-9b/facts"

// newModelFactsHarness builds a server whose ModelSettings service is a stub
// that answers the facts of the demo model: a saved context, the default
// reply, and reasoning that the owner set.
func newModelFactsHarness(t *testing.T) (*harness, *stubModelSettings) {
	t.Helper()
	yes := true
	stub := &stubModelSettings{out: fakeEngineSettings(t), factsOut: fleet.ModelFacts{
		Model: "demo-mirepoix-9b", ContextLength: 32768, ContextSource: apitypes.ContextSourceSaved,
		MaxOutputTokens: 8192, MaxOutputSource: apitypes.FactSourceDefault, MaxOutputDefault: 8192,
		VisionSource: apitypes.FactSourceDetected, Reasoning: &yes, ReasoningSource: apitypes.FactSourceOwner,
		ReasoningLevels: []string{"low", "high"},
		Owner:           fleet.OwnerFacts{Reasoning: &yes, ReasoningLevels: []string{"low", "high"}},
	}}
	return newHarness(t, func(o *Options) { o.Services.ModelSettings = stub }), stub
}

func TestModelFactsGetAnswersTheFacts(t *testing.T) {
	h, _ := newModelFactsHarness(t)
	rec := h.serve(request(http.MethodGet, factsPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.ModelFacts](t, rec)
	if got.ContextLength != 32768 || got.ContextSource != apitypes.ContextSourceSaved || got.MaxOutputTokens != 8192 ||
		got.Reasoning == nil || !*got.Reasoning || !reflect.DeepEqual(got.ReasoningLevels, []string{"low", "high"}) {
		t.Errorf("facts = %+v", got)
	}
	body := rec.Body.String()
	for _, part := range []string{`"owner":{"max_output_tokens":null,"vision":null,"reasoning":true,"reasoning_levels":["low","high"]}`} {
		if !strings.Contains(body, part) {
			t.Errorf("body = %s, want it to hold %s", body, part)
		}
	}
}

func TestModelFactsPutPassesTheBody(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	rec := h.serve(request(http.MethodPut, factsPath, withBearer(h.token),
		withJSON(`{"max_output_tokens":2048,"vision":true,"reasoning":null,"reasoning_levels":["high"]}`)))
	wantStatus(t, rec, http.StatusOK)
	if len(stub.factsSaves) != 1 {
		t.Fatalf("saves = %+v, want one", stub.factsSaves)
	}
	got := stub.factsSaves[0]
	if got.model != "demo-mirepoix-9b" || got.facts.MaxOutputTokens == nil || *got.facts.MaxOutputTokens != 2048 ||
		got.facts.Vision == nil || !*got.facts.Vision || got.facts.Reasoning != nil ||
		!reflect.DeepEqual(got.facts.ReasoningLevels, []string{"high"}) {
		t.Errorf("save = %+v", got)
	}
	if len(stub.saves) != 0 || len(stub.clears) != 0 {
		t.Errorf("the launch settings were touched: saves %v, clears %v", stub.saves, stub.clears)
	}
}

func TestModelFactsPutRefusesAnUnknownField(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	rec := h.serve(request(http.MethodPut, factsPath, withBearer(h.token), withJSON(`{"max_tokens":2048}`)))
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	if len(stub.factsSaves) != 0 {
		t.Errorf("the service got %v, want nothing", stub.factsSaves)
	}
}

// TestModelFactsPutPassesFactInvalid holds fact_invalid to the PUT route, the
// only route of the facts that the service answers it on.
func TestModelFactsPutPassesFactInvalid(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	stub.factsErr = &fleet.Error{Code: apitypes.CodeFactInvalid, Message: "no", Detail: map[string]any{"field": apitypes.FactFieldMaxOutputTokens}}
	req := request(http.MethodPut, factsPath, withBearer(h.token), withJSON(`{"max_output_tokens":0,"vision":null,"reasoning":null,"reasoning_levels":[]}`))
	info := wantError(t, h.serve(req), http.StatusBadRequest, apitypes.CodeFactInvalid)
	if info.Detail["field"] != apitypes.FactFieldMaxOutputTokens {
		t.Errorf("detail = %v, want the field", info.Detail)
	}
}

func TestModelFactsPassTheErrorOfTheFleet(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"no model", &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "no model"}, http.StatusNotFound, apitypes.CodeModelNotFound},
		{"a failure", errors.New("disk"), http.StatusInternalServerError, apitypes.CodeInternalError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newModelFactsHarness(t)
			stub.factsErr = tt.err
			for _, req := range []*http.Request{
				request(http.MethodGet, factsPath, withBearer(h.token)),
				request(http.MethodPut, factsPath, withBearer(h.token), withJSON(`{"max_output_tokens":0,"vision":null,"reasoning":null,"reasoning_levels":[]}`)),
				request(http.MethodDelete, factsPath, withBearer(h.token)),
			} {
				info := wantError(t, h.serve(req), tt.status, tt.code)
				if tt.code == apitypes.CodeFactInvalid && info.Detail["field"] != apitypes.FactFieldMaxOutputTokens {
					t.Errorf("detail = %v, want the field", info.Detail)
				}
			}
		})
	}
}

func TestModelFactsDeleteClearsThem(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	rec := h.serve(request(http.MethodDelete, factsPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !reflect.DeepEqual(stub.factsClears, []string{"demo-mirepoix-9b"}) {
		t.Errorf("clears = %v, want the one model", stub.factsClears)
	}
	if len(stub.clears) != 0 {
		t.Errorf("the launch settings were cleared: %v", stub.clears)
	}
}

func TestModelFactsRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, factsPath, withBearer(h.token)),
		request(http.MethodPut, factsPath, withBearer(h.token), withJSON(`{"max_output_tokens":null,"vision":null,"reasoning":null,"reasoning_levels":[]}`)),
		request(http.MethodDelete, factsPath, withBearer(h.token)),
	} {
		info := wantError(t, h.serve(req), http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if info.Detail["feature"] != "model_settings" {
			t.Errorf("detail = %v, want the feature model_settings", info.Detail)
		}
	}
}

func TestModelFactsRoutesNeedASignIn(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	wantError(t, h.serve(request(http.MethodGet, factsPath)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, h.serve(request(http.MethodPut, factsPath, withJSON(`{}`))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, h.serve(request(http.MethodDelete, factsPath)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(stub.factsSaves) != 0 || len(stub.factsClears) != 0 {
		t.Errorf("the service was called without a sign-in")
	}
}

func TestModelFactsCarryTheShortName(t *testing.T) {
	h, stub := newModelFactsHarness(t)
	stub.factsOut.RequestName = "coder"
	stub.factsOut.Owner.Alias = "coder"

	rec := h.serve(request(http.MethodPut, factsPath, withBearer(h.token),
		withJSON(`{"alias":"coder","max_output_tokens":null,"vision":null,"reasoning":null,"reasoning_levels":[]}`)))
	wantStatus(t, rec, http.StatusOK)
	if len(stub.factsSaves) != 1 || stub.factsSaves[0].facts.Alias != "coder" {
		t.Fatalf("saves = %+v, want the alias coder", stub.factsSaves)
	}
	body := rec.Body.String()
	for _, part := range []string{`"request_name":"coder"`, `"owner":{"alias":"coder"`} {
		if !strings.Contains(body, part) {
			t.Errorf("body = %s, want it to hold %s", body, part)
		}
	}

	rec = h.serve(request(http.MethodGet, factsPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.ModelFacts](t, rec); got.RequestName != "coder" || got.Owner.Alias != "coder" {
		t.Errorf("GET: request name %q, owner alias %q; want coder", got.RequestName, got.Owner.Alias)
	}
}
