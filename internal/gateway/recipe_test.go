package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// recipeDemand returns a Demand over the fake fleet with the load on demand
// setting and the engines that load on demand of the case.
func recipeDemand(t *testing.T, f *fakeFleet, enabled bool, onDemand []string) *gateway.Demand {
	t.Helper()
	d, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet: f, Enabled: enabled, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: onDemand, EngineNames: testEngineNames,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	return d
}

// listedEntry returns the entry of the model list for the model ID, and the
// whole list body.
func listedEntry(t *testing.T, r *rig, auth []string, id string) (map[string]any, bool, string) {
	t.Helper()
	resp, body := r.send(http.MethodGet, "/v1/models", "", auth...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models: status %d: %s", resp.StatusCode, body)
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode the model list: %v", err)
	}
	for _, e := range list.Data {
		if e["id"] == id {
			return e, true, body
		}
	}
	return nil, false, body
}

// TestARecipeAnswerFollowsWhetherTheRequestReachesTheModel checks the rule of
// D1440-3. A request can reach a model when the model is loaded, when a load
// of it runs while load on demand is on, or when load on demand can load it.
// For a model that a request can reach, an unknown recipe gets
// recipe_not_found. For any other model, a name with a recipe gets the same
// answer as the plain name. Each case runs for a key of each scope.
func TestARecipeAnswerFollowsWhetherTheRequestReachesTheModel(t *testing.T) {
	unsupported := modelAlpha
	unsupported.Unsupported = true
	cases := []struct {
		name     string
		model    gateway.Model
		enabled  bool
		onDemand []string
		// loaded is the recipe of a loaded instance of the model, or nil.
		loaded    *string
		reachable bool
		listed    bool
		readyErr  error
	}{
		{name: "nothing loaded and load on demand off", model: modelAlpha, enabled: false, onDemand: []string{"fake"}},
		{name: "engine not on demand", model: modelAlpha, enabled: true, onDemand: nil},
		{name: "load on demand on and nothing loaded", model: modelAlpha, enabled: true, onDemand: []string{"fake"}, reachable: true, listed: true},
		{name: "loaded with the recipe", model: modelAlpha, enabled: true, onDemand: []string{"fake"}, loaded: ptr("known"), reachable: true, listed: true},
		{name: "loaded without a recipe", model: modelAlpha, enabled: true, onDemand: []string{"fake"}, loaded: ptr(""), reachable: true, listed: true},
		{name: "loaded without a recipe and load on demand off", model: modelAlpha, enabled: false, onDemand: []string{"fake"}, loaded: ptr(""), reachable: true, listed: true},
		{name: "unsupported and nothing loaded", model: unsupported, enabled: true, onDemand: []string{"fake"}, readyErr: errors.New("the engine copy cannot load the model")},
		{name: "unsupported and loaded", model: unsupported, enabled: true, onDemand: []string{"fake"}, loaded: ptr(""), reachable: true, listed: true},
	}
	for _, tc := range cases {
		for _, scope := range []string{"inference", "models"} {
			t.Run(tc.name+" / "+scope, func(t *testing.T) {
				f := newFakeFleet(t, tc.model, modelBeta)
				f.freeAll()
				f.recipes = map[string][]string{tc.model.ID: {"known"}}
				f.readyErr = tc.readyErr
				if tc.loaded != nil {
					f.runRecipe(tc.model.ID, *tc.loaded, "inst-model")
				}
				r, inference, models := keyedRig(t, recipeDemand(t, f, tc.enabled, tc.onDemand))
				key := models
				if scope == "inference" {
					key = inference
				}
				auth := []string{"Authorization", "Bearer " + key}
				// Whether the model list shows the model is the same for both
				// scopes. The key with the scope inference+models decides it.
				served := tc.model.Name
				_, listed, listBody := listedEntry(t, r, []string{"Authorization", "Bearer " + models}, served)
				if listed != tc.listed {
					t.Fatalf("the list shows %s: %v, want %v: %s", served, listed, tc.listed, listBody)
				}
				answer := func(model string) (int, string) {
					resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), auth...)
					return resp.StatusCode, body
				}
				if !tc.reachable {
					ps, pb := answer(served)
					for _, name := range []string{served + ":known", served + ":unknown"} {
						if s, b := answer(name); s != ps || b != pb {
							t.Errorf("%s: %d %s, want the answer of the plain name: %d %s", name, s, b, ps, pb)
						}
					}
					if f.hasRecipeCalls != 0 {
						t.Errorf("HasRecipe was called %d times for a model that the request cannot reach", f.hasRecipeCalls)
					}
					return
				}
				status, body := answer(served + ":unknown")
				if _, _, code := openAIError(t, body); status != http.StatusNotFound || code != "recipe_not_found" {
					t.Errorf("unknown recipe: %d %s, want 404 recipe_not_found", status, body)
				}
				if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
					t.Errorf("an unknown recipe swapped %d times and stopped %v, want nothing", swaps, stopped)
				}
				if tc.loaded != nil && *tc.loaded == "known" {
					if s, _ := answer(served + ":known"); s != http.StatusOK {
						t.Errorf("the known recipe of the loaded model: status %d, want 200", s)
					}
				}
			})
		}
	}
}

