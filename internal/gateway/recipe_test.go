package gateway_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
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

// TestARecipeAnswerShowsNoMoreThanTheList checks the rule of D1440-3: an
// answer about a recipe tells a key nothing that the model list does not show
// that key. A model that the list hides gets the same answer for the plain
// name, a known recipe and an unknown one. A model that the list shows gets
// recipe_not_found for an unknown recipe, and its recipes are in the list.
func TestARecipeAnswerShowsNoMoreThanTheList(t *testing.T) {
	cases := []struct {
		name     string
		enabled  bool
		onDemand []string
		loaded   bool
		recipe   string
		shown    bool
	}{
		{"nothing loaded and load on demand off", false, []string{"fake"}, false, "", false},
		{"engine not on demand", true, nil, false, "", false},
		{"load on demand on and nothing loaded", true, []string{"fake"}, false, "", true},
		{"loaded with the recipe", true, []string{"fake"}, true, "known", true},
		{"loaded without a recipe", true, []string{"fake"}, true, "", true},
		{"loaded without a recipe and load on demand off", false, []string{"fake"}, true, "", true},
	}
	for _, tc := range cases {
		for _, scope := range []string{"inference", "models"} {
			t.Run(tc.name+" / "+scope, func(t *testing.T) {
				f := newFakeFleet(t, modelAlpha, modelBeta)
				f.freeAll()
				f.recipes = map[string][]string{modelAlpha.ID: {"known"}}
				if tc.loaded {
					f.runRecipe(modelAlpha.ID, tc.recipe, "inst-alpha")
				}
				r, inference, models := keyedRig(t, recipeDemand(t, f, tc.enabled, tc.onDemand))
				key := models
				if scope == "inference" {
					key = inference
				}
				auth := []string{"Authorization", "Bearer " + key}
				// A key of the scope inference cannot list the models. The
				// model list is the one that a key with the scope inference+models
				// sees, and it decides what a key of either scope may learn.
				_, shown, listBody := listedEntry(t, r, []string{"Authorization", "Bearer " + models}, "alpha-7b")
				if shown != tc.shown {
					t.Fatalf("the list shows alpha-7b: %v, want %v: %s", shown, tc.shown, listBody)
				}
				answer := func(model string) (int, string) {
					resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), auth...)
					return resp.StatusCode, body
				}
				if !shown {
					if strings.Contains(listBody, "recipe") {
						t.Fatalf("the list hides alpha-7b, but its body names a recipe: %s", listBody)
					}
					ps, pb := answer("alpha-7b")
					for _, name := range []string{"alpha-7b:known", "alpha-7b:unknown"} {
						if s, b := answer(name); s != ps || b != pb {
							t.Errorf("%s: %d %s, want the answer of the plain name: %d %s", name, s, b, ps, pb)
						}
					}
					if f.hasRecipeCalls != 0 {
						t.Errorf("HasRecipe was called %d times for a model the list hides", f.hasRecipeCalls)
					}
					return
				}
				if scope == "models" {
					entry, _, _ := listedEntry(t, r, auth, "alpha-7b")
					if got, _ := entry["recipes"].([]any); len(got) != 1 || got[0] != "known" {
						t.Errorf("the entry of alpha-7b has recipes %v, want [known]", entry["recipes"])
					}
				}
				// With load on demand off, a loaded model gives an unknown recipe the
				// answer that a model which cannot load gets: the plain name's.
				want := "recipe_not_found"
				if !tc.enabled {
					want = "model_not_found"
				}
				status, body := answer("alpha-7b:unknown")
				if _, _, code := openAIError(t, body); status != http.StatusNotFound || code != want {
					t.Errorf("unknown recipe: %d %s, want 404 %s", status, body, want)
				}
				if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
					t.Errorf("an unknown recipe swapped %d times and stopped %v, want nothing", swaps, stopped)
				}
				switch {
				case tc.loaded && tc.recipe == "known":
					if s, _ := answer("alpha-7b:known"); s != http.StatusOK {
						t.Errorf("the known recipe of the loaded model: status %d, want 200", s)
					}
				case tc.loaded:
					if s, _ := answer("alpha-7b"); s != http.StatusOK {
						t.Errorf("the plain name of the loaded model: status %d, want 200", s)
					}
				}
				if swaps, _ := f.counts(); swaps != 0 {
					t.Errorf("%d swaps for a request of the loaded model, want none", swaps)
				}
			})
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
