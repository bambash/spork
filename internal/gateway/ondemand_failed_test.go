package gateway_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// observedDemandRig is demandRig with an observer of the requests. It returns
// the Demand too, so a test can count the requests that wait for a load.
func observedDemandRig(t *testing.T, f *fakeFleet, obs gateway.Observer) (*rig, *gateway.Demand) {
	t.Helper()
	d, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet: f, Enabled: true, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: []string{"fake"}, EngineNames: testEngineNames,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	// The step clock moves on each read, so a wait that ends at once still
	// has a length.
	return newRig(t, nil, func(o *gateway.Options) {
		o.Targets = d
		o.Observer = obs
		o.Clock = &stepClock{now: observeBase}
	}), d
}

// lastEventText returns the last event of a stream, without its blank line.
func lastEventText(body string) string {
	events := strings.Split(body, "\n\n")
	for i := len(events) - 1; i >= 0; i-- {
		if events[i] != "" {
			return events[i]
		}
	}
	return ""
}

// requestLine returns the log line of the request on path, or "".
func requestLine(logs, path string) string {
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "gateway request") && strings.Contains(line, "path="+path+" ") {
			return line
		}
	}
	return ""
}

// TestAFailedLoadIsRecordedAsFailed: the record of a request that waited for a
// load that failed shows the status of the failure, and the instance that
// failed, in both forms of the API and with and without a stream.
func TestAFailedLoadIsRecordedAsFailed(t *testing.T) {
	tests := []struct {
		name, path, body string
		stream           bool
		status           int
	}{
		{"a chat completion", "/v1/chat/completions", chatBody("beta-3b", false, 4), false, http.StatusServiceUnavailable},
		{"a chat stream", "/v1/chat/completions", chatBody("beta-3b", true, 4), true, http.StatusOK},
		{"an Anthropic message", "/v1/messages", messagesBody("beta-3b", false, 4), false, http.StatusServiceUnavailable},
		{"an Anthropic stream", "/v1/messages", messagesBody("beta-3b", true, 4), true, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(func(f *fakeFleet) { f.readyErr = refusedLoad(false); f.failModel = modelBeta.ID })
			obs := &observed{}
			r, _ := observedDemandRig(t, f, obs)

			if resp, body := r.send(http.MethodPost, tt.path, tt.body); resp.StatusCode != tt.status {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tt.status, body)
			}
			gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
			got := obs.all()[0]
			if got.Status != http.StatusServiceUnavailable {
				t.Errorf("record status = %d, want 503", got.Status)
			}
			if got.InstanceID != "inst-1" {
				t.Errorf("record instance = %q, want inst-1: the instance that failed", got.InstanceID)
			}
			if got.Route != tt.path || got.Stream != tt.stream {
				t.Errorf("record route %q stream %v, want %q stream %v", got.Route, got.Stream, tt.path, tt.stream)
			}
			if !got.WaitedForLoad || got.LoadWait <= 0 {
				t.Errorf("record WaitedForLoad %v, LoadWait %v; want the wait of the load", got.WaitedForLoad, got.LoadWait)
			}
			if got.FirstByte != 0 {
				t.Errorf("record FirstByte = %v, want 0: an error is not a first token", got.FirstByte)
			}
			if got.Tokens.Known {
				t.Errorf("record tokens are known, want none for an error")
			}
		})
	}
}

// TestAFailedStreamIsLoggedWithItsFailure: the log line of a stream that
// failed after its head holds the status of the failure, not the 200 it sent.
func TestAFailedStreamIsLoggedWithItsFailure(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.readyErr = refusedLoad(false); f.failModel = modelBeta.ID })
	r, _ := demandRig(t, f)

	if resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4)); resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: status %d, want 200: %s", resp.StatusCode, body)
	}
	gatewaytest.Eventually(t, "the log line of the request", func() bool {
		return requestLine(r.logs.String(), "/v1/chat/completions") != ""
	})
	line := requestLine(r.logs.String(), "/v1/chat/completions")
	if !strings.Contains(line, "status=503") || !strings.Contains(line, "code=model_load_failed") {
		t.Errorf("the log line = %q, want status=503 and code=model_load_failed", line)
	}
}

