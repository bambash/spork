package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

// The real fleet is the service that the fit routes are written for.
var _ Fit = (*fleet.Manager)(nil)

const fitListPath = "/api/v1/models/fit"

const fitModelPath = "/api/v1/models/demo-mirepoix-9b/fit"

// stubFit is the Fit service of a test. It records the options of each call.
type stubFit struct {
	mu        sync.Mutex
	list      apitypes.FitListResponse
	listErr   error
	answer    apitypes.FitAnswer
	answerErr error
	// calls holds the model ID and the options of each Fit call. A nil map
	// means no options.
	calls []fitCall
	// listCalls counts the calls of FitList.
	listCalls int
	// catalogList is the answer of FitCatalog, and catalogCalls holds the
	// variants that each call received.
	catalogList  apitypes.FitListResponse
	catalogErr   error
	catalogCalls [][]apitypes.CatalogVariant
	// catalogModel is the answer of FitCatalogModel, and catalogModelCalls
	// holds the variant of each call.
	catalogModel      apitypes.FitAnswer
	catalogModelErr   error
	catalogModelCalls []apitypes.CatalogVariant
}

// fitCall is one call of Fit.
type fitCall struct {
	model   string
	options map[string]any
}

var _ Fit = (*stubFit)(nil)

func (s *stubFit) FitList(context.Context) (apitypes.FitListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listCalls++
	return s.list, s.listErr
}

func (s *stubFit) FitCatalog(_ context.Context, variants []apitypes.CatalogVariant) (apitypes.FitListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalogCalls = append(s.catalogCalls, variants)
	return s.catalogList, s.catalogErr
}

func (s *stubFit) FitCatalogModel(_ context.Context, variant apitypes.CatalogVariant) (apitypes.FitAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalogModelCalls = append(s.catalogModelCalls, variant)
	return s.catalogModel, s.catalogModelErr
}

func (s *stubFit) Fit(_ context.Context, modelID string, options map[string]any) (apitypes.FitAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, fitCall{model: modelID, options: options})
	return s.answer, s.answerErr
}

// newFitHarness returns a harness whose fit service is a stub.
func newFitHarness(t *testing.T) (*harness, *stubFit) {
	t.Helper()
	h := newHarness(t)
	stub := &stubFit{}
	h.srv.services.Fit = stub
	return h, stub
}

func TestFitRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, fitListPath, withBearer(h.token)),
		request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(`{"options":{}}`)),
	} {
		info := wantError(t, h.serve(req), http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if info.Detail["feature"] != "fit" {
			t.Errorf("detail = %v, want the feature fit", info.Detail)
		}
	}
}