// ptr returns a pointer to the text.
func ptr(s string) *string { return &s }

// TestALoadUnderWayOfAnEngineNotOnDemand checks a load that the workbench
// started for a model whose engine does not load on demand. The model counts
// as reachable: an unknown recipe gets recipe_not_found, and the plain name
// waits for the load and gets the reply. A recipe that is not the one that
// loads gets the answer of a model that cannot load: 409 model_not_on_demand.
// The plain name of a key of the scope inference gets 403, as it does today.
func TestALoadUnderWayOfAnEngineNotOnDemand(t *testing.T) {
	delta := gateway.Model{ID: "lib/delta", Name: "delta-2b", Engine: "other", Format: "fake", ContextLength: 4096}
	for _, scope := range []string{"models", "inference"} {
		send := func(model string) (int, string) {
			f := newFakeFleet(t, delta)
			f.freeAll()
			f.recipes = map[string][]string{delta.ID: {"known"}}
			f.startLoad(delta.ID, "inst-delta")
			r, inference, models := keyedRig(t, recipeDemand(t, f, true, []string{"fake"}))
			key := models
			if scope == "inference" {
				key = inference
			}
			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Authorization", "Bearer "+key)
			return resp.StatusCode, body
		}
		if s, b := send("delta-2b:unknown"); s != http.StatusNotFound || !strings.Contains(b, "recipe_not_found") {
			t.Errorf("%s: unknown recipe during a load: %d %s, want 404 recipe_not_found", scope, s, b)
		}
		if s, b := send("delta-2b:known"); s != http.StatusConflict || !strings.Contains(b, "model_not_on_demand") {
			t.Errorf("%s: known recipe during a load of another recipe: %d %s, want 409 model_not_on_demand", scope, s, b)
		}
		s, b := send("delta-2b")
		if scope == "models" && s != http.StatusOK {
			t.Errorf("models: plain name during a load: %d %s, want 200 after the wait", s, b)
		}
		if scope == "inference" && s != http.StatusForbidden {
			t.Errorf("inference: plain name during a load: %d %s, want 403 as today", s, b)
		}
	}
}

// TestASplitNameUsesTheRuleOfItsFirstPart checks that the first part of a
// split name resolves by the rule of the names of items 2 to 5, not by the
// served name of a loaded instance. With two models that share the served
// name same, and one of them loaded, same answers and same:long gets 409
// model_ambiguous.
func TestASplitNameUsesTheRuleOfItsFirstPart(t *testing.T) {
	twinA := gateway.Model{ID: "lib/same-a", Name: "same", Engine: "fake", Format: "gguf"}
	twinB := gateway.Model{ID: "lib/same-b", Name: "same", Engine: "fake", Format: "gguf"}
	f := newFakeFleet(t, twinA, twinB)
	f.freeAll()
	f.run(twinA.ID, "inst-a")
	r, _ := demandRig(t, f)

	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("same: status %d: %s", st.StatusCode, body)
	}
	st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same:long", false, 4))
	if _, _, code := openAIError(t, body); st.StatusCode != http.StatusConflict || code != "model_ambiguous" {
		t.Errorf("same:long: %d %s, want 409 model_ambiguous", st.StatusCode, body)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps for the ambiguous name, want none", swaps)
	}
}