// TestAStreamWhoseEngineIsGoneAfterTheLoadGetsAnEvent: when the engine that
// the load made ready is gone, a started stream ends with the error as an event.
func TestAStreamWhoseEngineIsGoneAfterTheLoadGetsAnEvent(t *testing.T) {
	tests := []struct {
		name, path, body, prefix string
	}{
		{"the OpenAI API", "/v1/chat/completions", chatBody("beta-3b", true, 4), `data: {"error":`},
		{"the Anthropic API", "/v1/messages", messagesBody("beta-3b", true, 4), "event: error\ndata: {\"type\":\"error\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			f.engines[modelBeta.ID].Server.Close()
			obs := &observed{}
			r, _ := observedDemandRig(t, f, obs)

			resp, body := r.send(http.MethodPost, tt.path, tt.body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
			}
			last := lastEventText(body)
			if !strings.HasPrefix(last, tt.prefix) || !strings.Contains(last, `"code":"upstream_unreachable"`) {
				t.Errorf("the last event = %q, want the prefix %q and the code upstream_unreachable", last, tt.prefix)
			}
			gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
			if got := obs.all()[0].Status; got != http.StatusBadGateway {
				t.Errorf("record status = %d, want 502", got)
			}
		})
	}
}

// TestAnEngineErrorAfterALoadIsAnEvent: an error of the engine that a started
// stream passes on is one event in the form of the API. An error body that is
// not JSON gets the code upstream_unreachable.
func TestAnEngineErrorAfterALoadIsAnEvent(t *testing.T) {
	tests := []struct {
		name, contentType, body string
		status                  int
		// want is the whole last event, or "" when only the code is checked.
		want, code string
		recorded   int
	}{
		{
			name:        "a JSON error",
			contentType: "application/json",
			body:        "{\n  \"error\": {\n    \"message\": \"the engine refused the prompt\",\n    \"type\": \"invalid_request_error\"\n  }\n}\n",
			status:      http.StatusBadRequest,
			want:        `data: {"error":{"message":"the engine refused the prompt","type":"invalid_request_error"}}`,
			recorded:    http.StatusBadRequest,
		},
		{
			name:        "a plain text error",
			contentType: "text/plain",
			body:        "the engine broke\n",
			status:      http.StatusInternalServerError,
			code:        "upstream_unreachable",
			recorded:    http.StatusBadGateway,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			e := f.engines[modelBeta.ID]
			old := e.Server
			t.Cleanup(old.Close)
			e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(e.Server.Close)
			obs := &observed{}
			r, _ := observedDemandRig(t, f, obs)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
			}
			last := lastEventText(body)
			if tt.want != "" && last != tt.want {
				t.Errorf("the last event = %q, want %q", last, tt.want)
			}
			if tt.code != "" && !strings.Contains(last, `"code":"`+tt.code+`"`) {
				t.Errorf("the last event = %q, want the code %s", last, tt.code)
			}
			if !strings.HasPrefix(last, "data: {") {
				t.Errorf("the last event = %q, want one line of JSON after data:", last)
			}
			gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
			if got := obs.all()[0].Status; got != tt.recorded {
				t.Errorf("record status = %d, want %d", got, tt.recorded)
			}
		})
	}
}

