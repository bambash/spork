package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	wantKeys := []string{"context", "load-time", "speed", "fail", "crash-after", "max-lifetime", "thinking"}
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
		{apitypes.SettingJSON, string(engine.TypeJSON)},
		{apitypes.SettingPath, string(engine.TypePath)},
		{apitypes.CodeOptionValueInvalid, string(engine.CodeOptionValueInvalid)},
		{apitypes.CodeOptionJSONInvalid, string(engine.CodeOptionJSONInvalid)},
		{apitypes.CodeOptionJSONTooLarge, string(engine.CodeOptionJSONTooLarge)},
		{apitypes.CodeOptionJSONKeyRefused, string(engine.CodeOptionJSONKeyRefused)},
		{apitypes.CodeOptionPathRefused, string(engine.CodeOptionPathRefused)},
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

// jsonSettingsSchema returns a schema with a closed JSON setting, an open
// JSON setting and a path setting. The values are invented.
func jsonSettingsSchema() engine.Schema {
	one, sixteen := engine.Known(1.0), engine.Known(16.0)
	return engine.Schema{Settings: []engine.Setting{
		{Key: "speculative-config", Type: engine.TypeJSON, Group: engine.GroupAdvanced, Help: "A draft.",
			JSON: &engine.JSONSpec{MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8, Fields: []engine.JSONField{
				{Key: "method", Type: engine.JSONChoice, Choices: []string{"ngram", "eagle"}},
				{Key: "num_speculative_tokens", Type: engine.JSONInt, Min: one, Max: sixteen},
				{Key: "model", Type: engine.JSONPath},
			}}},
		{Key: "tags", Type: engine.TypeJSON, Group: engine.GroupAdvanced, Help: "Tags.",
			JSON: &engine.JSONSpec{MaxBytes: 512, MaxDepth: 1, MaxKeys: 8, Open: &engine.OpenKeys{
				KeyPattern: `^[a-z_]{1,16}$`, Denied: []string{"auto_map"}, Scalars: true,
			}}},
		{Key: "hf-config-path", Type: engine.TypePath, Group: engine.GroupAdvanced, Help: "A folder."},
	}}
}

// modelLayout is a library with one model folder that holds a draft folder.
// Outside is a folder that the library does not list.
type modelLayout struct {
	model, folder, draft, outside string
}

func newModelLayout(t *testing.T) modelLayout {
	t.Helper()
	root := t.TempDir()
	l := modelLayout{
		folder:  filepath.Join(root, "library", "demo-model"),
		outside: filepath.Join(root, "elsewhere"),
	}
	l.model = filepath.Join(l.folder, "model.gguf")
	l.draft = filepath.Join(l.folder, "draft")
	for _, dir := range []string{l.draft, l.outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("make the folder %s: %v", filepath.Base(dir), err)
		}
	}
	if err := os.WriteFile(l.model, []byte("invented"), 0o644); err != nil {
		t.Fatalf("write the model file: %v", err)
	}
	return l
}

// models returns the one model of the layout, as the fleet lists it.
func (l modelLayout) models() []apitypes.Model {
	return []apitypes.Model{{ID: "demo-mirepoix-9b", Name: "Demo", Path: l.model}}
}

// folders returns the folders that the fleet lists for the layout: the
// folder of the model, with its links resolved. The model file is not one.
func (l modelLayout) folders(t *testing.T) []string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(l.folder)
	if err != nil {
		t.Fatalf("resolve the model folder: %v", err)
	}
	return []string{resolved}
}

// jsonText returns the text of a JSON object for a setting value.
func jsonText(t *testing.T, obj map[string]any) string {
	t.Helper()
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("encode the test value: %v", err)
	}
	return string(b)
}

