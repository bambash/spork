package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

// The real fleet is the service that the routes are written for.
var _ Fleet = (*fleet.Manager)(nil)

// stubFleet is the Fleet service of the tests. A test sets what each method
// returns, and reads what each method got.
type stubFleet struct {
	mu sync.Mutex

	models    []apitypes.Model
	modelsErr error

	// folders is what ModelFolders returns. foldersAsked counts its calls.
	folders      []string
	foldersAsked int

	instances []apitypes.Instance

	started  []fleet.StartRequest
	startOut apitypes.Instance
	startErr error

	stopped []string
	stopOut apitypes.Instance
	stopErr error

	// canceled lists the IDs of CancelLoad calls. CancelLoad answers with
	// stopOut and stopErr, as RequestStop does.
	canceled []string

	logAsked []logCall
	logOut   []string
	logErr   error

	settingsAsked []string
	settingsOut   fleet.ModelSettings
	settingsErr   error

	policy    apitypes.FleetPolicy
	policySet []apitypes.FleetPolicy
	policyErr error
}

// logCall is one call of LogTail.
type logCall struct {
	id    string
	lines int
}

func (s *stubFleet) Models(context.Context) ([]apitypes.Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.models, s.modelsErr
}

func (s *stubFleet) ModelFolders(context.Context) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.foldersAsked++
	return s.folders
}

func (s *stubFleet) Settings(_ context.Context, modelID string) (fleet.ModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsAsked = append(s.settingsAsked, modelID)
	return s.settingsOut, s.settingsErr
}

func (s *stubFleet) List() []apitypes.Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.instances
}

func (s *stubFleet) Start(_ context.Context, req fleet.StartRequest) (apitypes.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = append(s.started, req)
	return s.startOut, s.startErr
}

func (s *stubFleet) RequestStop(id string) (apitypes.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = append(s.stopped, id)
	return s.stopOut, s.stopErr
}

func (s *stubFleet) CancelLoad(id string) (apitypes.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.canceled = append(s.canceled, id)
	return s.stopOut, s.stopErr
}

func (s *stubFleet) LogTail(id string, lines int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logAsked = append(s.logAsked, logCall{id: id, lines: lines})
	return s.logOut, s.logErr
}

func (s *stubFleet) Policy() apitypes.FleetPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy
}

func (s *stubFleet) SetPolicy(p apitypes.FleetPolicy) (apitypes.FleetPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policySet = append(s.policySet, p)
	if s.policyErr != nil {
		return apitypes.FleetPolicy{}, s.policyErr
	}
	return p, nil
}

// newFleetHarness builds a server whose fleet is the stub.
func newFleetHarness(t *testing.T) (*harness, *stubFleet) {
	t.Helper()
	stub := &stubFleet{}
	return newHarness(t, func(o *Options) { o.Services.Fleet = stub }), stub
}

// stubInstance returns an instance with invented values in the given state.
func stubInstance(state apitypes.InstanceState) apitypes.Instance {
	return apitypes.Instance{
		ID:                  "i-abcd2345",
		Engine:              "fake",
		EngineName:          "Fake engine",
		Model:               "demo-mirepoix-9b",
		ModelName:           "Mirepoix 9B",
		ServedName:          "mirepoix-9b",
		State:               state,
		Port:                40123,
		PID:                 4321,
		StartedAt:           time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC),
		ReadyTimeoutSeconds: 14,
		ContextLength:       32768,
	}
}

// decode reads the JSON body of an answer into a value of the type T.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("read the answer: %v; body: %s", err, rec.Body.String())
	}
	return out
}