// TestTheListKeepsTheKeysOfAnEntryWithoutRecipes compares the whole set of keys
// of an entry for a loaded model without a recipe and for a model that is not
// loaded and has no recipes. The sets are those of the model list of main: a
// model without recipes has no recipes key and no recipe key.
func TestTheListKeepsTheKeysOfAnEntryWithoutRecipes(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)

	want := []string{"architecture", "context_length", "context_window", "created", "engine", "format", "id", "object", "owned_by", "state", "top_provider"}
	for _, tc := range []struct{ id, state string }{{"alpha-7b", "loaded"}, {"beta-3b", "not_loaded"}} {
		entry, ok, body := listedEntry(t, r, nil, tc.id)
		if !ok {
			t.Fatalf("%s is not in the list: %s", tc.id, body)
		}
		var keys []string
		for k := range entry {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, want) {
			t.Errorf("%s: keys %v, want %v", tc.id, keys, want)
		}
		if entry["state"] != tc.state {
			t.Errorf("%s: state %v, want %s", tc.id, entry["state"], tc.state)
		}
	}
}

// TestAStartWithARecipeLoadsTheModelWithIt checks a request for a recipe of a
// model that is not loaded: the model loads with the recipe, and a plain
// request later takes it as it is loaded without a reload.
func TestAStartWithARecipeLoadsTheModelWithIt(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
	r, _ := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b:known", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("alpha with the recipe: status %d, want 200", st.StatusCode)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Fatalf("%d swaps, want 1", swaps)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("plain alpha after the recipe: status %d, want 200", st.StatusCode)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b:known", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("alpha with the recipe again: status %d, want 200", st.StatusCode)
	}
	if swaps, stopped := f.counts(); swaps != 1 || len(stopped) != 0 {
		t.Errorf("after the requests: %d swaps and stopped %v; want one swap and no stop", swaps, stopped)
	}
}

// TestASwapToAnotherRecipeOfTheLoadedModel checks that a request for a recipe
// the loaded model does not have swaps the instance: the old one stops and
// the model loads with the recipe.
func TestASwapToAnotherRecipeOfTheLoadedModel(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
	f.runRecipe(modelAlpha.ID, "", "inst-plain")
	r, _ := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b:known", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("alpha with the recipe: status %d, want 200", st.StatusCode)
	}
	swaps, stopped := f.counts()
	if swaps != 1 || len(stopped) != 1 || stopped[0] != "inst-plain" {
		t.Errorf("swaps %d, stopped %v; want one swap that stops inst-plain", swaps, stopped)
	}
}

