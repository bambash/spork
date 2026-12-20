package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/recipe"
)

// fakeEngineSettings returns the settings of the demo model with the copy of
// the fake engine that the tests of the daemon use.
func fakeEngineSettings(t *testing.T) fleet.ModelSettings {
	t.Helper()
	adapter := fake.New(fake.AdapterOptions{})
	installation := adapter.BuiltIn()
	capabilities, err := adapter.Capabilities(context.Background(), installation)
	if err != nil {
		t.Fatalf("read the capabilities of the fake engine: %v", err)
	}
	return fleet.ModelSettings{
		Model:         "demo-mirepoix-9b",
		Engine:        engine.Fake,
		EngineName:    adapter.Name(),
		ContextLength: 32768,
		Schema:        adapter.Schema(capabilities),
	}
}

func TestModelSettings(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fakeEngineSettings(t)

	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !slices.Equal(stub.settingsAsked, []string{"demo-mirepoix-9b"}) {
		t.Errorf("settings asked = %v, want the one model", stub.settingsAsked)
	}

	var got apitypes.ModelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if got.Engine != "fake" || got.EngineName != "Fake engine" || got.ContextKey != "context" || got.ContextLength != 32768 {
		t.Errorf("answer = %+v, want the fake engine with the key context", got)
	}
	wantKeys := []string{"context", "load-time", "speed", "fail", "crash-after", "max-lifetime"}
	keys := make([]string, 0, len(got.Settings))
	for _, st := range got.Settings {
		keys = append(keys, st.Key)
	}
	if !slices.Equal(keys, wantKeys) {
		t.Fatalf("keys = %v, want %v", keys, wantKeys)
	}

	first := got.Settings[0]
	if first.Label != "Context" || first.Type != apitypes.SettingInt || first.Group != apitypes.SettingGroupSimple ||
		first.Unit != "tokens" || first.Min == nil || *first.Min != 256 || first.Max == nil || *first.Max != 1048576 ||
		first.Default != nil || first.Choices == nil || len(first.Choices) != 0 {
		t.Errorf("context setting = %+v, want an int in the simple group from 256 to 1048576 tokens with no default", first)
	}
	var fail apitypes.Setting
	for _, st := range got.Settings {
		if st.Key == "fail" {
			fail = st
		}
	}
	if fail.Type != apitypes.SettingChoice || !slices.Contains(fail.Choices, "none") || fail.Default != "none" {
		t.Errorf("fail setting = %+v, want a choice with none as its default", fail)
	}
	for _, text := range []string{`"choices":[]`, `"default":null`} {
		if !strings.Contains(rec.Body.String(), text) {
			t.Errorf("body does not hold %s: %s", text, rec.Body.String())
		}
	}
}

func TestModelSettingsPassesTheErrorOfTheFleet(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"no model", &fleet.Error{Code: apitypes.CodeModelNotFound, Message: "no model"}, http.StatusNotFound, apitypes.CodeModelNotFound},
		{"no engine", &fleet.Error{Code: apitypes.CodeEngineUnknown, Message: "no engine"}, http.StatusUnprocessableEntity, apitypes.CodeEngineUnknown},
		{"a failure", errors.New("disk"), http.StatusInternalServerError, apitypes.CodeInternalError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.settingsErr = tt.err
			rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
			wantError(t, rec, tt.status, tt.code)
		})
	}
}

func TestInstanceStartRefusesAValueThatDoesNotFit(t *testing.T) {
	tests := []struct {
		name, body, key string
	}{
		{"a context below the least", `{"model":"demo-mirepoix-9b","options":{"context":64}}`, "context"},
		{"a number that is text", `{"model":"demo-mirepoix-9b","options":{"load-time":"soon"}}`, "load-time"},
		{"a list", `{"model":"demo-mirepoix-9b","options":{"speed":[1,2]}}`, "speed"},
		{"a choice out of the list", `{"model":"demo-mirepoix-9b","options":{"fail":"explode"}}`, "fail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.settingsOut = fakeEngineSettings(t)
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(tt.body)))
			got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeOptionValueInvalid)
			if got.Detail["key"] != tt.key {
				t.Errorf("detail key = %v, want %q", got.Detail["key"], tt.key)
			}
			problems, ok := got.Detail["problems"].([]any)
			if !ok || len(problems) == 0 {
				t.Fatalf("problems = %v, want a list", got.Detail["problems"])
			}
			if first, _ := problems[0].(map[string]any); first["code"] != apitypes.CodeOptionValueInvalid {
				t.Errorf("first problem = %v, want code %q", first, apitypes.CodeOptionValueInvalid)
			}
			if len(stub.started) != 0 {
				t.Errorf("the fleet got %d starts, want none", len(stub.started))
			}
		})
	}
}