func TestSettingsSendJSONSpec(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()}
	got := decode[apitypes.ModelSettingsResponse](t, h.serve(request(http.MethodGet, settingsPath, withBearer(h.token))))

	one, sixteen := 1.0, 16.0
	closed := got.Settings[0]
	if closed.Type != apitypes.SettingJSON {
		t.Fatalf("type = %q, want json", closed.Type)
	}
	wantClosed := &apitypes.SettingJSONBounds{
		MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8, Denied: []string{},
		Fields: []apitypes.SettingJSONField{
			{Key: "method", Type: "choice", Choices: []string{"ngram", "eagle"}},
			{Key: "num_speculative_tokens", Type: "int", Min: &one, Max: &sixteen, Choices: []string{}},
			{Key: "model", Type: "path", Choices: []string{}},
		},
	}
	if !reflect.DeepEqual(closed.JSON, wantClosed) {
		t.Errorf("closed bounds = %+v, want %+v", closed.JSON, wantClosed)
	}

	open := got.Settings[1]
	if open.JSON == nil || !open.JSON.Open || open.JSON.KeyPattern != `^[a-z_]{1,16}$` ||
		!slices.Equal(open.JSON.Denied, []string{"auto_map"}) || !open.JSON.Scalars || open.JSON.Fields == nil {
		t.Errorf("open bounds = %+v, want the key pattern, the denied key and the scalars", open.JSON)
	}
	if path := got.Settings[2]; path.Type != apitypes.SettingPath || path.JSON != nil {
		t.Errorf("path setting = %+v, want a path with no JSON bounds", path)
	}
}

func TestSettingsJSONOmittedForOthers(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.settingsOut = fakeEngineSettings(t)
	rec := h.serve(request(http.MethodGet, settingsPath, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), `"json"`) {
		t.Errorf("body holds a json bounds for settings that have none: %s", rec.Body.String())
	}
}

// settingsCase is one set of launch settings that the routes refuse.
type settingsCase struct {
	name    string
	options map[string]any
	key     string
	code    string
}

func refusedSettings(t *testing.T, l modelLayout) []settingsCase {
	t.Helper()
	return []settingsCase{
		{"a JSON text that is not an object", map[string]any{"speculative-config": "[1]"},
			"speculative-config", apitypes.CodeOptionJSONInvalid},
		{"a key that the closed object does not list", map[string]any{"speculative-config": `{"method":"ngram","revision":"x"}`},
			"speculative-config", apitypes.CodeOptionJSONKeyRefused},
		{"a choice out of its list", map[string]any{"speculative-config": `{"method":"mtp"}`},
			"speculative-config", apitypes.CodeOptionJSONInvalid},
		{"a path field outside the models", map[string]any{"speculative-config": jsonText(t, map[string]any{"method": "ngram", "model": l.outside})},
			"speculative-config", apitypes.CodeOptionPathRefused},
		{"a denied key of an open object", map[string]any{"tags": `{"auto_map":"x"}`},
			"tags", apitypes.CodeOptionJSONKeyRefused},
		{"a path setting outside the models", map[string]any{"hf-config-path": l.outside},
			"hf-config-path", apitypes.CodeOptionPathRefused},
		{"a path setting that does not exist", map[string]any{"hf-config-path": filepath.Join(l.folder, "missing")},
			"hf-config-path", apitypes.CodeOptionPathRefused},
	}
}

// checkRefusal asserts the 400 answer of a refused set of settings: the
// top-level code, the first problem with its key and code, and no echo of
// the refused text.
func checkRefusal(t *testing.T, rec *httptest.ResponseRecorder, c settingsCase, l modelLayout) {
	t.Helper()
	got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeOptionValueInvalid)
	if got.Detail["key"] != c.key {
		t.Errorf("detail key = %v, want %q", got.Detail["key"], c.key)
	}
	problems, ok := got.Detail["problems"].([]any)
	if !ok || len(problems) == 0 {
		t.Fatalf("problems = %v, want a list", got.Detail["problems"])
	}
	if first, _ := problems[0].(map[string]any); first["code"] != c.code || first["key"] != c.key {
		t.Errorf("first problem = %v, want code %q and key %q", first, c.code, c.key)
	}
	for _, private := range []string{filepath.Base(l.outside), filepath.Base(l.folder)} {
		if strings.Contains(rec.Body.String(), private) {
			t.Errorf("the body names a folder of the machine: %s", rec.Body.String())
		}
	}
}