// TestTwoRequestsForOneFailedLoadGetTheSameError: a plain request and a stream
// that wait for one load get the same error, and one swap serves both.
func TestTwoRequestsForOneFailedLoadGetTheSameError(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.gate = make(chan struct{}) })
	obs := &observed{}
	r, d := observedDemandRig(t, f, obs)

	plain := postAsync(t, r.base+"/v1/chat/completions", "", chatBody("beta-3b", false, 4))
	stream := postAsync(t, r.base+"/v1/chat/completions", "", chatBody("beta-3b", true, 4))
	gatewaytest.Eventually(t, "both requests wait for the load", func() bool { return gateway.Waiting(d) == 2 })
	f.change(func(f *fakeFleet) { f.readyErr = refusedLoad(false) })

	got := receive(t, plain, "the plain request")
	if got.status != http.StatusServiceUnavailable {
		t.Fatalf("plain: status %d, want 503: %s", got.status, got.body)
	}
	if _, _, code := openAIError(t, got.body); code != "model_load_failed" {
		t.Errorf("plain: code = %q, want model_load_failed", code)
	}
	if class, _, _ := failureFieldsOf(t, got.body); class != "refused_setting" {
		t.Errorf("plain: failure class = %q, want refused_setting", class)
	}

	got = receive(t, stream, "the stream")
	if got.status != http.StatusOK {
		t.Fatalf("stream: status %d, want 200: %s", got.status, got.body)
	}
	if last := lastEventText(got.body); !strings.Contains(last, `"failure_class":"refused_setting"`) || !strings.Contains(last, "model_load_failed") {
		t.Errorf("stream: last event = %q, want the failure class and model_load_failed", last)
	}

	gatewaytest.Eventually(t, "two records", func() bool { return len(obs.all()) == 2 })
	for i, rec := range obs.all() {
		if rec.Status != http.StatusServiceUnavailable || rec.InstanceID != "inst-1" {
			t.Errorf("record %d: status %d, instance %q; want 503 and inst-1", i, rec.Status, rec.InstanceID)
		}
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("swaps = %d, want 1 for both requests", swaps)
	}
}

// TestARequestForTheOldModelDuringAFailedSwapIsAnsweredByIt: a request for the
// model that ran before a failed swap waits for the failure, then the model
// comes back and answers it. The engine of the failed model gets no request.
func TestARequestForTheOldModelDuringAFailedSwapIsAnsweredByIt(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	gate := make(chan struct{})
	f.change(func(f *fakeFleet) { f.gate = gate })
	r, d := demandRig(t, f)

	beta := postAsync(t, r.base+"/v1/chat/completions", "", chatBody("beta-3b", false, 4))
	gatewaytest.Eventually(t, "the swap to beta starts", func() bool {
		swaps, _ := f.counts()
		return swaps == 1
	})
	alpha := postAsync(t, r.base+"/v1/chat/completions", "", chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "both requests wait for the load", func() bool { return gateway.Waiting(d) == 2 })
	// The gate opens with the failure, so the model that comes back is ready.
	f.change(func(f *fakeFleet) {
		f.readyErr = refusedLoad(false)
		f.failModel = modelBeta.ID
		close(gate)
	})

	if got := receive(t, beta, "the request for beta"); got.status != http.StatusServiceUnavailable {
		t.Errorf("beta: status %d, want 503: %s", got.status, got.body)
	}
	if got := receive(t, alpha, "the request for alpha"); got.status != http.StatusOK {
		t.Errorf("alpha: status %d, want 200: %s", got.status, got.body)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 0 {
		t.Errorf("the engine of beta got %d requests, want none", n)
	}
}

// TestAnEngineErrorWithoutALoadPassesUnchanged: a request that no load started
// gets the engine's error byte for byte, with and without a stream. Only a
// stream that sent its head early gets the error as an event.
func TestAnEngineErrorWithoutALoadPassesUnchanged(t *testing.T) {
	const engineError = "{\n  \"error\": {\n    \"message\": \"the engine refused the prompt\",\n    \"type\": \"invalid_request_error\"\n  }\n}\n"
	tests := []struct {
		name   string
		stream bool
	}{
		{"a request without a stream", false},
		{"a stream", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			e := f.engines[modelAlpha.ID]
			old := e.Server
			t.Cleanup(old.Close)
			e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, engineError)
			}))
			t.Cleanup(e.Server.Close)
			f.run(modelAlpha.ID, "inst-alpha")
			r, _ := demandRig(t, f)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", tt.stream, 4))
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want the engine's 400", resp.StatusCode)
			}
			if body != engineError {
				t.Errorf("body = %q, want the engine's bytes %q", body, engineError)
			}
		})
	}
}
