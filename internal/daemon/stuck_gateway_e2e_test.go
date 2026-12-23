package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// askGateway sends a request to the gateway, and returns the status, the head
// and the body of the answer.
func askGateway(t *testing.T, url, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the answer of %s: %v", url, err)
	}
	return resp.StatusCode, resp.Header, string(data)
}

// TestDemoAnUnconfirmedUnloadRefusesALoadOnDemand: while an unload is not
// confirmed, a request to the gateway for a model that is not loaded gets the
// class stop_unconfirmed, and no engine starts. The request goes through the
// gateway, the daemon and the fleet as in a real run. After an unload that
// works, the same request loads the model.
func TestDemoAnUnconfirmedUnloadRefusesALoadOnDemand(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Gateway.LoadOnDemand = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	a := newControl(t, r)
	base := "http://" + r.info.GatewayAddr

	a.json(http.MethodPut, "/api/v1/models/demo-brioche-27b/settings", `{"options":{"load-time":0.1}}`, http.StatusOK, nil)
	var first apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"fail":"stop","load-time":0.1}}`, http.StatusAccepted, &first)
	waitFleet(t, a, "the instance is ready", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceReady
	})
	stuck := func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	}
	unload(t, a, first.ID, http.StatusAccepted)
	waitFleet(t, a, "the first unload is not confirmed", stuck)

	const plain = `{"model":"demo-brioche-27b","max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`
	const stream = `{"model":"demo-brioche-27b","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`
	cases := []struct{ name, path, body string }{
		{"a plain request", "/v1/chat/completions", plain},
		{"a stream", "/v1/chat/completions", stream},
		{"the Anthropic form", "/v1/messages", plain},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, head, body := askGateway(t, base+tc.path, tc.body)
			if status != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503: %s", status, body)
			}
			if got := head.Get("Retry-After"); got != "" {
				t.Errorf("Retry-After = %q, want none", got)
			}
			var answer struct {
				Error struct {
					Message      string `json:"message"`
					Code         string `json:"code"`
					FailureClass string `json:"failure_class"`
					FailureCode  string `json:"failure_code"`
					FailedAt     string `json:"failed_at"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &answer); err != nil {
				t.Fatalf("the answer is not JSON: %v: %s", err, body)
			}
			e := answer.Error
			if e.Code != "model_load_failed" || e.FailureClass != "stop_unconfirmed" ||
				e.FailureCode != apitypes.FailureStopFailed || e.FailedAt != "" {
				t.Errorf("error = %+v, want model_load_failed, stop_unconfirmed, stop_failed and no time", e)
			}
			for _, words := range []string{"spork ps", "spork unload MODEL"} {
				if !strings.Contains(e.Message, words) {
					t.Errorf("message = %q, want %q in it", e.Message, words)
				}
			}
		})
	}
	var list apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	if len(list.Instances) != 1 || list.Instances[0].ID != first.ID {
		t.Errorf("fleet = %+v, want only the instance whose unload is not confirmed", list.Instances)
	}

	// The demo reports two stops as failed. The third unload works.
	unload(t, a, first.ID, http.StatusOK)
	waitFleet(t, a, "the second unload is not confirmed", stuck)
	unload(t, a, first.ID, http.StatusOK)
	waitFleet(t, a, "the third unload works", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed == nil
	})
	if status, _, body := askGateway(t, base+"/v1/chat/completions", plain); status != http.StatusOK {
		t.Errorf("the request after the unload: status = %d, want 200: %s", status, body)
	}
}