// TestTheLongNameReachesNoStoreOrLog checks a name over the limit of the model
// field: the text is not split, HasRecipe is never called, and the log holds
// none of it. A recipe name over the length of a recipe is refused before the
// store is asked.
func TestTheLongNameReachesNoStoreOrLog(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
	f.runRecipe(modelAlpha.ID, "", "inst-alpha")
	r, _ := demandRig(t, f)

	long := strings.Repeat("a", 10000)
	st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b:"+long, false, 4))
	if st.StatusCode != http.StatusNotFound {
		t.Fatalf("long recipe: status %d: %s", st.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "model_not_found" {
		t.Errorf("long recipe: code %q, want model_not_found", code)
	}
	if f.hasRecipeCalls != 0 {
		t.Errorf("HasRecipe was called %d times for a long name", f.hasRecipeCalls)
	}

	mid := strings.Repeat("a", 40)
	st, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b:"+mid, false, 4))
	if _, _, code := openAIError(t, body); st.StatusCode != http.StatusNotFound || code != "recipe_not_found" {
		t.Errorf("a recipe name of 40 bytes: %d %s, want 404 recipe_not_found", st.StatusCode, body)
	}
	if f.hasRecipeCalls != 0 {
		t.Errorf("HasRecipe was called %d times for a name that is no recipe name", f.hasRecipeCalls)
	}
	if logged := r.logs.String(); strings.Contains(logged, long) || strings.Contains(logged, mid) {
		t.Errorf("the log holds a recipe name")
	}
}

// TestAProviderPrefixIsNotStripped checks that a name with a prefix before
// the model is not split into a model and a recipe that it does not name.
func TestAProviderPrefixIsNotStripped(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
	f.runRecipe(modelAlpha.ID, "", "inst-alpha")
	r, _ := demandRig(t, f)

	st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("provider/alpha-7b:known", false, 4))
	if _, _, code := openAIError(t, body); st.StatusCode != http.StatusNotFound || code != "model_not_found" {
		t.Errorf("provider prefix: %d %s, want 404 model_not_found", st.StatusCode, body)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps for a name with a prefix, want none", swaps)
	}
}

// TestAWholeNameWinsOverARecipe checks that a model whose ID holds a colon
// keeps its name: the whole text is tried first, and a recipe is split off only
// when the whole text names no model.
func TestAWholeNameWinsOverARecipe(t *testing.T) {
	colon := gateway.Model{ID: "org/x:7b", Name: "x-7b", Engine: "fake", Format: "fake"}
	f := newFakeFleet(t, colon)
	f.freeAll()
	f.recipes = map[string][]string{colon.ID: {"long"}}
	r, _ := demandRig(t, f)

	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("org/x:7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("the model ID with a colon: status %d: %s", st.StatusCode, body)
	}
	if f.hasRecipeCalls != 0 {
		t.Errorf("HasRecipe was called %d times for a name that names a model", f.hasRecipeCalls)
	}
	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("org/x:7b:long", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("the ID with a recipe: status %d: %s", st.StatusCode, body)
	}
	if f.hasRecipeCalls != 1 {
		t.Errorf("HasRecipe was called %d times, want 1", f.hasRecipeCalls)
	}
}

// TestTheListNamesTheRecipesOfAModelOnly checks that a model without recipes
// gets no recipe key in the list, and that a model with recipes names them.
func TestTheListNamesTheRecipesOfAModelOnly(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
	f.runRecipe(modelAlpha.ID, "known", "inst-alpha")
	r, _ := demandRig(t, f)
	auth := []string{"Authorization", "Bearer " + gatewaytest.Key}

	alpha, ok, body := listedEntry(t, r, auth, "alpha-7b")
	if !ok {
		t.Fatalf("alpha-7b is not in the list: %s", body)
	}
	if got, _ := alpha["recipes"].([]any); len(got) != 1 || got[0] != "known" {
		t.Errorf("alpha-7b recipes = %v, want [known]", alpha["recipes"])
	}
	if alpha["recipe"] != "known" {
		t.Errorf("alpha-7b recipe = %v, want known", alpha["recipe"])
	}
	beta, ok, body := listedEntry(t, r, auth, "beta-3b")
	if !ok {
		t.Fatalf("beta-3b is not in the list: %s", body)
	}
	for _, key := range []string{"recipes", "recipe"} {
		if _, has := beta[key]; has {
			t.Errorf("beta-3b has the key %q, want none: a model without recipes is listed as before", key)
		}
	}
}

// TestAFailedRecipeIsNoAnswerForThePlainName checks that the failure of a
// load of one recipe is no answer for a request that waits for the same model
// with no recipe: that request starts its own load, and gets the model.
func TestAFailedRecipeIsNoAnswerForThePlainName(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"long"}}
	f.failGate = make(chan struct{})
	f.failRecipe = "long"
	f.readyErr = errors.New("the engine failed")
	r, d := demandRig(t, f)

	longDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b:long", false, 4))
		longDone <- status
	}()
	gatewaytest.Eventually(t, "the recipe load runs", func() bool { return gateway.Waiting(d) == 1 })

	plainDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", false, 4))
		plainDone <- status
	}()
	gatewaytest.Eventually(t, "the plain request waits for the recipe load", func() bool { return gateway.Waiting(d) == 2 })

	close(f.failGate)
	if status := <-longDone; status != http.StatusServiceUnavailable {
		t.Errorf("the failed recipe: status %d, want 503", status)
	}
	if status := <-plainDone; status != http.StatusOK {
		t.Errorf("the plain request: status %d, want 200 from its own load", status)
	}
	if swaps, _ := f.counts(); swaps != 2 {
		t.Errorf("%d swaps, want 2: the recipe load and the plain load", swaps)
	}
}