func TestInstanceStartReportsEveryValueThatDoesNotFit(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fakeEngineSettings(t)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-mirepoix-9b","options":{"context":64,"speed":0}}`)))
	got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeOptionValueInvalid)

	problems, ok := got.Detail["problems"].([]any)
	if !ok || len(problems) != 2 {
		t.Fatalf("problems = %v, want two", got.Detail["problems"])
	}
	first, _ := problems[0].(map[string]any)
	second, _ := problems[1].(map[string]any)
	if first["key"] != "context" || second["key"] != "speed" {
		t.Errorf("keys = %v and %v, want context and speed", first["key"], second["key"])
	}
	for _, p := range []map[string]any{first, second} {
		if msg, _ := p["message"].(string); msg == "" || !strings.Contains(got.Message, msg) {
			t.Errorf("message %q does not hold the problem %q", got.Message, msg)
		}
	}
}

func TestInstanceStartLeavesOtherOptionsToTheFleet(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fakeEngineSettings(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-mirepoix-9b","options":{"vision":true,"load-time":0.5}}`)))
	wantStatus(t, rec, http.StatusAccepted)
	if len(stub.started) != 1 {
		t.Fatalf("the fleet got %d starts, want 1", len(stub.started))
	}
	if got := stub.started[0].Options["vision"]; got != true {
		t.Errorf("option vision = %v, want it passed to the fleet", got)
	}
}

func TestInstanceStartWithSettingsThatCannotBeRead(t *testing.T) {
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
			h, stub := newFleetHarness(t)
			stub.settingsErr = tt.err
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
				withJSON(`{"model":"demo-mirepoix-9b","options":{"load-time":0.5}}`)))
			wantError(t, rec, tt.status, tt.code)
			if len(stub.started) != 0 {
				t.Errorf("the fleet got %d starts, want none", len(stub.started))
			}
		})
	}
}

