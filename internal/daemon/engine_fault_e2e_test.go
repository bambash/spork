package daemon

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestDemoAnEngineFailureInsideARequestIsRecorded: the fake engine fails every
// second request. The first failure is noticed beside the state ready, the
// engine answers again after the next request, and the second failure gives
// advice. The prompt of a request is in neither the instance nor the log.
func TestDemoAnEngineFailureInsideARequestIsRecorded(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Gateway.LoadOnDemand = false
	engines := holdPortRange(t, engineRangeSize)
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engines.first, engines.last
	r := start(t, opts)
	engines.release()
	a := newControl(t, r)
	base := "http://" + r.info.GatewayAddr

	const prompt = "zanzibar"
	const plain = `{"model":"demo-mirepoix-9b","max_tokens":8,"messages":[{"role":"user","content":"` + prompt + `"}]}`
	const stream = `{"model":"demo-mirepoix-9b","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"` + prompt + `"}]}`

	var first apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"fail":"request","load-time":0.1}}`, http.StatusAccepted, &first)
	waitFleet(t, a, "the instance is ready", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceReady
	})
	fault := func(phase apitypes.EngineFaultPhase, count int) func(apitypes.Instance) bool {
		return func(in apitypes.Instance) bool {
			return in.ID == first.ID && in.State == apitypes.InstanceReady &&
				in.EngineFault != nil && in.EngineFault.Phase == phase && in.EngineFault.Count == count
		}
	}

	// The first request fails: its status is 500, and the state stays ready.
	if status, _, body := askGateway(t, base+"/v1/chat/completions", plain); status != http.StatusInternalServerError {
		t.Fatalf("request 1: status = %d, want 500: %s", status, body)
	}
	waitFleet(t, a, "the first failure, the engine stopped", fault(apitypes.EngineFaultStopped, 1))

	// The next request starts the engine again, and is answered.
	if status, _, body := askGateway(t, base+"/v1/chat/completions", plain); status != http.StatusOK {
		t.Fatalf("request 2: status = %d, want 200: %s", status, body)
	}
	waitFleet(t, a, "the engine serves again", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.EngineFault != nil && in.EngineFault.Phase == apitypes.EngineFaultServing
	})

	// The third request is a stream that fails: the second failure gives advice.
	if _, _, body := askGateway(t, base+"/v1/chat/completions", stream); !strings.Contains(body, "server_error") {
		t.Fatalf("request 3: the stream holds no error event: %s", body)
	}
	waitFleet(t, a, "the second failure with advice", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.EngineFault != nil && in.EngineFault.Count == 2 && in.EngineFault.Advice != nil
	})
	if status, _, body := askGateway(t, base+"/v1/chat/completions", stream); status != http.StatusOK {
		t.Fatalf("request 4: status = %d, want 200: %s", status, body)
	}

	// The request log has the four requests. The first request and the failed
	// stream are 500 with the code engine_error; the other two are 200 with no
	// code. A record comes when its handler returns, after the client has its
	// reply, so the log is polled.
	var usageLog apitypes.UsageRequestsResponse
	var usageText string
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, body := a.do(http.MethodGet, "/api/v1/usage/requests", "", a.token)
		if status != http.StatusOK {
			t.Fatalf("usage requests: status = %d: %s", status, body)
		}
		usageText = body
		if err := json.Unmarshal([]byte(body), &usageLog); err != nil {
			t.Fatalf("usage requests: decode: %v", err)
		}
		if len(usageLog.Requests) >= 4 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	failedWithCode, answered := 0, 0
	for _, rec := range usageLog.Requests {
		switch {
		case rec.Status == http.StatusInternalServerError && rec.Code == "engine_error":
			failedWithCode++
		case rec.Status == http.StatusOK && rec.Code == "":
			answered++
		}
	}
	if len(usageLog.Requests) != 4 || failedWithCode != 2 || answered != 2 {
		t.Errorf("usage log: %d requests, %d failed with engine_error, %d answered; want 4, 2 and 2: %+v",
			len(usageLog.Requests), failedWithCode, answered, usageLog.Requests)
	}
	if strings.Contains(usageText, prompt) {
		t.Error("the request log holds the prompt")
	}

	// The prompt is in neither the fleet nor the daemon log.
	if status, body := a.do(http.MethodGet, "/api/v1/fleet", "", a.token); status != http.StatusOK || strings.Contains(body, prompt) {
		t.Errorf("the fleet holds the prompt or fails: status %d", status)
	}
	logText, err := os.ReadFile(filepath.Join(opts.Layout.LogsDir(), logFileName))
	if err != nil {
		t.Fatalf("read the daemon log: %v", err)
	}
	if strings.Contains(string(logText), prompt) {
		t.Error("the daemon log holds the prompt")
	}
}