// TestTwoRecipesAtTheSameTime checks three requests that wait for one load:
// a recipe a, a recipe b, and the plain name. The plain request is served by
// a, which the load made ready, and then b loads. The swap for b waits until
// the plain request has its answer, so the order does not depend on timing.
func TestTwoRecipesAtTheSameTime(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.freeAll()
	f.recipes = map[string][]string{modelAlpha.ID: {"a", "b"}}
	f.gate = make(chan struct{})
	release := make(chan struct{})
	f.onPrepare = func() { <-release }
	r, d := demandRig(t, f)

	post := func(model string) chan int {
		done := make(chan int, 1)
		go func() {
			status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody(model, false, 4))
			done <- status
		}()
		return done
	}
	aDone := post("alpha-7b:a")
	gatewaytest.Eventually(t, "the load of a runs", func() bool { return gateway.Waiting(d) == 1 })
	bDone := post("alpha-7b:b")
	gatewaytest.Eventually(t, "the request for b waits", func() bool { return gateway.Waiting(d) == 2 })
	plainDone := post("alpha-7b")
	gatewaytest.Eventually(t, "the plain request waits", func() bool { return gateway.Waiting(d) == 3 })

	close(f.gate)
	if status := <-aDone; status != http.StatusOK {
		t.Errorf("recipe a: status %d, want 200", status)
	}
	if status := <-plainDone; status != http.StatusOK {
		t.Errorf("plain request: status %d, want 200 from a", status)
	}
	if swaps, stopped := f.counts(); swaps != 1 || len(stopped) != 0 {
		t.Errorf("before b: %d swaps and stopped %v; want the one load of a and no stop", swaps, stopped)
	}
	close(release)
	if status := <-bDone; status != http.StatusOK {
		t.Errorf("recipe b: status %d, want 200", status)
	}
	swaps, stopped := f.counts()
	if swaps != 2 || !slices.Equal(stopped, []string{"inst-1"}) {
		t.Errorf("swaps %d, stopped %v; want 2 swaps and the instance of a stopped", swaps, stopped)
	}
}

// ruleRig is one fresh state for a swap that the rules refuse or allow.
type ruleRig struct {
	r    *rig
	f    *fakeFleet
	d    *gateway.Demand
	auth []string
}

