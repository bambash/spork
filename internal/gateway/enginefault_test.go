package gateway_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// A request that the engine failed in is recorded as failed, with the code of
// the gateway. The client sees the status of the reply on the wire: a whole
// reply is 500, and a stream sent 200 before the failure. The next request is
// answered, and its record has no code.
func TestAnEngineFailureIsRecordedWithItsCode(t *testing.T) {
	tests := []struct {
		name, path, body string
		wire             int
	}{
		{"a chat completion", "/v1/chat/completions", chatBody(model, false, 5), http.StatusInternalServerError},
		{"a chat stream", "/v1/chat/completions", chatBody(model, true, 5), http.StatusOK},
		{"an Anthropic message", "/v1/messages", messagesBody(model, false, 5), http.StatusInternalServerError},
		{"an Anthropic stream", "/v1/messages", messagesBody(model, true, 5), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := gatewaytest.NewEngine(t, model, gatewaytest.Key, func(c *fake.Config) { c.Fail = fake.FailRequest })
			e.Clock.Free()
			targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
			gw, obs := observedGateway(t, targets)

			first := serveInternal(gw, http.MethodPost, tt.path, tt.body)
			if first.Code != tt.wire {
				t.Fatalf("failed request: status = %d, want %d: %s", first.Code, tt.wire, first.Body)
			}
			if !strings.Contains(first.Body.String(), `"code":"engine_error"`) {
				t.Errorf("the client has no engine_error: %s", first.Body)
			}
			if second := serveInternal(gw, http.MethodPost, tt.path, tt.body); second.Code != http.StatusOK {
				t.Fatalf("answered request: status = %d: %s", second.Code, second.Body)
			}

			records := obs.all()
			if len(records) != 2 {
				t.Fatalf("records = %d, want 2", len(records))
			}
			if records[0].Status != http.StatusInternalServerError || records[0].Code != "engine_error" {
				t.Errorf("failed request: record = status %d, code %q; want 500 and engine_error", records[0].Status, records[0].Code)
			}
			if records[1].Status != http.StatusOK || records[1].Code != "" {
				t.Errorf("answered request: record = status %d, code %q; want 200 and no code", records[1].Status, records[1].Code)
			}
		})
	}
}

// A refusal of the request inside a stream is no engine failure. Its record
// keeps the status 200 and has no code, and the client gets the bytes of the
// engine.
func TestARefusalInAStreamIsNoFailure(t *testing.T) {
	const sent = "data: {\"error\":{\"message\":\"grammar: unexpected end of input\",\"type\":\"server_error\"}}\n\n" +
		"data: [DONE]\n\n"
	e := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, sent)
	}))
	t.Cleanup(e.Close)
	targets := &staticTargets{list: []gateway.Target{rawTarget(e.URL)}}
	gw, obs := observedGateway(t, targets)

	rec := serveInternal(gw, http.MethodPost, "/v1/chat/completions", chatBody(model, true, 5))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if rec.Body.String() != sent {
		t.Errorf("the reply changed:\n got: %q\nwant: %q", rec.Body.String(), sent)
	}
	records := obs.all()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].Status != http.StatusOK || records[0].Code != "" {
		t.Errorf("record = status %d, code %q; want 200 and no code", records[0].Status, records[0].Code)
	}
}

// responsesCase is one reply of an engine to /v1/responses. The client must
// get the bytes that the engine sent, and the record must hold the status and
// the code that the gateway gives the request.
type responsesCase struct {
	name        string
	status      int
	contentType string
	stream      bool
	sent        string
	wire        int
	record      int
	code        string
}

const (
	responsesJSON   = "application/json"
	responsesStream = "text/event-stream"
	// responsesCreated opens a stream, and responsesCompleted ends a good one.
	responsesCreated   = "event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"r-1\",\"error\":null}}\n\n"
	responsesCompleted = "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"id\":\"r-1\",\"error\":null}}\n\n"
)

// responsesFailed is a response.failed event with the code server_error and
// the message given.
func responsesFailed(message string) string {
	return "event: response.failed\ndata: {\"type\":\"response.failed\",\"sequence_number\":1,\"response\":{\"id\":\"r-1\",\"error\":{\"code\":\"server_error\",\"message\":\"" + message + "\"}}}\n\n"
}