// The routes of the fleet, with a request that each one takes.
func fleetRequests() map[string]func(...func(*http.Request)) *http.Request {
	build := func(method, path, body string) func(...func(*http.Request)) *http.Request {
		return func(changes ...func(*http.Request)) *http.Request {
			if body != "" {
				changes = append([]func(*http.Request){withJSON(body)}, changes...)
			}
			return request(method, path, changes...)
		}
	}
	return map[string]func(...func(*http.Request)) *http.Request{
		"the models":              build(http.MethodGet, "/api/v1/models", ""),
		"the settings of a model": build(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", ""),
		"the fleet":               build(http.MethodGet, "/api/v1/fleet", ""),
		"a start":                 build(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b"}`),
		"a stop":                  build(http.MethodDelete, "/api/v1/fleet/instances/i-abcd2345", ""),
		"the log of a run":        build(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log", ""),
		"the policy":              build(http.MethodGet, "/api/v1/fleet/policy", ""),
		"a change of the policy":  build(http.MethodPut, "/api/v1/fleet/policy", `{"idle_unload_minutes":15,"pinned":[]}`),
	}
}

func TestFleetRoutesWithoutTheFleet(t *testing.T) {
	h := newHarness(t)
	for name, build := range fleetRequests() {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(build(withBearer(h.token)))
			got := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
			if got.Detail["feature"] != "fleet" {
				t.Errorf("detail = %v, want the feature fleet", got.Detail)
			}
		})
	}
}

func TestFleetRoutesNeedASignIn(t *testing.T) {
	h, stub := newFleetHarness(t)
	for name, build := range fleetRequests() {
		t.Run(name, func(t *testing.T) {
			wantError(t, h.serve(build()), http.StatusUnauthorized, apitypes.CodeUnauthorized)
		})
	}
	if len(stub.started) != 0 || len(stub.stopped) != 0 || len(stub.logAsked) != 0 || len(stub.settingsAsked) != 0 || len(stub.policySet) != 0 {
		t.Errorf("the fleet was called without a sign-in: %d starts, %d stops, %d log reads, %d settings reads, %d policy changes",
			len(stub.started), len(stub.stopped), len(stub.logAsked), len(stub.settingsAsked), len(stub.policySet))
	}
}

// The workbench starts and stops models, so its session opens the routes.
func TestFleetRoutesTakeTheSessionOfAWorkbench(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	stub.stopOut = stubInstance(apitypes.InstanceStopping)
	session := h.signIn()
	for name, build := range fleetRequests() {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(build(withBearer(session), withHeader("Origin", testOrigin)))
			if rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
				t.Errorf("status = %d, want 200 or 202; body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMetaNamesTheFleet(t *testing.T) {
	h, _ := newFleetHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.Meta](t, rec)
	if want := []string{"daemon", "fleet", "events"}; !reflect.DeepEqual(got.Features, want) {
		t.Errorf("features = %v, want %v", got.Features, want)
	}
}

func TestModels(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.models = []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Engine: "fake", Format: "fake", SizeBytes: 5637144576, ContextLength: 32768, Demo: true, Kind: apitypes.ModelKindModel},
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", Engine: "fake", Format: "fake", SizeBytes: 1879048192, ContextLength: 16384, Vision: true, Demo: true, Kind: apitypes.ModelKindModel},
		{ID: "gguf-heron-draft-1a2b3c4d", Name: "Heron Draft", Engine: "llamacpp", Format: "gguf", SizeBytes: 314572800, Path: "/models/heron-draft.gguf", Kind: apitypes.ModelKindDraft},
	}
	rec := h.serve(request(http.MethodGet, "/api/v1/models", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.ModelsResponse](t, rec)
	if !reflect.DeepEqual(got.Models, stub.models) {
		t.Errorf("models = %+v, want %+v", got.Models, stub.models)
	}
	if !strings.Contains(rec.Body.String(), `"kind":"draft"`) {
		t.Errorf("the body does not carry the kind of the draft: %s", rec.Body.String())
	}
}

func TestModelsIsAListAlsoWhenThereAreNone(t *testing.T) {
	h, _ := newFleetHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/models", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"models":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestModelsThatCannotBeListed(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.modelsErr = errors.New("the pretend library is on fire")
	rec := h.serve(request(http.MethodGet, "/api/v1/models", withBearer(h.token)))
	got := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if strings.Contains(got.Message, "on fire") {
		t.Errorf("the message tells the cause: %q", got.Message)
	}
	if !strings.Contains(h.logs.String(), "on fire") {
		t.Errorf("the log does not hold the cause:\n%s", h.logs.String())
	}
}

func TestFleetList(t *testing.T) {
	h, stub := newFleetHarness(t)
	progress := 0.25
	loading := stubInstance(apitypes.InstanceLoading)
	loading.Progress = &progress
	loading.Detail = "reading the pretend weights"
	stopped := stubInstance(apitypes.InstanceFailed)
	stopped.ID = "i-wxyz2345"
	at := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	stopped.StoppedAt = &at
	stopped.Failure = &apitypes.InstanceFailure{
		Class: "out_of_memory", Code: apitypes.FailureEngineExited,
		Message: "The engine process ended before the model was ready, with the exit code 1.",
		LogTail: []string{"level=ERROR msg=\"out of memory\""},
	}
	stub.instances = []apitypes.Instance{loading, stopped}

	rec := h.serve(request(http.MethodGet, "/api/v1/fleet", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.FleetResponse](t, rec)
	if !reflect.DeepEqual(got.Instances, stub.instances) {
		t.Errorf("instances = %+v, want %+v", got.Instances, stub.instances)
	}
	// A value that is not known is null on the wire, and not left out.
	for _, name := range []string{`"progress":0.25`, `"ready_at":null`, `"load_seconds":null`, `"failure":null`, `"log_tail":[`} {
		if !strings.Contains(rec.Body.String(), name) {
			t.Errorf("body = %s, want %s in it", rec.Body.String(), name)
		}
	}
}

func TestFleetListIsAListAlsoWhenThereAreNone(t *testing.T) {
	h, _ := newFleetHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/fleet", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"instances":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestInstanceStart(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-mirepoix-9b","options":{"context":4096,"load-time":0.5,"fail":"none","vision":true}}`)))
	wantStatus(t, rec, http.StatusAccepted)
	if got := decode[apitypes.Instance](t, rec); !reflect.DeepEqual(got, stub.startOut) {
		t.Errorf("instance = %+v, want %+v", got, stub.startOut)
	}
	want := []fleet.StartRequest{{
		Model:   "demo-mirepoix-9b",
		Options: map[string]any{"context": 4096.0, "load-time": 0.5, "fail": "none", "vision": true},
	}}
	if !reflect.DeepEqual(stub.started, want) {
		t.Errorf("the fleet got %+v, want %+v", stub.started, want)
	}
}

func TestInstanceStartPassesIgnoreUnsupported(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-brioche-27b","ignore_unsupported":true}`)))
	wantStatus(t, rec, http.StatusAccepted)
	if len(stub.started) != 1 || !stub.started[0].IgnoreUnsupported {
		t.Errorf("the fleet got %+v, want one start that ignores the support check", stub.started)
	}
}