// TestARecipeKeepsTheRulesOfASwap checks that a request with a recipe meets the
// same rules as the plain name in a swap: the pin, the fit, the scope of the
// key, the engine list, a drain that runs out of time, and a hold. In each
// state the plain name and the recipe get the same status and code, and the
// loaded model stays.
func TestARecipeKeepsTheRulesOfASwap(t *testing.T) {
	loadedBeta := func(t *testing.T, prepare error, change ...func(*gateway.DemandOptions)) ruleRig {
		f := newFakeFleet(t, modelAlpha, modelBeta)
		// Only alpha answers at once: the drain case holds a reply of beta.
		f.engines[modelAlpha.ID].Clock.Free()
		f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
		f.run(modelBeta.ID, "inst-beta")
		f.prepareErr = prepare
		r, d := demandRig(t, f, change...)
		return ruleRig{r: r, f: f, d: d, auth: nil}
	}
	cases := []struct {
		name  string
		build func(t *testing.T) ruleRig
	}{
		{"the pin", func(t *testing.T) ruleRig {
			return loadedBeta(t, &gateway.LoadFailure{Class: "model_pinned", Code: "model_pinned", Marked: true})
		}},
		{"the fit", func(t *testing.T) ruleRig {
			return loadedBeta(t, &gateway.LoadFailure{Class: "model_wont_fit", Code: "model_wont_fit"})
		}},
		{"the scope of the key", func(t *testing.T) ruleRig {
			rr := loadedBeta(t, nil)
			r, inference, _ := keyedRig(t, rr.d)
			return ruleRig{r: r, f: rr.f, d: rr.d, auth: []string{"Authorization", "Bearer " + inference}}
		}},
		{"the engine list", func(t *testing.T) ruleRig {
			return loadedBeta(t, nil, func(o *gateway.DemandOptions) { o.OnDemandEngines = nil })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var answers [2]string
			for i, model := range []string{"alpha-7b", "alpha-7b:known"} {
				rr := tc.build(t)
				resp, body := rr.r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), rr.auth...)
				_, _, code := openAIError(t, body)
				answers[i] = resp.Status + " " + code
				if resp.StatusCode == http.StatusOK {
					t.Errorf("%s: status 200, want the swap refused", model)
				}
				if _, stopped := rr.f.counts(); len(stopped) != 0 {
					t.Errorf("%s: stopped %v, want the loaded model to stay", model, stopped)
				}
			}
			if answers[0] != answers[1] {
				t.Errorf("the plain name gets %q, the recipe gets %q; want the same", answers[0], answers[1])
			}
		})
	}

	t.Run("a drain that runs out of time", func(t *testing.T) {
		rr := loadedBeta(t, nil, func(o *gateway.DemandOptions) { o.DrainWait = 5 * time.Millisecond })
		// A reply of beta holds its drain until beta's engine is freed.
		t.Cleanup(func() { rr.f.engines[modelBeta.ID].Clock.Free() })
		betaDone := make(chan int, 1)
		go func() {
			status, _, _, _ := postJSON(context.Background(), rr.r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
			betaDone <- status
		}()
		gatewaytest.Eventually(t, "the beta reply is in flight", func() bool { return rr.d.InFlight("inst-beta") == 1 })
		for _, model := range []string{"alpha-7b", "alpha-7b:known"} {
			resp, body := rr.r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
			if _, _, code := openAIError(t, body); resp.StatusCode != http.StatusServiceUnavailable || code != "model_busy" {
				t.Errorf("%s: %d %s, want 503 model_busy", model, resp.StatusCode, body)
			}
		}
	})

	t.Run("a hold", func(t *testing.T) {
		rr := loadedBeta(t, nil)
		release := rr.d.Hold("inst-beta")
		t.Cleanup(release)
		for _, model := range []string{"alpha-7b", "alpha-7b:known"} {
			resp, body := rr.r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4))
			if _, _, code := openAIError(t, body); resp.StatusCode != http.StatusServiceUnavailable || code != "model_busy" {
				t.Errorf("%s: %d %s, want 503 model_busy", model, resp.StatusCode, body)
			}
		}
		if swaps, _ := rr.f.counts(); swaps != 0 {
			t.Errorf("%d swaps while the hold stands, want none", swaps)
		}
	})
}

// TestAShortNameOfADrainingModelIsBusy checks the answer for a short name of a
// model that a swap is about to stop, on an engine that does not load on
// demand: model_busy, which a retry gets past, as the docs say.
func TestAShortNameOfADrainingModelIsBusy(t *testing.T) {
	gamma := gateway.Model{ID: "lib/gamma", Name: "gamma-x", Alias: "coder", Engine: "other", Format: "fake"}
	f := newFakeFleet(t, modelAlpha, gamma)
	// Only alpha answers at once: the test holds a reply of gamma.
	f.engines[modelAlpha.ID].Clock.Free()
	f.run(gamma.ID, "inst-gamma")
	r, d := demandRig(t, f)

	// A reply of gamma keeps its engine busy, so the swap for alpha drains it.
	gammaDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("gamma-x", false, 4))
		gammaDone <- status
	}()
	gatewaytest.Eventually(t, "the gamma reply is in flight", func() bool { return d.InFlight("inst-gamma") == 1 })
	alphaDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", false, 4))
		alphaDone <- status
	}()
	gatewaytest.Eventually(t, "the swap drains gamma", func() bool { return gateway.Retiring(d, "inst-gamma") })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("coder", false, 4))
	if _, _, code := openAIError(t, body); resp.StatusCode != http.StatusServiceUnavailable || code != "model_busy" {
		t.Errorf("the short name of the draining model: %d %s, want 503 model_busy", resp.StatusCode, body)
	}
	f.engines[gamma.ID].Clock.Free()
	if status := <-gammaDone; status != http.StatusOK {
		t.Errorf("the reply of gamma: status %d, want 200", status)
	}
	if status := <-alphaDone; status != http.StatusOK {
		t.Errorf("the request for alpha: status %d, want 200", status)
	}
}
