package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	apitypes "github.com/bambash/spork/internal/api/apitypes"
)

// lastStreamEvent returns the last event of a stream, without its blank line.
func lastStreamEvent(body string) string {
	events := strings.Split(body, "\n\n")
	for i := len(events) - 1; i >= 0; i-- {
		if events[i] != "" {
			return events[i]
		}
	}
	return ""
}

// waitFleet polls the fleet until an instance matches, and returns it. It
// fails the test after 60 seconds.
func waitFleet(t *testing.T, a *control, what string, match func(apitypes.Instance) bool) apitypes.Instance {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		for _, in := range list.Instances {
			if match(in) {
				return in
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: nothing matched within 60 s; fleet = %+v", what, list.Instances)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestDemoAFailedLoadOnDemandAnswersWithItsError: a load on demand that fails
// answers a stream with its error as the last event, and a plain request with
// 503 in the Anthropic form. Both are recorded under the model that failed.
// It takes about 15 seconds, because each failed load waits for its engine to
// end.
func TestDemoAFailedLoadOnDemandAnswersWithItsError(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	a := newControl(t, r)
	base := "http://" + r.info.GatewayAddr

	// Step 1: the model that runs first is started through the fleet.
	var first apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"load-time":0.1}}`, http.StatusAccepted, &first)
	waitFleet(t, a, "the first instance is ready", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceReady
	})

	// Step 2: the two other models fail to load.
	for _, id := range []string{"demo-brioche-27b", "demo-garnish-2b-vision"} {
		a.json(http.MethodPut, "/api/v1/models/"+id+"/settings", `{"options":{"fail":"load","load-time":1}}`, http.StatusOK, nil)
	}

	// Step 3: a stream for brioche gets 200, a keep-alive comment and the error
	// as its last event.
	streamBody := `{"model":"demo-brioche-27b","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`
	status, out := chat(t, base+"/v1/chat/completions", "", streamBody)
	if status != http.StatusOK {
		t.Fatalf("stream for brioche: status = %d, want 200: %s", status, out)
	}
	if !strings.Contains(out, ": spork is loading the model") {
		t.Errorf("stream for brioche: no keep-alive comment: %s", out)
	}
	if last := lastStreamEvent(out); !strings.HasPrefix(last, "data: {") || !strings.Contains(last, `"code":"model_load_failed"`) {
		t.Errorf("stream for brioche: last event = %q, want the error model_load_failed", last)
	}
	if strings.Contains(out, `"choices"`) {
		t.Errorf("stream for brioche: a reply came: %s", out)
	}

	// Step 4: the model that the failed swap unloaded comes back.
	recovered := waitFleet(t, a, "demo-mirepoix-9b comes back", func(in apitypes.Instance) bool {
		return in.Model == "demo-mirepoix-9b" && in.State == apitypes.InstanceReady &&
			in.StartReason == apitypes.StartReasonSwapFailed
	})

	// Step 5: a plain request for garnish gets 503 in the Anthropic form.
	plain := `{"model":"demo-garnish-2b-vision","max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`
	status, out = chat(t, base+"/v1/messages", "", plain)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("plain request for garnish: status = %d, want 503: %s", status, out)
	}
	var shape struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &shape); err != nil || shape.Type != "error" ||
		shape.Error.Type != "overloaded_error" || shape.Error.Code != "model_load_failed" {
		t.Errorf("plain request for garnish: body = %s, want the Anthropic error model_load_failed", out)
	}
	waitFleet(t, a, "demo-mirepoix-9b comes back again", func(in apitypes.Instance) bool {
		return in.Model == "demo-mirepoix-9b" && in.ID != recovered.ID &&
			in.State == apitypes.InstanceReady && in.StartReason == apitypes.StartReasonSwapFailed
	})

	// Step 6: the Usage page lists one failed request for each model.
	var usage apitypes.UsageRequestsResponse
	a.json(http.MethodGet, "/api/v1/usage/requests", "", http.StatusOK, &usage)
	failed := map[string]int{}
	for _, rec := range usage.Requests {
		if rec.Status == http.StatusServiceUnavailable {
			failed[rec.Model]++
		}
	}
	for _, name := range []string{"brioche-27b", "garnish-2b-vision"} {
		if failed[name] != 1 {
			t.Errorf("usage: failed requests for %s = %d, want 1; records = %+v", name, failed[name], usage.Requests)
		}
	}
}