func TestInstanceStartPassesTheReplacement(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceQueued)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-brioche-27b","replace":"i-k3v9x2ab","replace_pinned":true}`)))
	wantStatus(t, rec, http.StatusAccepted)
	if len(stub.started) != 1 {
		t.Fatalf("the fleet got %d starts, want 1", len(stub.started))
	}
	got := stub.started[0]
	if got.Replace != "i-k3v9x2ab" || !got.ReplacePinned {
		t.Errorf("the fleet got replace %q, pinned %v; want the named instance and the confirmation", got.Replace, got.ReplacePinned)
	}
}

func TestReplacePinnedNeedsReplace(t *testing.T) {
	h, stub := newFleetHarness(t)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-brioche-27b","replace_pinned":true}`)))
	errBody := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if len(stub.started) != 0 {
		t.Errorf("the fleet got %d starts, want none", len(stub.started))
	}
	if errBody.Detail["field"] != "replace_pinned" {
		t.Errorf("detail = %v, want the field replace_pinned", errBody.Detail)
	}
}

func TestModelWithoutAMarkHasNoUnsupportedKey(t *testing.T) {
	body, err := json.Marshal(apitypes.Model{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Kind: apitypes.ModelKindModel})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"unsupported"`) {
		t.Errorf("a model without a mark carries the key unsupported: %s", body)
	}
}

func TestInstanceStartWithoutOptions(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(`{"model":"demo-brioche-27b"}`)))
	wantStatus(t, rec, http.StatusAccepted)
	if len(stub.started) != 1 || stub.started[0].Model != "demo-brioche-27b" || len(stub.started[0].Options) != 0 {
		t.Errorf("the fleet got %+v, want one start of demo-brioche-27b with no options", stub.started)
	}
	if len(stub.settingsAsked) != 0 {
		t.Errorf("a start without options read the settings %v, want no read", stub.settingsAsked)
	}
}

func TestInstanceStartRefusesABodyItCannotUse(t *testing.T) {
	tests := []struct {
		name, body string
		code       string
		detail     map[string]any
	}{
		{"no model", `{"options":{}}`, apitypes.CodeInvalidRequest, map[string]any{"field": "model"}},
		{"an empty model", `{"model":""}`, apitypes.CodeInvalidRequest, map[string]any{"field": "model"}},
		{"a model that is no text", `{"model":7}`, apitypes.CodeInvalidJSON, map[string]any{"field": "model"}},
		{"options that are no object", `{"model":"m","options":[1]}`, apitypes.CodeInvalidJSON, map[string]any{"field": "options"}},
		{"a field that the route does not know", `{"model":"m","engine":"fake"}`, apitypes.CodeInvalidJSON, map[string]any{"field": "engine"}},
		{"no JSON", `model=m`, apitypes.CodeInvalidJSON, map[string]any{}},
		{"an empty body", ``, apitypes.CodeInvalidJSON, map[string]any{}},
		{"too many options", startBody(apitypes.StartOptionsMax+1, 1), apitypes.CodeInvalidRequest, map[string]any{"field": "options"}},
		{"a text option that is too long", startBody(1, apitypes.StartOptionTextMaxBytes+1), apitypes.CodeInvalidRequest, map[string]any{"field": "options", "key": "o0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(tt.body)))
			got := wantError(t, rec, http.StatusBadRequest, tt.code)
			if !reflect.DeepEqual(got.Detail, tt.detail) {
				t.Errorf("detail = %v, want %v", got.Detail, tt.detail)
			}
			if len(stub.started) != 0 {
				t.Errorf("the fleet got a start: %+v", stub.started)
			}
		})
	}
}

// startBody returns the body of a start with the given number of options.
// Each option holds a text of the given length.
func startBody(options, textBytes int) string {
	parts := make([]string, 0, options)
	for i := range options {
		parts = append(parts, fmt.Sprintf(`"o%d":%q`, i, strings.Repeat("v", textBytes)))
	}
	return `{"model":"m","options":{` + strings.Join(parts, ",") + `}}`
}

// The limits of the options are inclusive: a start at the limits reaches
// the fleet.
func TestInstanceStartTakesOptionsAtTheLimits(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(startBody(apitypes.StartOptionsMax, apitypes.StartOptionTextMaxBytes))))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body: %s", rec.Code, rec.Body.String())
	}
	if len(stub.started) != 1 || len(stub.started[0].Options) != apitypes.StartOptionsMax {
		t.Errorf("the fleet got %d starts, want one with %d options", len(stub.started), apitypes.StartOptionsMax)
	}
}

// Each code of the fleet has its status, and reaches the caller with the
// message and the detail of the fleet.
func TestInstanceStartPassesTheErrorOfTheFleet(t *testing.T) {
	problems := []apitypes.LaunchProblem{{Code: "option_refused", Key: "api-key", Message: "option \"api-key\" must not be set"}}
	tests := []struct {
		code   string
		status int
		detail map[string]any
		want   map[string]any
	}{
		{apitypes.CodeBusy, http.StatusConflict, map[string]any{"instance": "i-abcd2345"}, map[string]any{"instance": "i-abcd2345"}},
		{apitypes.CodeBusy, http.StatusConflict, nil, map[string]any{}},
		{apitypes.CodeModelPinned, http.StatusConflict, map[string]any{"instance": "i-abcd2345", "model": "demo-mirepoix-9b"}, map[string]any{"instance": "i-abcd2345", "model": "demo-mirepoix-9b"}},
		{apitypes.CodePrepJobRunning, http.StatusConflict, map[string]any{"job": "p-0123456789ab"}, map[string]any{"job": "p-0123456789ab"}},
		{apitypes.CodeModelWontFit, http.StatusConflict, map[string]any{"model": "demo-mirepoix-9b", "limit": "gpu_memory"}, map[string]any{"model": "demo-mirepoix-9b", "limit": "gpu_memory"}},
		{apitypes.CodeModelNotFound, http.StatusNotFound, map[string]any{"model": "nothing"}, map[string]any{"model": "nothing"}},
		{apitypes.CodeModelIsDraft, http.StatusConflict, map[string]any{"model": "gguf-heron-draft-1a2b3c4d"}, map[string]any{"model": "gguf-heron-draft-1a2b3c4d"}},
		{apitypes.CodeModelNotSupported, http.StatusConflict, map[string]any{"model": "gguf-osprey-1a2b3c4d", "architecture": "osprey"}, map[string]any{"model": "gguf-osprey-1a2b3c4d", "architecture": "osprey"}},
		{apitypes.CodeEngineUnknown, http.StatusUnprocessableEntity, map[string]any{"engine": "basalt"}, map[string]any{"engine": "basalt"}},
		{
			apitypes.CodeLaunchRefused, http.StatusUnprocessableEntity,
			map[string]any{"engine_code": "option_refused", "key": "api-key", "problems": problems},
			map[string]any{"engine_code": "option_refused", "key": "api-key", "problems": []any{
				map[string]any{"code": "option_refused", "key": "api-key", "message": "option \"api-key\" must not be set"},
			}},
		},
		{apitypes.CodeNoFreePort, http.StatusServiceUnavailable, map[string]any{"port_min": 40100, "port_max": 40101}, map[string]any{"port_min": 40100.0, "port_max": 40101.0}},
		{apitypes.CodeInvalidRequest, http.StatusBadRequest, nil, map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.startErr = &fleet.Error{Code: tt.code, Message: "The pretend reason of the fleet.", Detail: tt.detail}
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(`{"model":"m"}`)))
			got := wantError(t, rec, tt.status, tt.code)
			if got.Message != "The pretend reason of the fleet." {
				t.Errorf("message = %q, want the message of the fleet", got.Message)
			}
			if !reflect.DeepEqual(got.Detail, tt.want) {
				t.Errorf("detail = %#v, want %#v", got.Detail, tt.want)
			}
		})
	}
}

func TestInstanceStartThatFails(t *testing.T) {
	tests := map[string]error{
		"an error with no code":          errors.New("start the engine process: the pretend program is gone"),
		"a closed fleet":                 fleet.ErrClosed,
		"a code that is not the fleet's": &fleet.Error{Code: "made_up", Message: "The pretend program is gone."},
	}
	for name, cause := range tests {
		t.Run(name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.startErr = cause
			rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token), withJSON(`{"model":"m"}`)))
			got := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
			if strings.Contains(got.Message, "pretend") || strings.Contains(got.Message, "closed") {
				t.Errorf("the message tells the cause: %q", got.Message)
			}
			if !strings.Contains(h.logs.String(), cause.Error()) {
				t.Errorf("the log does not hold the cause %q:\n%s", cause.Error(), h.logs.String())
			}
		})
	}
}

func TestInstanceStop(t *testing.T) {
	tests := []struct {
		state  apitypes.InstanceState
		status int
	}{
		// The stop is under way, and its end arrives as an event.
		{apitypes.InstanceStopping, http.StatusAccepted},
		// The instance had ended already.
		{apitypes.InstanceStopped, http.StatusOK},
		{apitypes.InstanceFailed, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.stopOut = stubInstance(tt.state)
			rec := h.serve(request(http.MethodDelete, "/api/v1/fleet/instances/i-abcd2345", withBearer(h.token)))
			wantStatus(t, rec, tt.status)
			if got := decode[apitypes.Instance](t, rec); !reflect.DeepEqual(got, stub.stopOut) {
				t.Errorf("instance = %+v, want %+v", got, stub.stopOut)
			}
			if !reflect.DeepEqual(stub.stopped, []string{"i-abcd2345"}) {
				t.Errorf("the fleet got the stops %q, want the one of i-abcd2345", stub.stopped)
			}
		})
	}
}

func TestInstanceStopOfAnInstanceThatIsNotThere(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.stopErr = &fleet.Error{Code: apitypes.CodeInstanceNotFound, Message: "Spork knows no instance with this ID.",
		Detail: map[string]any{"instance": "i-nothing2"}}
	rec := h.serve(request(http.MethodDelete, "/api/v1/fleet/instances/i-nothing2", withBearer(h.token)))
	got := wantError(t, rec, http.StatusNotFound, apitypes.CodeInstanceNotFound)
	if got.Detail["instance"] != "i-nothing2" {
		t.Errorf("detail = %v, want the instance", got.Detail)
	}
}

func TestInstanceStopThatFails(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.stopErr = fleet.ErrClosed
	rec := h.serve(request(http.MethodDelete, "/api/v1/fleet/instances/i-abcd2345", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
}

// TestInstanceStopWhileQueued: the parameter while=queued cancels only a load
// that is queued. Any other value is refused, and stops nothing. The plain
// route still stops an instance.
func TestInstanceStopWhileQueued(t *testing.T) {
	const path = "/api/v1/fleet/instances/i-abcd2345"
	t.Run("a queued load is canceled", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.stopOut = stubInstance(apitypes.InstanceStopping)
		rec := h.serve(request(http.MethodDelete, path+"?while=queued", withBearer(h.token)))
		wantStatus(t, rec, http.StatusAccepted)
		if !reflect.DeepEqual(stub.canceled, []string{"i-abcd2345"}) || len(stub.stopped) != 0 {
			t.Errorf("canceled = %q, stopped = %q, want the cancel of i-abcd2345 only", stub.canceled, stub.stopped)
		}
	})
	t.Run("another state is left alone", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.stopOut = stubInstance(apitypes.InstanceReady)
		rec := h.serve(request(http.MethodDelete, path+"?while=queued", withBearer(h.token)))
		wantStatus(t, rec, http.StatusOK)
		if got := decode[apitypes.Instance](t, rec); !reflect.DeepEqual(got, stub.stopOut) {
			t.Errorf("instance = %+v, want %+v", got, stub.stopOut)
		}
	})
	t.Run("a queued load whose unload has started is left alone", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		queued := stubInstance(apitypes.InstanceQueued)
		queued.Replaces = &apitypes.InstanceReplaces{Instance: "i-old", Model: "demo-old", ModelName: "Old", Unload: apitypes.ReplaceUnloadStarted}
		stub.stopOut = queued
		rec := h.serve(request(http.MethodDelete, path+"?while=queued", withBearer(h.token)))
		wantStatus(t, rec, http.StatusOK)
		if got := decode[apitypes.Instance](t, rec); !reflect.DeepEqual(got, queued) {
			t.Errorf("instance = %+v, want %+v", got, queued)
		}
		if !reflect.DeepEqual(stub.canceled, []string{"i-abcd2345"}) || len(stub.stopped) != 0 {
			t.Errorf("canceled = %q, stopped = %q, want the cancel of i-abcd2345 only", stub.canceled, stub.stopped)
		}
	})
	t.Run("an unknown instance", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.stopErr = &fleet.Error{Code: apitypes.CodeInstanceNotFound, Message: "Spork knows no instance with this ID.",
			Detail: map[string]any{"instance": "i-abcd2345"}}
		rec := h.serve(request(http.MethodDelete, path+"?while=queued", withBearer(h.token)))
		wantError(t, rec, http.StatusNotFound, apitypes.CodeInstanceNotFound)
	})
	t.Run("another value is refused", func(t *testing.T) {
		for _, query := range []string{
			"?while=ready", "?while=", "?while=Queued",
			// A query that cannot be parsed: url.Query would drop the pair.
			"?while=%zz", "?while=queued;", "?while=ready;x=1",
			// A repeated parameter: the first value is not the only one.
			"?while=queued&while=ready",
			// A query that cannot be parsed, with no while in it.
			"?lines=%zz",
		} {
			t.Run(query, func(t *testing.T) {
				h, stub := newFleetHarness(t)
				rec := h.serve(request(http.MethodDelete, path+query, withBearer(h.token)))
				wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
				if len(stub.canceled) != 0 || len(stub.stopped) != 0 {
					t.Errorf("the fleet was called: %d cancels, %d stops", len(stub.canceled), len(stub.stopped))
				}
			})
		}
	})
	t.Run("a well-formed other parameter is a plain stop", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.stopOut = stubInstance(apitypes.InstanceStopping)
		rec := h.serve(request(http.MethodDelete, path+"?other=1", withBearer(h.token)))
		wantStatus(t, rec, http.StatusAccepted)
		if !reflect.DeepEqual(stub.stopped, []string{"i-abcd2345"}) || len(stub.canceled) != 0 {
			t.Errorf("stopped = %q, canceled = %q, want the stop only", stub.stopped, stub.canceled)
		}
	})
	t.Run("the plain route stops", func(t *testing.T) {
		h, stub := newFleetHarness(t)
		stub.stopOut = stubInstance(apitypes.InstanceStopping)
		rec := h.serve(request(http.MethodDelete, path, withBearer(h.token)))
		wantStatus(t, rec, http.StatusAccepted)
		if !reflect.DeepEqual(stub.stopped, []string{"i-abcd2345"}) || len(stub.canceled) != 0 {
			t.Errorf("stopped = %q, canceled = %q, want the stop of i-abcd2345 only", stub.stopped, stub.canceled)
		}
	})
}

func TestInstanceRoutesRefuseAnIDThatIsNoName(t *testing.T) {
	h, stub := newFleetHarness(t)
	for _, target := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/fleet/instances/a%5Cb"},
		{http.MethodDelete, "/api/v1/fleet/instances/%2E%2E"},
		{http.MethodGet, "/api/v1/fleet/instances/a%5Cb/log"},
		{http.MethodGet, "/api/v1/fleet/instances/a%00b/log"},
	} {
		rec := h.serve(request(target.method, target.path, withBearer(h.token)))
		got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
		if got.Detail["part"] != "id" {
			t.Errorf("%s %s: detail = %v, want the part id", target.method, target.path, got.Detail)
		}
	}
	if len(stub.stopped) != 0 || len(stub.logAsked) != 0 {
		t.Errorf("the fleet was called: %d stops, %d log reads", len(stub.stopped), len(stub.logAsked))
	}
}

func TestInstanceLog(t *testing.T) {
	tests := []struct {
		name, query string
		want        int
	}{
		{"the usual number of lines", "", 200},
		{"one line", "?lines=1", 1},
		{"some lines", "?lines=40", 40},
		{"the most lines", "?lines=2000", 2000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newFleetHarness(t)
			stub.logOut = []string{"level=INFO msg=listening", "level=INFO msg=stopped"}
			rec := h.serve(request(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log"+tt.query, withBearer(h.token)))
			wantStatus(t, rec, http.StatusOK)
			if got := decode[apitypes.InstanceLogResponse](t, rec); !reflect.DeepEqual(got.Lines, stub.logOut) {
				t.Errorf("lines = %q, want %q", got.Lines, stub.logOut)
			}
			if want := []logCall{{id: "i-abcd2345", lines: tt.want}}; !reflect.DeepEqual(stub.logAsked, want) {
				t.Errorf("the fleet got %+v, want %+v", stub.logAsked, want)
			}
		})
	}
}

func TestInstanceLogRefusesANumberOfLinesItDoesNotSend(t *testing.T) {
	h, stub := newFleetHarness(t)
	for _, query := range []string{"?lines=0", "?lines=-5", "?lines=2001", "?lines=many", "?lines=", "?lines=1.5", "?lines=99999999999999999999"} {
		rec := h.serve(request(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log"+query, withBearer(h.token)))
		got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
		if got.Detail["parameter"] != "lines" {
			t.Errorf("%s: detail = %v, want the parameter lines", query, got.Detail)
		}
	}
	if len(stub.logAsked) != 0 {
		t.Errorf("the fleet got %d log reads, want none", len(stub.logAsked))
	}
}

func TestInstanceLogIsAListAlsoWhenItIsEmpty(t *testing.T) {
	h, _ := newFleetHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"lines":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestInstanceLogErrors(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.logErr = &fleet.Error{Code: apitypes.CodeInstanceNotFound, Message: "Spork knows no instance with this ID."}
	rec := h.serve(request(http.MethodGet, "/api/v1/fleet/instances/i-nothing2/log", withBearer(h.token)))
	wantError(t, rec, http.StatusNotFound, apitypes.CodeInstanceNotFound)

	stub.logErr = errors.New("read the log: the pretend disk is gone")
	rec = h.serve(request(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log", withBearer(h.token)))
	got := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if strings.Contains(got.Message, "pretend disk") {
		t.Errorf("the message tells the cause: %q", got.Message)
	}
}

func TestFleetPolicy(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.policy = apitypes.FleetPolicy{IdleUnloadMinutes: 15, Pinned: []string{"demo-mirepoix-9b"}}
	rec := h.serve(request(http.MethodGet, "/api/v1/fleet/policy", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.FleetPolicy](t, rec); !reflect.DeepEqual(got, stub.policy) {
		t.Errorf("policy = %+v, want %+v", got, stub.policy)
	}
}

func TestFleetPolicyIsAListAlsoWhenNothingIsPinned(t *testing.T) {
	h, _ := newFleetHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/fleet/policy", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"idle_unload_minutes":0,"pinned":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestFleetPolicyPut(t *testing.T) {
	h, stub := newFleetHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/fleet/policy", withBearer(h.token),
		withJSON(`{"idle_unload_minutes":30,"pinned":["demo-mirepoix-9b"]}`)))
	wantStatus(t, rec, http.StatusOK)
	want := apitypes.FleetPolicy{IdleUnloadMinutes: 30, Pinned: []string{"demo-mirepoix-9b"}}
	if len(stub.policySet) != 1 || !reflect.DeepEqual(stub.policySet[0], want) {
		t.Errorf("the fleet got %+v, want one change to %+v", stub.policySet, want)
	}
	if got := decode[apitypes.FleetPolicy](t, rec); !reflect.DeepEqual(got, want) {
		t.Errorf("answer = %+v, want %+v", got, want)
	}
}

func TestFleetPolicyPutPassesTheErrorOfTheFleet(t *testing.T) {
	h, stub := newFleetHarness(t)
	stub.policyErr = &fleet.Error{
		Code:    apitypes.CodeInvalidRequest,
		Message: "The idle time must be a whole number of minutes from 0 to 1440. 0 turns idle unload off.",
		Detail:  map[string]any{"field": "idle_unload_minutes"},
	}
	rec := h.serve(request(http.MethodPut, "/api/v1/fleet/policy", withBearer(h.token),
		withJSON(`{"idle_unload_minutes":5000,"pinned":[]}`)))
	got := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if got.Detail["field"] != "idle_unload_minutes" {
		t.Errorf("detail = %v, want the field idle_unload_minutes", got.Detail)
	}
}

func TestFleetPolicyPutRefusesAFieldItDoesNotKnow(t *testing.T) {
	h, stub := newFleetHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/fleet/policy", withBearer(h.token), withJSON(`{"idle_minutes":5}`)))
	wantStatus(t, rec, http.StatusBadRequest)
	if len(stub.policySet) != 0 {
		t.Errorf("the fleet got %d changes, want none", len(stub.policySet))
	}
}

// TestStartInstanceTakesARecipeOrOptions checks that a start names a recipe
// or launch settings, not both, and that a recipe reaches the fleet.
func TestStartInstanceTakesARecipeOrOptions(t *testing.T) {
	h, stub := newFleetHarness(t)
	both := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-mirepoix-9b","recipe":"long","options":{"context":4096}}`)))
	wantStatus(t, both, http.StatusBadRequest)
	if !strings.Contains(both.Body.String(), `"invalid_request"`) || !strings.Contains(both.Body.String(), `"recipe"`) {
		t.Errorf("body = %s, want invalid_request about the field recipe", both.Body.String())
	}
	if len(stub.started) != 0 {
		t.Errorf("the fleet got %+v, want no start", stub.started)
	}

	stub.startOut = stubInstance(apitypes.InstanceStarting)
	rec := h.serve(request(http.MethodPost, "/api/v1/fleet/instances", withBearer(h.token),
		withJSON(`{"model":"demo-mirepoix-9b","recipe":"long"}`)))
	wantStatus(t, rec, http.StatusAccepted)
	want := []fleet.StartRequest{{Model: "demo-mirepoix-9b", Recipe: "long"}}
	if !reflect.DeepEqual(stub.started, want) {
		t.Errorf("the fleet got %+v, want %+v", stub.started, want)
	}
}
