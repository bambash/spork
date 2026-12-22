package gateway_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// testEngineNames are the names of the engines in the tests. The engine
// "slowengine" is invented.
var testEngineNames = map[string]string{"fake": "Fake engine", "slowengine": "Slow engine"}

// modelOther is a model of an engine whose models do not load on demand in
// these tests.
var modelOther = gateway.Model{ID: "lib/other-9b", Name: "other-9b", Engine: "slowengine", Format: "gguf", ContextLength: 2048}

// demandFor builds a Demand over the fleet with the options of demandRig.
func demandFor(t *testing.T, f *fakeFleet) *gateway.Demand {
	t.Helper()
	d, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet: f, Enabled: true, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: []string{"fake"}, EngineNames: testEngineNames,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	return d
}

// keyedRig starts a gateway over the Demand with an API key of each scope,
// and returns the values of the keys.
func keyedRig(t *testing.T, d *gateway.Demand) (r *rig, inference, models string) {
	t.Helper()
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	_, inference = mustCreate(t, k, "inference", gateway.ScopeInference)
	_, models = mustCreate(t, k, "models", gateway.ScopeInferenceModels)
	r = newRig(t, nil, func(o *gateway.Options) { o.Targets = d; o.Keys = k })
	return r, inference, models
}

// bodyFor returns a request body for the path: the Anthropic shape for
// /v1/messages, the OpenAI shape otherwise.
func bodyFor(path, model string, stream bool) string {
	if strings.HasPrefix(path, "/v1/messages") {
		return messagesBody(model, stream, 4)
	}
	return chatBody(model, stream, 4)
}

// wantNotOnDemand checks the answer to a request for a model that the
// gateway does not load on demand: 409 as JSON at once, no Retry-After, and
// a message that holds says and the next step.
func wantNotOnDemand(t *testing.T, resp *http.Response, body, path, says string) {
	t.Helper()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("%s: status %d, want 409: %s", path, resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s: Content-Type = %q, want application/json: nothing waits", path, ct)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		t.Errorf("%s: Retry-After = %q, want none", path, ra)
	}
	var message string
	if strings.HasPrefix(path, "/v1/messages") {
		var typ string
		message, typ = anthropicError(t, body)
		if typ != "invalid_request_error" {
			t.Errorf("%s: type = %q, want invalid_request_error", path, typ)
		}
	} else {
		var code string
		message, _, code = openAIError(t, body)
		if code != "model_not_on_demand" {
			t.Errorf("%s: code = %q, want model_not_on_demand", path, code)
		}
	}
	for _, part := range []string{says, "Load the model in the Spork workbench, then send the request again."} {
		if !strings.Contains(message, part) {
			t.Errorf("%s: message = %q, want it to hold %q", path, message, part)
		}
	}
}