func TestSaveRefusesBadJSONWithKey(t *testing.T) {
	l := newModelLayout(t)
	for _, c := range refusedSettings(t, l) {
		t.Run(c.name, func(t *testing.T) {
			h, fleetStub, ms := newLaunchSettingsHarness(t, l)
			body := jsonText(t, map[string]any{"options": c.options})
			rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
			checkRefusal(t, rec, c, l)
			if len(ms.saves) != 0 {
				t.Errorf("the service got %d saves, want none", len(ms.saves))
			}
			if len(fleetStub.settingsAsked) != 1 {
				t.Errorf("settings asked = %v, want the one model", fleetStub.settingsAsked)
			}
		})
	}
}

func TestSaveRefusesPathOutsideModels(t *testing.T) {
	l := newModelLayout(t)
	h, _, ms := newLaunchSettingsHarness(t, l)
	body := jsonText(t, map[string]any{"options": map[string]any{"hf-config-path": l.outside}})
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
	checkRefusal(t, rec, settingsCase{key: "hf-config-path", code: apitypes.CodeOptionPathRefused}, l)
	if len(ms.saves) != 0 {
		t.Errorf("the service got %d saves, want none", len(ms.saves))
	}
}

func TestSaveAcceptsPathOfModel(t *testing.T) {
	l := newModelLayout(t)
	h, _, ms := newLaunchSettingsHarness(t, l)
	body := jsonText(t, map[string]any{"options": map[string]any{
		"hf-config-path":     l.draft,
		"speculative-config": jsonText(t, map[string]any{"method": "ngram", "model": l.draft}),
	}})
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
	wantStatus(t, rec, http.StatusOK)
	if len(ms.saves) != 1 {
		t.Fatalf("the service got %d saves, want 1", len(ms.saves))
	}
}

func TestStartRefusesBadJSON(t *testing.T) {
	l := newModelLayout(t)
	for _, c := range refusedSettings(t, l) {
		t.Run(c.name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.settingsOut = fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()}
			stub.models = l.models()
			stub.folders = l.folders(t)
			body := jsonText(t, map[string]any{"model": "demo-mirepoix-9b", "options": c.options})
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(body)))
			checkRefusal(t, rec, c, l)
			if len(stub.started) != 0 {
				t.Errorf("the fleet got %d starts, want none", len(stub.started))
			}
		})
	}
}

func TestStartAcceptsJSONAndPathWithinModels(t *testing.T) {
	l := newModelLayout(t)
	h, stub := newFleetHarness(t)
	stub.settingsOut = fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()}
	stub.models = l.models()
	stub.folders = l.folders(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	body := jsonText(t, map[string]any{"model": "demo-mirepoix-9b", "options": map[string]any{
		"speculative-config": jsonText(t, map[string]any{"method": "ngram", "num_speculative_tokens": 4, "model": l.draft}),
		"hf-config-path":     l.draft,
	}})
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(body)))
	wantStatus(t, rec, http.StatusAccepted)
	if len(stub.started) != 1 {
		t.Fatalf("the fleet got %d starts, want 1", len(stub.started))
	}
}

func TestPathCheckFollowsLinks(t *testing.T) {
	l := newModelLayout(t)
	link := filepath.Join(l.folder, "link")
	if err := os.Symlink(l.outside, link); err != nil {
		t.Skipf("the system refuses to make a link: %v", err)
	}
	h, _, ms := newLaunchSettingsHarness(t, l)
	body := jsonText(t, map[string]any{"options": map[string]any{"hf-config-path": link}})
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
	checkRefusal(t, rec, settingsCase{key: "hf-config-path", code: apitypes.CodeOptionPathRefused}, l)
	if len(ms.saves) != 0 {
		t.Errorf("the service got %d saves, want none", len(ms.saves))
	}
}