func TestSettingLabel(t *testing.T) {
	tests := map[string]string{
		"context":     "Context",
		"max-context": "Max context",
		"ctx-size":    "Ctx size",
		"":            "",
	}
	for key, want := range tests {
		if got := settingLabel(key); got != want {
			t.Errorf("settingLabel(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestModelSettingsAnswersTheSavedAndTheEffectiveSettings(t *testing.T) {
	h, stub := newFleetHarness(t)
	settings := fakeEngineSettings(t)
	settings.Saved = engine.Options{"load-time": engine.Float(0.5), "warp-drive": engine.Bool(true)}
	problem := apitypes.LaunchProblem{Code: string(engine.CodeOptionUnknown), Key: "warp-drive", Message: "The engine no longer takes it."}
	settings.Effective = fleet.LaunchOptions{
		Options: engine.Options{"load-time": engine.Float(0.5)},
		Sources: map[string]string{"load-time": apitypes.SettingSourceSaved},
		LeftOut: []apitypes.LaunchProblem{problem},
	}
	stub.settingsOut = settings

	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.ModelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"load-time": 0.5, "warp-drive": true}; !reflect.DeepEqual(got.Saved, want) {
		t.Errorf("saved = %v, want %v", got.Saved, want)
	}
	if !reflect.DeepEqual(got.SavedProblems, []apitypes.LaunchProblem{problem}) {
		t.Errorf("saved problems = %+v, want %+v", got.SavedProblems, problem)
	}
	want := []apitypes.EffectiveSetting{{Key: "load-time", Value: 0.5, Source: apitypes.SettingSourceSaved}}
	if !reflect.DeepEqual(got.Effective, want) {
		t.Errorf("effective = %+v, want %+v", got.Effective, want)
	}
}

func TestModelSettingsWithNothingSavedHasNoNull(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fakeEngineSettings(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	for _, text := range []string{`"saved":{}`, `"saved_problems":[]`, `"effective":[]`, `"values":[]`} {
		if !strings.Contains(rec.Body.String(), text) {
			t.Errorf("body does not hold %s: %s", text, rec.Body.String())
		}
	}
}

func TestModelSettingsTakesTheContextKeyOfTheSchema(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fleet.ModelSettings{Model: "demo-mirepoix-9b", Engine: "fake", Schema: engine.Schema{
		Settings: []engine.Setting{{Key: "ctx-size", Type: engine.TypeInt}},
	}}
	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	if got := decode[apitypes.ModelSettingsResponse](t, rec); got.ContextKey != "" {
		t.Errorf("context key = %q, want none: the schema names none", got.ContextKey)
	}
	stub.settingsOut.Schema.ContextKey = "ctx-size"
	rec = h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	if got := decode[apitypes.ModelSettingsResponse](t, rec); got.ContextKey != "ctx-size" {
		t.Errorf("context key = %q, want ctx-size", got.ContextKey)
	}
}

func TestTheWireConstantsMatchTheEngine(t *testing.T) {
	pairs := []struct{ wire, engine string }{
		{apitypes.SettingBool, string(engine.TypeBool)},
		{apitypes.SettingInt, string(engine.TypeInt)},
		{apitypes.SettingFloat, string(engine.TypeFloat)},
		{apitypes.SettingString, string(engine.TypeString)},
		{apitypes.SettingChoice, string(engine.TypeChoice)},
		{apitypes.SettingGroupSimple, string(engine.GroupSimple)},
		{apitypes.SettingGroupAdvanced, string(engine.GroupAdvanced)},
		{apitypes.CodeOptionValueInvalid, string(engine.CodeOptionValueInvalid)},
	}
	for _, p := range pairs {
		if p.wire != p.engine {
			t.Errorf("wire constant %q, want the engine's %q", p.wire, p.engine)
		}
	}
}

func TestModelSettingsAnswersTheContextDefault(t *testing.T) {
	h, stub := newFleetHarness(t)
	settings := fakeEngineSettings(t)
	settings.ContextDefault = 262144
	stub.settingsOut = settings

	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.ModelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ContextDefault != 262144 {
		t.Errorf("context default = %d, want 262144", got.ContextDefault)
	}
	if !strings.Contains(rec.Body.String(), `"context_default":262144`) {
		t.Errorf("body does not hold the context default: %s", rec.Body.String())
	}
}

func TestModelSettingsAnswersTheProposal(t *testing.T) {
	h, stub := newFleetHarness(t)
	settings := fakeEngineSettings(t)
	settings.Proposal = fleet.Proposal{
		Result: recipe.Result{Status: apitypes.ProposalProposed, Proposals: []recipe.Proposal{{
			Key: "load-time", Value: engine.Float(0.5), Rule: "test-load-time", Note: "FN-39", Verified: true,
			Reason: "A sample reason.", Replaces: engine.Float(2), ReplacesSource: apitypes.ReplacesDefault,
		}}},
		Applies: true,
	}
	stub.settingsOut = settings

	rec := h.serve(request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.ModelSettingsResponse](t, rec)
	want := apitypes.LaunchProposal{Status: apitypes.ProposalProposed, Applies: true, Values: []apitypes.ProposedSetting{{
		Key: "load-time", Value: 0.5, Rule: "test-load-time", Note: "FN-39", Verified: true,
		Reason: "A sample reason.", Replaces: 2.0, ReplacesSource: apitypes.ReplacesDefault,
	}}}
	if !reflect.DeepEqual(got.Proposal, want) {
		t.Errorf("proposal = %+v, want %+v", got.Proposal, want)
	}
}
