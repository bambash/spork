package daemon

import (
	"net/http"
	"strings"
	"testing"

	apitypes "github.com/bambash/spork/internal/api/apitypes"
)

// TestDemoAClientChoosesARecipe walks through the path of a client: save a
// recipe by the API, send the plain name, send the name with the recipe, send
// the plain name again without a reload, send an unknown recipe, and then send
// a recipe of a pinned model. The demo engine answers each request.
func TestDemoAClientChoosesARecipe(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	a := newControl(t, r)
	base := "http://" + r.info.GatewayAddr
	const model = "demo-mirepoix-9b"

	a.json(http.MethodPut, "/api/v1/models/"+model+"/recipes/long", `{"options":{"load-time":0.1}}`, http.StatusOK, nil)
	plain := func(name string) string {
		return `{"model":"` + name + `","max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`
	}

	// Step 1: the plain name loads the model with its saved settings.
	if status, out := chat(t, base+"/v1/chat/completions", "", plain(model)); status != http.StatusOK {
		t.Fatalf("plain name: status %d: %s", status, out)
	}
	first := waitFleet(t, a, "the plain instance is ready", func(in apitypes.Instance) bool {
		return in.Model == model && in.State == apitypes.InstanceReady && in.Recipe == ""
	})

	// Step 2: the name with the recipe swaps the model to the recipe.
	if status, out := chat(t, base+"/v1/chat/completions", "", plain(model+":long")); status != http.StatusOK {
		t.Fatalf("name with the recipe: status %d: %s", status, out)
	}
	second := waitFleet(t, a, "the instance with the recipe is ready", func(in apitypes.Instance) bool {
		return in.Model == model && in.State == apitypes.InstanceReady && in.Recipe == "long"
	})
	if second.ID == first.ID {
		t.Fatalf("the recipe reused the instance %s", first.ID)
	}

	// Step 3: the plain name takes the model as it is loaded: no reload.
	if status, out := chat(t, base+"/v1/chat/completions", "", plain(model)); status != http.StatusOK {
		t.Fatalf("plain name after the recipe: status %d: %s", status, out)
	}
	if n := countInstances(t, a, model); n != 2 {
		t.Errorf("instances of %s = %d after the plain request, want 2: the plain name must not reload", model, n)
	}

	// Step 4: an unknown recipe gets 404, and the loaded instance stays.
	status, out := chat(t, base+"/v1/chat/completions", "", plain(model+":nosuch"))
	if status != http.StatusNotFound || !strings.Contains(out, `"code":"recipe_not_found"`) {
		t.Errorf("unknown recipe: status %d: %s; want 404 recipe_not_found", status, out)
	}
	if !instanceReady(t, a, second.ID) {
		t.Errorf("the instance %s is not ready after the unknown recipe", second.ID)
	}

	// Step 5: a pinned model is not swapped for another recipe.
	a.json(http.MethodPut, "/api/v1/models/"+model+"/recipes/short", `{"options":{"load-time":0.1}}`, http.StatusOK, nil)
	a.json(http.MethodPut, "/api/v1/fleet/policy", `{"idle_unload_minutes":0,"pinned":["`+model+`"]}`, http.StatusOK, nil)
	status, out = chat(t, base+"/v1/chat/completions", "", plain(model+":short"))
	if status != http.StatusServiceUnavailable || !strings.Contains(out, "model_pinned") {
		t.Errorf("recipe of the pinned model: status %d: %s; want 503 with the class model_pinned", status, out)
	}
	if !instanceReady(t, a, second.ID) {
		t.Errorf("the instance %s is not ready after the refused swap", second.ID)
	}
}

// countInstances returns the number of instances of the model in the fleet.
func countInstances(t *testing.T, a *control, model string) int {
	t.Helper()
	var list apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	n := 0
	for _, in := range list.Instances {
		if in.Model == model {
			n++
		}
	}
	return n
}

// instanceReady reports whether the fleet holds the instance in the state ready.
func instanceReady(t *testing.T, a *control, id string) bool {
	t.Helper()
	var list apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	for _, in := range list.Instances {
		if in.ID == id && in.State == apitypes.InstanceReady {
			return true
		}
	}
	return false
}