// idsIn returns the IDs of the entries of a GET /v1/models answer, sorted
// as the gateway sorts them.
func idsIn(t *testing.T, body string) []string {
	t.Helper()
	var list struct {
		Data []modelEntry `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode the model list %q: %v", body, err)
	}
	ids := []string{}
	for _, e := range list.Data {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestAModelOfAnotherEngineIsAnsweredAtOnce(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, stream := range []bool{false, true} {
			resp, body := r.send(http.MethodPost, path, bodyFor(path, "other-9b", stream))
			wantNotOnDemand(t, resp, body, path, "it loads only models of Fake engine that way.")
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := gateway.Waiting(d); n != 0 {
		t.Errorf("%d requests wait for a load, want none", n)
	}
	if n := len(f.engines[modelOther.ID].Requests()); n != 0 {
		t.Errorf("the engine of other-9b saw %d requests, want none", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200", st.StatusCode)
	}
}

func TestAModelOfAnAllowedEngineLoadsAsBefore(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.freeAll()
	f.run(modelOther.ID, "inst-other")
	r, _ := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("beta: status %d, want 200", st.StatusCode)
	}
	// A load on demand unloads the model that runs, of any engine.
	if swaps, stopped := f.counts(); swaps != 1 || !slices.Equal(stopped, []string{"inst-other"}) {
		t.Errorf("swaps %d, stopped %v; want 1 swap and inst-other stopped", swaps, stopped)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 1 {
		t.Errorf("the beta engine saw %d requests, want 1", n)
	}
}

func TestALoadedModelOfAnotherEngineAnswers(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelOther)
	f.freeAll()
	f.run(modelOther.ID, "inst-other")
	r, _ := demandRig(t, f)

	for _, name := range []string{"other-9b", "lib/other-9b"} {
		if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, false, 4)); st.StatusCode != http.StatusOK {
			t.Errorf("model %s: status %d, want 200", name, st.StatusCode)
		}
	}
	if st, _ := r.send(http.MethodPost, "/v1/messages", messagesBody("other-9b", true, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("Anthropic stream: status %d, want 200", st.StatusCode)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}
	if n := len(f.engines[modelOther.ID].Requests()); n != 3 {
		t.Errorf("the engine of other-9b saw %d requests, want 3", n)
	}
}

func TestAnEmptyListLoadsNoModelOnDemand(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f, func(o *gateway.DemandOptions) { o.OnDemandEngines = nil })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	wantNotOnDemand(t, resp, body, "/v1/chat/completions", "Spork loads no model on demand.")
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	_, list := r.send(http.MethodGet, "/v1/models", "")
	if got := idsIn(t, list); !slices.Equal(got, []string{"alpha-7b"}) {
		t.Errorf("the model list = %v, want only the loaded alpha-7b", got)
	}
}

func TestTheModelListHoldsTheLoadedModelAndTheModelsOnDemand(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.run(modelOther.ID, "inst-other")
	r, d := demandRig(t, f)

	_, got, _ := listModels(t, r)
	want := []modelEntry{
		{ID: "alpha-7b", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "fake", ContextLength: 4096},
		{ID: "beta-3b", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "fake", ContextLength: 8192},
		{ID: "other-9b", Object: "model", OwnedBy: "spork", State: "loaded", Engine: "slowengine", Format: "gguf", ContextLength: 2048},
	}
	if !slices.Equal(got, want) {
		t.Errorf("model list = %+v, want %+v", got, want)
	}

	f.run(modelAlpha.ID, "inst-alpha")
	_, list := r.send(http.MethodGet, "/v1/models", "")
	if ids := idsIn(t, list); !slices.Equal(ids, []string{"alpha-7b", "beta-3b"}) {
		t.Errorf("with alpha loaded the model list = %v, want alpha-7b and beta-3b", ids)
	}

	// A change of the list holds at once, for the list and for a request.
	d.SetOnDemandEngines([]string{"slowengine"})
	_, list = r.send(http.MethodGet, "/v1/models", "")
	if ids := idsIn(t, list); !slices.Equal(ids, []string{"alpha-7b", "other-9b"}) {
		t.Errorf("after the change the model list = %v, want alpha-7b and other-9b", ids)
	}
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	wantNotOnDemand(t, resp, body, "/v1/chat/completions", "it loads only models of Slow engine that way.")
}

func TestTheModelListPerScope(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.run(modelAlpha.ID, "inst-alpha")
	r, inference, models := keyedRig(t, demandFor(t, f))

	resp, body := r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+inference)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("inference key: status %d, want 403 as before", resp.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "key_scope" {
		t.Errorf("inference key: code %q, want key_scope", code)
	}
	resp, body = r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+models)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inference+models key: status %d, want 200", resp.StatusCode)
	}
	if ids := idsIn(t, body); !slices.Equal(ids, []string{"alpha-7b", "beta-3b"}) {
		t.Errorf("inference+models key: the model list = %v, want alpha-7b and beta-3b", ids)
	}
}

func TestTheEngineCheckComesBeforeTheScopeAndTheRecordOfAFailedLoad(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, inference, models := keyedRig(t, demandFor(t, f))
	const path = "/v1/chat/completions"
	says := "it loads only models of Fake engine that way."

	resp, body := r.send(http.MethodPost, path, chatBody("other-9b", false, 4), "Authorization", "Bearer "+inference)
	wantNotOnDemand(t, resp, body, path, says)
	// A model that loads on demand still needs the scope.
	resp, _ = r.send(http.MethodPost, path, chatBody("beta-3b", false, 4), "Authorization", "Bearer "+inference)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("inference key, beta: status %d, want 403", resp.StatusCode)
	}

	// The fleet remembers a failed load of every model.
	f.change(func(f *fakeFleet) {
		f.checkErr = &gateway.LoadFailure{Class: "refused_setting", Code: "engine_exited", Marked: true}
	})
	resp, body = r.send(http.MethodPost, path, chatBody("other-9b", true, 4), "Authorization", "Bearer "+models)
	wantNotOnDemand(t, resp, body, path, says)
	resp, body = r.send(http.MethodPost, path, chatBody("beta-3b", false, 4), "Authorization", "Bearer "+models)
	if _, _, code := openAIError(t, body); resp.StatusCode != http.StatusServiceUnavailable || code != "model_load_failed" {
		t.Errorf("beta with a failed load: status %d, code %q; want 503 model_load_failed", resp.StatusCode, code)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

func TestARequestWaitsForAWorkbenchLoadOfAModelOfAnotherEngine(t *testing.T) {
	gate := make(chan struct{})
	f := newFakeFleet(t, modelAlpha, modelOther)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	f.startLoad(modelOther.ID, "inst-workbench")
	r, _ := demandRig(t, f)

	done := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("other-9b", false, 4))
		done <- status
	}()
	select {
	case status := <-done:
		t.Fatalf("the request got %d while the load runs, want it to wait", status)
	case <-time.After(50 * time.Millisecond):
	}
	close(gate)
	if status := <-done; status != http.StatusOK {
		t.Errorf("status %d after the load, want 200", status)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none: the gateway only waited", swaps, stopped)
	}
	if n := len(f.engines[modelOther.ID].Requests()); n != 1 {
		t.Errorf("the engine of other-9b saw %d requests, want 1", n)
	}
}

// A model of another engine that becomes ready between the first look at
// the targets and the check for a workbench load is served, not refused.
func TestAModelThatBecomesReadyDuringTheCheckIsServed(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelOther)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)
	// The model becomes ready as the gateway asks for a load in progress,
	// and no load is in progress then.
	f.change(func(f *fakeFleet) {
		f.onLoading = func() { f.run(modelOther.ID, "inst-late") }
	})

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("other-9b", false, 4))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", resp.StatusCode, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

// drainOfAlpha is the situation of the tests of the keys during a drain: alpha
// runs a stream that a swap must wait for, and a request for beta, with the key
// that may load, has started the swap that drains alpha.
type drainOfAlpha struct {
	r         *rig
	d         *gateway.Demand
	f         *fakeFleet
	clk       *drainClock
	release   func()
	inference string
	models    string
	alphaDone chan gotAnswer
	betaDone  chan gotAnswer
}

// startDrainOfAlpha builds the rig with the drain clock and waits until the
// drain holds alpha. The drain is released by the test or by its cleanup.
func startDrainOfAlpha(t *testing.T) drainOfAlpha {
	t.Helper()
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	clk, release := newDrainClock(t)
	_, d := demandRig(t, f, func(o *gateway.DemandOptions) {
		o.Clock = clk
		o.Poll = drainPoll
		o.DrainWait = time.Hour
	})
	r, inference, models := keyedRig(t, d)
	// The rig built last shuts down first. Its cleanup must come after the
	// release, or a failed test waits for a drain that nothing releases.
	t.Cleanup(release)
	s := drainOfAlpha{r: r, d: d, f: f, clk: clk, release: release, inference: inference, models: models}

	s.alphaDone = postAsync(t, r.base+"/v1/chat/completions", models, chatBody("alpha-7b", true, 4))
	gatewaytest.Eventually(t, "the alpha stream is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })
	s.betaDone = postAsync(t, r.base+"/v1/chat/completions", models, chatBody("beta-3b", false, 4))
	receive(t, clk.entered, "the swap drains alpha")
	return s
}

// TestTheModelThatDrainsIsBusyForAKeyThatMayNotLoad: while a swap drains the
// model, a key of the scope inference gets 503 model_busy for it, and nothing
// that was in flight is lost.
func TestTheModelThatDrainsIsBusyForAKeyThatMayNotLoad(t *testing.T) {
	s := startDrainOfAlpha(t)

	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, stream := range []bool{false, true} {
			resp, body := s.r.send(http.MethodPost, path, bodyFor(path, "alpha-7b", stream), "Authorization", "Bearer "+s.inference)
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("%s stream=%v: status %d, want 503: %s", path, stream, resp.StatusCode, body)
			}
			if !strings.Contains(body, `"model_busy"`) {
				t.Errorf("%s stream=%v: the body does not hold model_busy: %s", path, stream, body)
			}
			if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("%s stream=%v: Content-Type = %q, want application/json", path, stream, ct)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "10" {
				t.Errorf("%s stream=%v: Retry-After = %q, want %s", path, stream, ra, "10")
			}
		}
	}

	resp, body := s.r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4), "Authorization", "Bearer "+s.inference)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("beta with inference: status %d, want 403: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "key_scope" {
		t.Errorf("beta with inference: code %q, want key_scope", code)
	}

	resp, body = s.r.send(http.MethodPost, "/v1/chat/completions", chatBody("other-9b", false, 4), "Authorization", "Bearer "+s.inference)
	wantNotOnDemand(t, resp, body, "/v1/chat/completions", "it loads only models of Fake engine that way.")

	resp, body = s.r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("alpha without a key: status %d, want 401: %s", resp.StatusCode, body)
	}

	if swaps, _ := s.f.counts(); swaps != 0 {
		t.Errorf("%d swaps while the drain holds, want none", swaps)
	}
	if n := s.d.InFlight("inst-alpha"); n != 1 {
		t.Errorf("in flight for inst-alpha = %d, want 1: the stream still runs", n)
	}

	s.f.engines[modelAlpha.ID].Clock.Free()
	s.release()
	if got := receive(t, s.alphaDone, "the alpha stream"); got.status != http.StatusOK {
		t.Errorf("alpha stream: status %d, want 200: %s", got.status, got.body)
	}
	if got := receive(t, s.betaDone, "the beta request"); got.status != http.StatusOK {
		t.Errorf("beta request with the key that may load: status %d, want 200: %s", got.status, got.body)
	}
}

// TestAKeyThatMayLoadStillWaitsForTheModelThatDrains: a key that may load keeps
// the wait of the model that drains, as before.
func TestAKeyThatMayLoadStillWaitsForTheModelThatDrains(t *testing.T) {
	s := startDrainOfAlpha(t)

	again := postAsync(t, s.r.base+"/v1/chat/completions", s.models, chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "both requests wait for the load", func() bool { return gateway.Waiting(s.d) == 2 })

	s.f.engines[modelAlpha.ID].Clock.Free()
	s.release()
	if got := receive(t, again, "the alpha request with the key that may load"); got.status != http.StatusOK {
		t.Errorf("alpha with the key that may load: status %d, want 200: %s", got.status, got.body)
	}
	gatewaytest.Eventually(t, "two swaps", func() bool {
		swaps, _ := s.f.counts()
		return swaps == 2
	})
	if got := receive(t, s.alphaDone, "the alpha stream"); got.status != http.StatusOK {
		t.Errorf("alpha stream: status %d, want 200: %s", got.status, got.body)
	}
	// The second swap can take beta away before the beta request reaches it,
	// and then that request gets model_busy. The test does not check it.
	receive(t, s.betaDone, "the beta request")
}