func TestFitRoutesNeedASignIn(t *testing.T) {
	h, stub := newFitHarness(t)
	wantError(t, h.serve(request(http.MethodGet, fitListPath)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, h.serve(request(http.MethodPost, fitModelPath, withJSON(`{"options":{}}`))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if stub.listCalls != 0 || len(stub.calls) != 0 {
		t.Errorf("the service was called without a sign-in: list %d, fit %v", stub.listCalls, stub.calls)
	}
}

// TestFitListRoute checks that every entry holds exactly one of the label and
// the reason, and that the lists are never null.
func TestFitListRoute(t *testing.T) {
	h, stub := newFitHarness(t)
	label := apitypes.FitLabelFits
	reason := apitypes.FitUnavailableNoIdleReading
	basis := apitypes.FitBasisBeforeLoad
	stub.list = apitypes.FitListResponse{
		Models: []apitypes.FitListEntry{
			{Model: "demo-mirepoix-9b", Label: &label},
			{Model: "demo-tarragon-4b", Unavailable: &reason},
		},
		Basis: &basis,
	}
	rec := h.serve(request(http.MethodGet, fitListPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.FitListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Models) != 2 || got.Models[0].Model != "demo-mirepoix-9b" {
		t.Fatalf("models = %+v", got.Models)
	}
	for _, e := range got.Models {
		if (e.Label == nil) == (e.Unavailable == nil) {
			t.Errorf("%s holds both or neither of label and unavailable: %+v", e.Model, e)
		}
	}
	if got.Basis == nil || *got.Basis != apitypes.FitBasisBeforeLoad {
		t.Errorf("basis = %v, want before_load", got.Basis)
	}
}

// TestFitListNeverNull checks that an empty list is an empty array on the wire.
func TestFitListNeverNull(t *testing.T) {
	h, _ := newFitHarness(t)
	rec := h.serve(request(http.MethodGet, fitListPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"models":[]`) {
		t.Errorf("body = %s, want an empty models array", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"basis":null`) {
		t.Errorf("body = %s, want a null basis", rec.Body.String())
	}
}

// TestFitModelRoute checks the answer and the options that reach the service.
func TestFitModelRoute(t *testing.T) {
	h, stub := newFitHarness(t)
	label := apitypes.FitLabelTight
	basis := apitypes.FitBasisCurrent
	limit := apitypes.FitLimitGPUMemory
	step := apitypes.FitNextStepSmallerModel
	stub.answer = apitypes.FitAnswer{
		Model:  "demo-mirepoix-9b",
		Engine: "basalt",
		Basis:  &basis,
		Verdict: &apitypes.FitVerdict{
			Label:          label,
			Limits:         []apitypes.FitLimit{},
			Reasons:        []apitypes.FitReason{},
			LargestContext: []apitypes.FitContext{},
		},
		Shown: &apitypes.FitShown{Limit: &limit, NextStep: &step},
	}
	rec := h.serve(request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(`{"options":{"max-context":4096}}`)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.FitAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Verdict == nil || got.Verdict.Label != apitypes.FitLabelTight || got.Shown == nil {
		t.Errorf("answer = %+v, want a verdict and what the page shows", got)
	}
	if len(stub.calls) != 1 || stub.calls[0].model != "demo-mirepoix-9b" {
		t.Fatalf("calls = %+v", stub.calls)
	}
	if stub.calls[0].options["max-context"] != float64(4096) {
		t.Errorf("options = %v, want max-context 4096", stub.calls[0].options)
	}
}

// TestFitModelRouteNullOrEmptyOptions checks that a body with null or empty
// options, or no body, reaches the service with no options, which means the
// settings of a start with no settings.
func TestFitModelRouteNullOrEmptyOptions(t *testing.T) {
	for name, body := range map[string]string{"null": `{"options":null}`, "empty": `{"options":{}}`, "no body": ""} {
		t.Run(name, func(t *testing.T) {
			h, stub := newFitHarness(t)
			var req *http.Request
			if body == "" {
				req = request(http.MethodPost, fitModelPath, withBearer(h.token))
			} else {
				req = request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(body))
			}
			wantStatus(t, h.serve(req), http.StatusOK)
			if len(stub.calls) != 1 || len(stub.calls[0].options) != 0 {
				t.Errorf("calls = %+v, want one call with no options", stub.calls)
			}
		})
	}
}

// TestFitModelRouteLimits checks that the limits of a start apply, and that
// the service is not called when they fail.
func TestFitModelRouteLimits(t *testing.T) {
	var many strings.Builder
	many.WriteString(`{"options":{`)
	for i := range apitypes.StartOptionsMax + 1 {
		if i > 0 {
			many.WriteString(",")
		}
		many.WriteString(`"key-` + strconv.Itoa(i) + `":1`)
	}
	many.WriteString(`}}`)
	long := `{"options":{"chat-template":"` + strings.Repeat("x", apitypes.StartOptionTextMaxBytes+1) + `"}}`
	for name, body := range map[string]string{"too many": many.String(), "a long text": long} {
		t.Run(name, func(t *testing.T) {
			h, stub := newFitHarness(t)
			rec := h.serve(request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(body)))
			wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
			if len(stub.calls) != 0 {
				t.Errorf("the service was called for a body over the limits: %+v", stub.calls)
			}
		})
	}
}

// TestFitModelRouteErrors checks the codes of the fleet: an unknown model is
// not found, and a value that does not fit its setting names its key.
func TestFitModelRouteErrors(t *testing.T) {
	t.Run("unknown model", func(t *testing.T) {
		h, stub := newFitHarness(t)
		stub.answerErr = &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "There is no model with that ID."}
		wantError(t, h.serve(request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(`{}`))),
			http.StatusNotFound, apitypes.CodeModelNotFound)
	})
	t.Run("value that does not fit", func(t *testing.T) {
		h, stub := newFitHarness(t)
		stub.answerErr = &fleet.Error{
			Code:    apitypes.CodeOptionValueInvalid,
			Message: "Spork cannot check these launch settings.",
			Detail:  map[string]any{"key": "max-context"},
		}
		info := wantError(t, h.serve(request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(`{"options":{"max-context":"x"}}`))),
			http.StatusBadRequest, apitypes.CodeOptionValueInvalid)
		if info.Detail["key"] != "max-context" {
			t.Errorf("detail = %v, want the key max-context", info.Detail)
		}
	})
	t.Run("failed read", func(t *testing.T) {
		h, stub := newFitHarness(t)
		stub.answerErr = context.DeadlineExceeded
		rec := h.serve(request(http.MethodPost, fitModelPath, withBearer(h.token), withJSON(`{}`)))
		wantStatus(t, rec, http.StatusInternalServerError)
		if !strings.Contains(rec.Body.String(), "Spork could not check the fit of the model.") {
			t.Errorf("body = %s, want the failure message", rec.Body.String())
		}
	})
}
