package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/modelname"
)

// The real fleet is the service that the routes are written for.
var _ ModelSettings = (*fleet.Manager)(nil)

// savedCall is one call of SaveSettings.
type savedCall struct {
	model   string
	options map[string]any
}

// stubModelSettings is the ModelSettings service of a test.
type stubModelSettings struct {
	mu     sync.Mutex
	saves  []savedCall
	clears []string
	out    fleet.ModelSettings
	err    error
	// The facts that the facts methods answer, and their calls.
	factsOut    fleet.ModelFacts
	factsErr    error
	factsSaves  []factsCall
	factsClears []string
	// ignores holds the calls of IgnoreProposal.
	ignores []ignoreCall
	// recipeSaves and recipeDeletes hold the calls of SaveRecipe and
	// DeleteRecipe.
	recipeSaves   []recipeCall
	recipeDeletes []recipeCall
}

// recipeCall is one call of SaveRecipe or DeleteRecipe.
type recipeCall struct {
	model   string
	name    string
	options map[string]any
}

var _ ModelSettings = (*stubModelSettings)(nil)

func (s *stubModelSettings) SaveSettings(_ context.Context, modelID string, options map[string]any) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, savedCall{model: modelID, options: options})
	return s.out, s.err
}

func (s *stubModelSettings) ClearSettings(_ context.Context, modelID string) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears = append(s.clears, modelID)
	return s.out, s.err
}

// ignoreCall is one call of IgnoreProposal.
type ignoreCall struct {
	model   string
	ignored bool
}

func (s *stubModelSettings) IgnoreProposal(_ context.Context, modelID string, ignored bool) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignores = append(s.ignores, ignoreCall{model: modelID, ignored: ignored})
	return s.out, s.err
}

// factsCall is one call of SaveFacts.
type factsCall struct {
	model string
	facts fleet.OwnerFacts
}

func (s *stubModelSettings) Facts(_ context.Context, _ string) (fleet.ModelFacts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.factsOut, s.factsErr
}

func (s *stubModelSettings) SaveFacts(_ context.Context, modelID string, facts fleet.OwnerFacts) (fleet.ModelFacts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.factsSaves = append(s.factsSaves, factsCall{model: modelID, facts: facts})
	return s.factsOut, s.factsErr
}

func (s *stubModelSettings) ClearFacts(_ context.Context, modelID string) (fleet.ModelFacts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.factsClears = append(s.factsClears, modelID)
	return s.factsOut, s.factsErr
}

// SaveRecipe records the call. Like the fleet, it refuses a name that is not
// a recipe name, before it saves anything.
func (s *stubModelSettings) SaveRecipe(_ context.Context, modelID, name string, options map[string]any) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := modelname.CheckRecipe(name); err != nil {
		return fleet.ModelSettings{}, &fleet.Error{Code: apitypes.CodeRecipeInvalid, Message: "no"}
	}
	s.recipeSaves = append(s.recipeSaves, recipeCall{model: modelID, name: name, options: options})
	return s.out, s.err
}

// DeleteRecipe records the call.
func (s *stubModelSettings) DeleteRecipe(_ context.Context, modelID, name string) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recipeDeletes = append(s.recipeDeletes, recipeCall{model: modelID, name: name})
	return s.out, s.err
}

// newModelSettingsHarness builds a server whose ModelSettings service is a
// stub that answers the settings of the demo model with one saved value.
func newModelSettingsHarness(t *testing.T) (*harness, *stubModelSettings) {
	t.Helper()
	out := fakeEngineSettings(t)
	out.Saved = engine.Options{"load-time": engine.Float(0.5)}
	out.Effective = fleet.LaunchOptions{
		Options: engine.Options{"load-time": engine.Float(0.5)},
		Sources: map[string]string{"load-time": apitypes.SettingSourceSaved},
		LeftOut: []apitypes.LaunchProblem{},
	}
	stub := &stubModelSettings{out: out}
	return newHarness(t, func(o *Options) { o.Services.ModelSettings = stub }), stub
}

const settingsPath = "/api/v1/models/demo-mirepoix-9b/settings"

func TestModelSettingsRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`)),
		request(http.MethodDelete, settingsPath, withBearer(h.token)),
	} {
		info := wantError(t, h.serve(req), http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if info.Detail["feature"] != "model_settings" {
			t.Errorf("detail = %v, want the feature model_settings", info.Detail)
		}
	}
}

func TestModelSettingsRoutesNeedASignIn(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	wantError(t, h.serve(request(http.MethodPut, settingsPath, withJSON(`{"options":{}}`))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, h.serve(request(http.MethodDelete, settingsPath)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(stub.saves) != 0 || len(stub.clears) != 0 {
		t.Errorf("the service was called without a sign-in: %v %v", stub.saves, stub.clears)
	}
}

func TestModelSettingsPutSavesTheOptions(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`)))
	wantStatus(t, rec, http.StatusOK)
	want := []savedCall{{model: "demo-mirepoix-9b", options: map[string]any{"load-time": 0.5}}}
	if !reflect.DeepEqual(stub.saves, want) {
		t.Errorf("saves = %+v, want %+v", stub.saves, want)
	}
	var got apitypes.ModelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Saved["load-time"] != 0.5 {
		t.Errorf("saved = %v, want load-time 0.5", got.Saved)
	}
	wantEffective := []apitypes.EffectiveSetting{{Key: "load-time", Value: 0.5, Source: apitypes.SettingSourceSaved}}
	if !reflect.DeepEqual(got.Effective, wantEffective) {
		t.Errorf("effective = %+v, want %+v", got.Effective, wantEffective)
	}
}

func TestModelSettingsPutKeepsTheLimitsOfAStart(t *testing.T) {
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
			h, stub := newModelSettingsHarness(t)
			rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
			wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
			if len(stub.saves) != 0 {
				t.Errorf("the service got %v, want nothing", stub.saves)
			}
		})
	}
}

func TestModelSettingsPutPassesTheErrorOfTheFleet(t *testing.T) {
	invalid := &fleet.Error{Code: apitypes.CodeOptionValueInvalid, Message: "no", Detail: map[string]any{"key": "context"}}
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"a value the engine does not take", invalid, http.StatusBadRequest, apitypes.CodeOptionValueInvalid},
		{"no model", &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "no model"}, http.StatusNotFound, apitypes.CodeModelNotFound},
		{"no engine", &fleet.Error{Code: apitypes.CodeEngineUnknown, Message: "no engine"}, http.StatusUnprocessableEntity, apitypes.CodeEngineUnknown},
		{"a failure", errors.New("disk"), http.StatusInternalServerError, apitypes.CodeInternalError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newModelSettingsHarness(t)
			stub.err = tt.err
			rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(`{"options":{"context":1}}`)))
			info := wantError(t, rec, tt.status, tt.code)
			if tt.code == apitypes.CodeOptionValueInvalid && info.Detail["key"] != "context" {
				t.Errorf("detail = %v, want the key", info.Detail)
			}
		})
	}
}

func TestModelSettingsDeleteClearsThem(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	rec := h.serve(request(http.MethodDelete, settingsPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !reflect.DeepEqual(stub.clears, []string{"demo-mirepoix-9b"}) {
		t.Errorf("clears = %v, want the one model", stub.clears)
	}
}

const proposalPath = settingsPath + "/proposal"

const recipePath = "/api/v1/models/demo-mirepoix-9b/recipes/long"

func TestModelRecipePutSavesTheRecipe(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	rec := h.serve(request(http.MethodPut, recipePath, withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`)))
	wantStatus(t, rec, http.StatusOK)
	want := []recipeCall{{model: "demo-mirepoix-9b", name: "long", options: map[string]any{"load-time": 0.5}}}
	if !reflect.DeepEqual(stub.recipeSaves, want) {
		t.Errorf("saves = %+v, want %+v", stub.recipeSaves, want)
	}
	if got := decode[apitypes.ModelSettingsResponse](t, rec); got.Model != "demo-mirepoix-9b" {
		t.Errorf("model = %q, want the settings of the model", got.Model)
	}
}

func TestModelSettingsAnswerListsTheRecipes(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	stub.out.Recipes = []fleet.SavedRecipe{{Name: "long", Options: engine.Options{"load-time": engine.Float(0.5)}}}
	got := decode[apitypes.ModelSettingsResponse](t, h.serve(request(http.MethodPut, recipePath, withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`))))
	want := []apitypes.LaunchRecipe{{Name: "long", Options: map[string]any{"load-time": 0.5}}}
	if !reflect.DeepEqual(got.Recipes, want) {
		t.Errorf("recipes = %+v, want %+v", got.Recipes, want)
	}
}

func TestModelRecipePutRefusesAnEscapedSlashInTheName(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/models/demo-mirepoix-9b/recipes/a%2Fb", withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`)))
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeRecipeInvalid)
	if len(stub.recipeSaves) != 0 {
		t.Errorf("the service saved %+v, want nothing", stub.recipeSaves)
	}
}