// TestPathInParentOfModelFileIsRefused: the parent folder of a model file is
// not a model folder. The fleet does not list it, so the API refuses a path
// there, on a save and on a start.
func TestPathInParentOfModelFileIsRefused(t *testing.T) {
	l := newModelLayout(t)
	c := settingsCase{key: "hf-config-path", code: apitypes.CodeOptionPathRefused}
	options := map[string]any{"hf-config-path": l.draft}

	t.Run("save", func(t *testing.T) {
		h, fleetStub, ms := newLaunchSettingsHarness(t, l)
		fleetStub.folders = nil
		body := jsonText(t, map[string]any{"options": options})
		rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
		checkRefusal(t, rec, c, l)
		if len(ms.saves) != 0 {
			t.Errorf("the service got %d saves, want none", len(ms.saves))
		}
	})
	t.Run("start", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.settingsOut = fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()}
		stub.models = l.models()
		body := jsonText(t, map[string]any{"model": "demo-mirepoix-9b", "options": options})
		rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(body)))
		checkRefusal(t, rec, c, l)
		if len(stub.started) != 0 {
			t.Errorf("the fleet got %d starts, want none", len(stub.started))
		}
	})
}

// TestPathSettingRefusedWhenFleetListsNoFolder: a path setting is refused
// when the fleet lists no folder, so the check fails closed.
func TestPathSettingRefusedWhenFleetListsNoFolder(t *testing.T) {
	l := newModelLayout(t)
	h, fleetStub, ms := newLaunchSettingsHarness(t, l)
	fleetStub.folders = []string{}
	body := jsonText(t, map[string]any{"options": map[string]any{"hf-config-path": l.folder}})
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
	checkRefusal(t, rec, settingsCase{key: "hf-config-path", code: apitypes.CodeOptionPathRefused}, l)
	if len(ms.saves) != 0 {
		t.Errorf("the service got %d saves, want none", len(ms.saves))
	}
	if fleetStub.foldersAsked != 1 {
		t.Errorf("ModelFolders calls = %d, want 1", fleetStub.foldersAsked)
	}
}

// TestNoPathSettingDoesNotAskForFolders: the API reads the folders of the
// fleet only when the request holds a path setting.
func TestNoPathSettingDoesNotAskForFolders(t *testing.T) {
	l := newModelLayout(t)
	h, fleetStub, ms := newLaunchSettingsHarness(t, l)
	body := jsonText(t, map[string]any{"options": map[string]any{
		"tags": jsonText(t, map[string]any{"alpha": "beta"}),
	}})
	rec := h.serve(request(http.MethodPut, settingsPath, withBearer(h.token), withJSON(body)))
	wantStatus(t, rec, http.StatusOK)
	if len(ms.saves) != 1 {
		t.Errorf("the service got %d saves, want 1", len(ms.saves))
	}
	if fleetStub.foldersAsked != 0 {
		t.Errorf("ModelFolders calls = %d, want none", fleetStub.foldersAsked)
	}

	start := jsonText(t, map[string]any{"model": "demo-mirepoix-9b", "options": map[string]any{}})
	fleetStub.startOut = stubInstance(apitypes.InstanceStarting)
	rec = h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(start)))
	wantStatus(t, rec, http.StatusAccepted)
	if fleetStub.foldersAsked != 0 {
		t.Errorf("ModelFolders calls after a start = %d, want none", fleetStub.foldersAsked)
	}
}

// newLaunchSettingsHarness builds a server whose fleet lists the layout's model
// and whose settings service is a stub. Both routes of the settings use it.
func newLaunchSettingsHarness(t *testing.T, l modelLayout) (*harness, *stubFleet, *stubModelSettings) {
	t.Helper()
	fleetStub := &stubFleet{
		models:      l.models(),
		folders:     l.folders(t),
		settingsOut: fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()},
	}
	ms := &stubModelSettings{out: fleet.ModelSettings{Model: "demo-mirepoix-9b", Schema: jsonSettingsSchema()}}
	h := newHarness(t, func(o *Options) {
		o.Services.Fleet = fleetStub
		o.Services.ModelSettings = ms
	})
	return h, fleetStub, ms
}
