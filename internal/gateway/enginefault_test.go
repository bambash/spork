package gateway_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// failingRig is a rig with one fake engine that fails every second request
// for text. The first request fails, so the first answer is the failure.
func failingRig(t *testing.T) *rig {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key, func(c *fake.Config) { c.Fail = fake.FailRequest })
	e.Clock.Free()
	return newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)})
}

// A request that failed because the engine failed gets the code engine_error.
// A request that the engine answered gets no code.
func TestAFailedRequestGetsTheEngineCode(t *testing.T) {
	r := failingRig(t)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 5))
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("failed request: status = %d, want 500: %s", resp.StatusCode, body)
	}
	var fail struct {
		Error struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &fail); err != nil {
		t.Fatalf("failed request: body is not JSON: %v: %s", err, body)
	}
	if fail.Error.Code != "engine_error" || fail.Error.Type != "server_error" {
		t.Errorf("failed request: code %q, type %q; want engine_error and server_error: %s", fail.Error.Code, fail.Error.Type, body)
	}
	if fail.Error.Message == "" {
		t.Errorf("failed request: no message: %s", body)
	}

	resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 5))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("answered request: status = %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "engine_error") || strings.Contains(body, `"error"`) {
		t.Errorf("an answered request got an error: %s", body)
	}
}

// A stream that the engine failed in gets the code in its error event, and
// the stream still ends with the end marker.
func TestAFailedStreamGetsTheEngineCode(t *testing.T) {
	r := failingRig(t)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, true, 5))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("failed stream: status = %d, want 200: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `{"error":{"code":"engine_error",`) {
		t.Errorf("failed stream has no coded error event: %s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Errorf("failed stream has no end marker: %s", body)
	}
}