func TestModelRecipeDeleteDeletesTheRecipe(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	rec := h.serve(request(http.MethodDelete, recipePath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	want := []recipeCall{{model: "demo-mirepoix-9b", name: "long"}}
	if !reflect.DeepEqual(stub.recipeDeletes, want) {
		t.Errorf("deletes = %+v, want %+v", stub.recipeDeletes, want)
	}
}

func TestModelRecipeRoutesWithoutTheServiceOrASignIn(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodPut, recipePath, withBearer(h.token), withJSON(`{"options":{"load-time":0.5}}`)),
		request(http.MethodDelete, recipePath, withBearer(h.token)),
	} {
		info := wantError(t, h.serve(req), http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if info.Detail["feature"] != "model_settings" {
			t.Errorf("detail = %v, want the feature model_settings", info.Detail)
		}
	}

	signedOut, stub := newModelSettingsHarness(t)
	wantError(t, signedOut.serve(request(http.MethodPut, recipePath, withJSON(`{"options":{"load-time":0.5}}`))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, signedOut.serve(request(http.MethodDelete, recipePath)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(stub.recipeSaves) != 0 || len(stub.recipeDeletes) != 0 {
		t.Errorf("the service was called without a sign-in: %+v %+v", stub.recipeSaves, stub.recipeDeletes)
	}
}

func TestModelRecipeRoutesPassTheErrorOfTheFleet(t *testing.T) {
	tests := []struct {
		name   string
		method string
		body   string
		err    error
		status int
		code   string
	}{
		{"a recipe with no settings", http.MethodPut, `{"options":{}}`, &fleet.Error{Code: apitypes.CodeRecipeInvalid, Message: "no"}, http.StatusBadRequest, apitypes.CodeRecipeInvalid},
		{"a value the engine does not take", http.MethodPut, `{"options":{"load-time":0.5}}`, &fleet.Error{Code: apitypes.CodeOptionValueInvalid, Message: "no"}, http.StatusBadRequest, apitypes.CodeOptionValueInvalid},
		{"no model", http.MethodPut, `{"options":{"load-time":0.5}}`, &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "no"}, http.StatusNotFound, apitypes.CodeModelNotFound},
		{"no such recipe on a delete", http.MethodDelete, "", &fleet.Error{Code: apitypes.CodeRecipeNotFound, Message: "no"}, http.StatusNotFound, apitypes.CodeRecipeNotFound},
		{"a failure", http.MethodPut, `{"options":{"load-time":0.5}}`, errors.New("disk"), http.StatusInternalServerError, apitypes.CodeInternalError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newModelSettingsHarness(t)
			stub.err = tt.err
			var req *http.Request
			if tt.body == "" {
				req = request(tt.method, recipePath, withBearer(h.token))
			} else {
				req = request(tt.method, recipePath, withBearer(h.token), withJSON(tt.body))
			}
			wantError(t, h.serve(req), tt.status, tt.code)
		})
	}
}

func TestModelProposalPutRecordsTheChoice(t *testing.T) {
	for _, ignored := range []bool{true, false} {
		h, stub := newModelSettingsHarness(t)
		body := `{"ignored":` + strconv.FormatBool(ignored) + `}`
		rec := h.serve(request(http.MethodPut, proposalPath, withBearer(h.token), withJSON(body)))
		wantStatus(t, rec, http.StatusOK)
		if want := []ignoreCall{{model: "demo-mirepoix-9b", ignored: ignored}}; !reflect.DeepEqual(stub.ignores, want) {
			t.Errorf("calls = %+v, want %+v", stub.ignores, want)
		}
		if got := decode[apitypes.ModelSettingsResponse](t, rec); got.Model != "demo-mirepoix-9b" {
			t.Errorf("model = %q, want the settings of the model", got.Model)
		}
	}
}

func TestModelProposalPutWithoutTheServiceOrASignIn(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodPut, proposalPath, withBearer(h.token), withJSON(`{"ignored":true}`)))
	info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if info.Detail["feature"] != "model_settings" {
		t.Errorf("detail = %v, want the feature model_settings", info.Detail)
	}

	signedOut, stub := newModelSettingsHarness(t)
	wantError(t, signedOut.serve(request(http.MethodPut, proposalPath, withJSON(`{"ignored":true}`))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(stub.ignores) != 0 {
		t.Errorf("the service was called without a sign-in: %+v", stub.ignores)
	}
}

func TestModelProposalPutPassesTheErrorOfTheFleet(t *testing.T) {
	h, stub := newModelSettingsHarness(t)
	stub.err = &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "no model"}
	rec := h.serve(request(http.MethodPut, proposalPath, withBearer(h.token), withJSON(`{"ignored":true}`)))
	wantError(t, rec, http.StatusNotFound, apitypes.CodeModelNotFound)
}