// TestAResponsesFailureIsRecordedAndPassesUnchanged checks the replies of
// /v1/responses. No reply changes, failed or good: the gateway only reads a
// failure for the record.
func TestAResponsesFailureIsRecordedAndPassesUnchanged(t *testing.T) {
	const failedJSON = `{"error":{"message":"an illegal memory access was encountered","type":"server_error","param":null,"code":"server_error"}}`
	const delta = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"delta\":\"event: response.failed\\n\\\"code\\\":\\\"server_error\\\"\"}\n\n"
	failedStream := responsesCreated + responsesFailed("an illegal memory access was encountered")
	tests := []responsesCase{
		{"a failure without a stream", http.StatusInternalServerError, responsesJSON, false, failedJSON, 500, 500, "engine_error"},
		{"a busy engine answers 503 without Retry-After", http.StatusServiceUnavailable, responsesJSON, false, failedJSON, 503, 503, ""},
		{"a wrong request", http.StatusBadRequest, responsesJSON, false,
			`{"error":{"message":"maximum context length exceeded","type":"invalid_request_error","param":null,"code":"context_length_exceeded"}}`, 400, 400, ""},
		{"a failed stream", http.StatusOK, responsesStream, true, failedStream + "\n\n", 200, 500, "engine_error"},
		{"a failed stream with CRLF", http.StatusOK, responsesStream, true,
			strings.ReplaceAll(responsesCreated+responsesFailed("an illegal memory access was encountered"), "\n", "\r\n") + "\r\n", 200, 500, "engine_error"},
		{"a refusal in a stream", http.StatusOK, responsesStream, true,
			responsesCreated + responsesFailed("request exceeds the context window: prompt (13112 tokens)"), 200, 200, ""},
		{"a rate limit in a stream", http.StatusOK, responsesStream, true,
			responsesCreated + strings.Replace(responsesFailed("slow down"), "server_error", "rate_limit_exceeded", 1), 200, 200, ""},
		{"an event error with a null code", http.StatusOK, responsesStream, true,
			responsesCreated + "event: error\ndata: {\"type\":\"error\",\"code\":null,\"message\":\"x\"}\n\n", 200, 200, ""},
		{"a text that holds the words of a failure", http.StatusOK, responsesStream, true,
			responsesCreated + delta + responsesCompleted, 200, 200, ""},
		{"a completed stream", http.StatusOK, responsesStream, true, responsesCreated + responsesCompleted, 200, 200, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				if !tt.stream {
					w.Header().Set("Content-Length", strconv.Itoa(len(tt.sent)))
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.sent)
			}))
			t.Cleanup(e.Close)
			targets := &staticTargets{list: []gateway.Target{rawTarget(e.URL)}}
			gw, obs := observedGateway(t, targets)

			rec := serveInternal(gw, http.MethodPost, "/v1/responses", promptRequest("input")(tt.stream))
			if rec.Code != tt.wire {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wire, rec.Body)
			}
			if rec.Body.String() != tt.sent {
				t.Errorf("the reply changed:\n got: %q\nwant: %q", rec.Body.String(), tt.sent)
			}
			if got := rec.Header().Get("Content-Type"); got != tt.contentType {
				t.Errorf("Content-Type = %q, want %q", got, tt.contentType)
			}
			if !tt.stream {
				if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(tt.sent)) {
					t.Errorf("Content-Length = %q, want %d", got, len(tt.sent))
				}
			}
			records := obs.all()
			if len(records) != 1 {
				t.Fatalf("records = %d, want 1", len(records))
			}
			if records[0].Status != tt.record || records[0].Code != tt.code {
				t.Errorf("record = status %d, code %q; want %d and %q", records[0].Status, records[0].Code, tt.record, tt.code)
			}
		})
	}
}

// An error of /v1/responses with no code gets the code engine_error, as on
// every other route. The record of a failed stream holds the status 500. An
// error that has a code keeps every byte (the other rows of the table above).
func TestAResponsesErrorWithNoCodeGetsTheEngineCode(t *testing.T) {
	const boom = `{"error":{"message":"boom","type":"server_error"}}`
	const coded = `{"error":{"code":"engine_error","message":"boom","type":"server_error"}}`
	tests := []struct {
		name, contentType, sent, want string
		status, wire, record          int
		stream                        bool
	}{
		{"a whole reply", responsesJSON, boom, coded, http.StatusInternalServerError, http.StatusInternalServerError, http.StatusInternalServerError, false},
		{"a failed stream", responsesStream, "data: " + boom + "\n\n", "data: " + coded + "\n\n", http.StatusOK, http.StatusOK, http.StatusInternalServerError, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.sent)
			}))
			t.Cleanup(e.Close)
			targets := &staticTargets{list: []gateway.Target{rawTarget(e.URL)}}
			gw, obs := observedGateway(t, targets)

			rec := serveInternal(gw, http.MethodPost, "/v1/responses", promptRequest("input")(tt.stream))
			if rec.Code != tt.wire {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wire, rec.Body)
			}
			if rec.Body.String() != tt.want {
				t.Errorf("body:\n got: %q\nwant: %q", rec.Body.String(), tt.want)
			}
			if !tt.stream {
				if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(tt.want)) {
					t.Errorf("Content-Length = %q, want %d", got, len(tt.want))
				}
			}
			records := obs.all()
			if len(records) != 1 {
				t.Fatalf("records = %d, want 1", len(records))
			}
			if records[0].Status != tt.record || records[0].Code != "engine_error" {
				t.Errorf("record = status %d, code %q; want %d and engine_error", records[0].Status, records[0].Code, tt.record)
			}
		})
	}
}
