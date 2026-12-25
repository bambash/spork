package gateway_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// responsesBody is a request of the Responses API with the marker in its input.
func responsesBody(model string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t,"input":"tell me a story %s"}`, model, stream, promptMarker)
}

// responsesEnd is the exact text of the two events that end a failed stream of
// /v1/responses: error, then response.failed. errorCode is raw JSON, such as
// null or "server_error" with its quotes. extra is the text of the failure
// fields of a failed load, which only the nested error object holds. The text
// is written by hand, so the test does not depend on the code under test.
func responsesEnd(sequence int, errorCode, failedCode, errorType, message, extra string) string {
	seq, next := strconv.Itoa(sequence), strconv.Itoa(sequence+1)
	return "event: error\n" +
		`data: {"type":"error","sequence_number":` + seq + `,"code":` + errorCode +
		`,"message":"` + message + `","param":null,"error":{"type":"` + errorType + `","code":` + errorCode +
		`,"message":"` + message + `","param":null` + extra + `}}` + "\n\n" +
		"event: response.failed\n" +
		`data: {"type":"response.failed","sequence_number":` + next +
		`,"response":{"object":"response","status":"failed","error":{"code":"` + failedCode +
		`","message":"` + message + `"}}}` + "\n\n"
}

// keepAliveText is the comment that a stream of a load on demand sends while
// it waits. A test skips it before the events.
const keepAliveText = ": spork is loading the model\n\n"

// checkResponsesEnd checks that a body ends with want, and that only comments
// stand before it: no other event, and no second error event.
func checkResponsesEnd(t *testing.T, body, want string) {
	t.Helper()
	if !strings.HasSuffix(body, want) {
		t.Errorf("the body does not end with the two events:\n got: %q\nwant: ...%q", body, want)
		return
	}
	before := strings.TrimSuffix(body, want)
	if rest := strings.ReplaceAll(before, keepAliveText, ""); rest != "" {
		t.Errorf("the body holds %q before the events, want comments only", rest)
	}
}

// engineFixedText is the message that Spork gives for an error of the engine
// whose text is not plain (D1516). The other routes send it too.
const engineFixedText = "The engine failed while it answered this request. Send the request again. " +
	"If the engine had stopped, the new request waits for the model to load again."

// TestAnEngineErrorAfterALoadEndsAResponsesStream: an engine error that a
// stream of /v1/responses gets after a load on demand ends the stream with
// the events of the Responses API. The record keeps the status and the code
// of the gateway for the request.
func TestAnEngineErrorAfterALoadEndsAResponsesStream(t *testing.T) {
	tests := []struct {
		name, contentType, body string
		status                  int
		retryAfter              bool
		// The events: the code of the error event, the code of
		// response.failed, the type of the error, and the message.
		errorCode, failedCode, errorType, message string
		// The record: its status, and its code, "" for none.
		recordStatus int
		recordCode   string
		// noPath says that the path of the engine's message is in no byte of the reply.
		noPath bool
	}{
		{
			name: "a failure with a code", contentType: "application/json", status: http.StatusInternalServerError,
			body:      `{"error":{"message":"the engine failed","type":"server_error","param":null,"code":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "the engine failed",
			recordStatus: http.StatusInternalServerError, recordCode: "engine_error",
		},
		{
			name: "a failure with no code", contentType: "application/json", status: http.StatusInternalServerError,
			body:      `{"error":{"message":"the engine failed","type":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "the engine failed",
			recordStatus: http.StatusInternalServerError, recordCode: "engine_error",
		},
		{
			name: "a busy engine", contentType: "application/json", status: http.StatusServiceUnavailable,
			body:      `{"error":{"message":"the engine is busy","type":"server_error","code":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "the engine is busy",
			recordStatus: http.StatusServiceUnavailable,
		},
		{
			name: "a pause with no code", contentType: "application/json", status: http.StatusServiceUnavailable, retryAfter: true,
			body:      `{"error":{"message":"the engine is starting","type":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "the engine is starting",
			recordStatus: http.StatusServiceUnavailable, recordCode: "engine_error",
		},
		{
			name: "a refusal with a failure status", contentType: "application/json", status: http.StatusInternalServerError,
			body:      `{"error":{"message":"grammar: unexpected end of input","type":"server_error","code":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "grammar: unexpected end of input",
			recordStatus: http.StatusInternalServerError,
		},
		{
			name: "a refusal with no code", contentType: "application/json", status: http.StatusBadRequest,
			body:      `{"error":{"message":"the request has no text","type":"invalid_request_error"}}`,
			errorCode: "null", failedCode: "server_error", errorType: "invalid_request_error", message: "the request has no text",
			recordStatus: http.StatusBadRequest,
		},
		{
			name: "a refusal with a code", contentType: "application/json", status: http.StatusBadRequest,
			body:      `{"error":{"message":"maximum context length exceeded","type":"invalid_request_error","code":"context_length_exceeded"}}`,
			errorCode: `"context_length_exceeded"`, failedCode: "server_error", errorType: "invalid_request_error", message: "maximum context length exceeded",
			recordStatus: http.StatusBadRequest,
		},
		{
			name: "a rate limit", contentType: "application/json", status: http.StatusTooManyRequests,
			body:      `{"error":{"message":"slow down","type":"invalid_request_error","code":"rate_limit_exceeded"}}`,
			errorCode: `"rate_limit_exceeded"`, failedCode: "rate_limit_exceeded", errorType: "invalid_request_error", message: "slow down",
			recordStatus: http.StatusTooManyRequests,
		},
		{
			name: "plain text", contentType: "text/plain", status: http.StatusInternalServerError,
			body:      "the engine broke\n",
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: unreachableText,
			recordStatus: http.StatusBadGateway, recordCode: "upstream_unreachable",
		},
		{
			// The message is not plain, so Spork gives its own text, as the chat route does.
			name: "a pause with a path in its message", contentType: "application/json", status: http.StatusServiceUnavailable, retryAfter: true,
			body:      `{"error":{"message":"cannot open /srv/example/model.bin","type":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: engineFixedText,
			recordStatus: http.StatusServiceUnavailable, recordCode: "engine_error", noPath: true,
		},
		{
			name: "a plain text error with a path in its message", contentType: "text/plain", status: http.StatusInternalServerError,
			body:      `{"error":{"message":"cannot open /srv/example/model.bin","type":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: engineFixedText,
			recordStatus: http.StatusInternalServerError, recordCode: "engine_error", noPath: true,
		},
		{
			// The engine gave a code, so its message passes unchanged, as on the chat route.
			name: "a failure with a code and a path in its message", contentType: "application/json", status: http.StatusInternalServerError,
			body:      `{"error":{"message":"cannot open /srv/example/model.bin","type":"server_error","code":"server_error"}}`,
			errorCode: `"server_error"`, failedCode: "server_error", errorType: "server_error", message: "cannot open /srv/example/model.bin",
			recordStatus: http.StatusInternalServerError, recordCode: "engine_error",
		},
		{
			// A wrong request keeps its message, as on the chat route.
			name: "a wrong request with a path in its message", contentType: "application/json", status: http.StatusBadRequest,
			body:      `{"error":{"message":"cannot open /srv/example/model.bin","type":"invalid_request_error"}}`,
			errorCode: "null", failedCode: "server_error", errorType: "invalid_request_error", message: "cannot open /srv/example/model.bin",
			recordStatus: http.StatusBadRequest,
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
				if tt.retryAfter {
					w.Header().Set("Retry-After", "10")
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(e.Server.Close)
			obs := &observed{}
			r, _ := observedDemandRig(t, f, obs)

			resp, body := r.send(http.MethodPost, "/v1/responses", responsesBody("beta-3b", true))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
			}
			checkResponsesEnd(t, body, responsesEnd(0, tt.errorCode, tt.failedCode, tt.errorType, tt.message, ""))
			if tt.noPath && strings.Contains(body, "/srv/") {
				t.Errorf("the reply holds the path of the engine: %q", body)
			}
			gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
			got := obs.all()[0]
			if got.Status != tt.recordStatus || got.Code != tt.recordCode {
				t.Errorf("record = status %d, code %q; want %d and %q", got.Status, got.Code, tt.recordStatus, tt.recordCode)
			}
		})
	}
}

// unreachableText is the message of the answer for an engine that cannot be
// reached. It is the same text as the answer of the gateway.
const unreachableText = "Spork could not reach the model. It may have stopped. Check the instance in the Spork workbench or with the spork command."

// TestAnEngineThatIsGoneEndsAResponsesStream: when the engine that the load made
// ready is gone, a stream of /v1/responses ends with the two events, numbered
// 0 and 1, and the record has 502 and upstream_unreachable.
func TestAnEngineThatIsGoneEndsAResponsesStream(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.engines[modelBeta.ID].Server.Close()
	obs := &observed{}
	r, _ := observedDemandRig(t, f, obs)

	resp, body := r.send(http.MethodPost, "/v1/responses", responsesBody("beta-3b", true))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
	}
	checkResponsesEnd(t, body, responsesEnd(0, `"server_error"`, "server_error", "server_error", unreachableText, ""))
	gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
	if got := obs.all()[0]; got.Status != http.StatusBadGateway || got.Code != "upstream_unreachable" {
		t.Errorf("record = status %d, code %q; want 502 and upstream_unreachable", got.Status, got.Code)
	}
}

// TestAFailedLoadEndsAResponsesStream: a stream of /v1/responses whose load
// failed ends with the two events. The failure fields are in the nested error
// only, and the record has 503 and model_load_failed.
func TestAFailedLoadEndsAResponsesStream(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.readyErr = refusedLoad(false); f.failModel = modelBeta.ID })
	obs := &observed{}
	r, _ := observedDemandRig(t, f, obs)

	resp, body := r.send(http.MethodPost, "/v1/responses", responsesBody("beta-3b", true))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
	}
	const message = "Spork could not load the model in the model field: the failure class is refused_setting. The engine refused the model or its launch settings, so the same load fails again. The Spork workbench shows the log."
	const extra = `,"failure_class":"refused_setting","failure_code":"engine_exited","failed_at":"2031-03-04T05:06:07Z"`
	checkResponsesEnd(t, body, responsesEnd(0, `"server_error"`, "server_error", "server_error", message, extra))
	for _, text := range []string{"model_load_failed", "[DONE]"} {
		if strings.Contains(body, text) {
			t.Errorf("the body holds %q, which the events of this route do not have", text)
		}
	}
	gatewaytest.Eventually(t, "the record of the request", func() bool { return len(obs.all()) == 1 })
	if got := obs.all()[0]; got.Status != http.StatusServiceUnavailable || got.Code != "model_load_failed" {
		t.Errorf("record = status %d, code %q; want 503 and model_load_failed", got.Status, got.Code)
	}
}

// TestAStopDuringAWaitEndsAResponsesStream: when Spork stops while a stream of
// /v1/responses waits for a load, the stream ends with the two events, numbered
// 0 and 1, and the log line has 503 and gateway_stopping.
func TestAStopDuringAWaitEndsAResponsesStream(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.KeepAlive = 10 * time.Millisecond })

	resp := r.open(context.Background(), http.MethodPost, "/v1/responses", responsesBody("beta-3b", true))
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	readEvent(t, br)
	d.BeginStop()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest: %v", err)
	}
	const message = "Spork is stopping, so the gateway takes no new request. Send the request again when Spork runs again."
	checkResponsesEnd(t, keepAliveText+string(rest), responsesEnd(0, `"server_error"`, "server_error", "server_error", message, ""))
	gatewaytest.Eventually(t, "the log line of the request", func() bool {
		return requestLine(r.logs.String(), "/v1/responses") != ""
	})
	line := requestLine(r.logs.String(), "/v1/responses")
	if !strings.Contains(line, "status=503") || !strings.Contains(line, "code=gateway_stopping") {
		t.Errorf("the log line = %q, want status=503 and code=gateway_stopping", line)
	}
}

// TestAStopDuringAResponsesReplyContinuesTheNumbers: when Spork stops during a
// reply of /v1/responses, the two events that end it go on the numbers of the
// engine's events. Only whole events of the engine pass, and no part of the
// next one.
func TestAStopDuringAResponsesReplyContinuesTheNumbers(t *testing.T) {
	const message = "Spork stopped while the model was answering, so the reply ends here. Send the request again when Spork runs again."
	event := func(name string, seq string, crlf bool) string {
		var s string
		if seq == "" {
			s = fmt.Sprintf("event: %s\ndata: {\"type\":%q}\n\n", name, name)
		} else {
			s = fmt.Sprintf("event: %s\ndata: {\"type\":%q,\"sequence_number\":%s}\n\n", name, name, seq)
		}
		if crlf {
			s = strings.ReplaceAll(s, "\n", "\r\n")
		}
		return s
	}
	const partial = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"del"
	tests := []struct {
		name     string
		reply    string
		wantNext int
	}{
		{
			name:     "two numbered events",
			reply:    event("response.created", "0", false) + event("response.in_progress", "1", false) + partial,
			wantNext: 2,
		},
		{
			name:     "CRLF line ends",
			reply:    event("response.created", "0", true) + event("response.in_progress", "1", true) + partial,
			wantNext: 2,
		},
		{
			name:     "events with no sequence number",
			reply:    event("response.created", "", false) + event("response.in_progress", "", false) + partial,
			wantNext: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, wrote := slowReply(t, tt.reply)
			f := fleetOf(t, url)
			r, d := demandRig(t, f)
			resp := r.open(context.Background(), http.MethodPost, "/v1/responses", responsesBody("alpha-7b", true))
			defer resp.Body.Close()
			br := bufio.NewReader(resp.Body)
			// Read by lines, because a blank line may end in a carriage return.
			for i := 0; i < 2; i++ {
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						t.Fatalf("read event %d: %v", i, err)
					}
					if line == "\n" || line == "\r\n" {
						break
					}
				}
			}
			select {
			case <-wrote:
			case <-time.After(10 * time.Second):
				t.Fatal("the engine did not write its reply")
			}
			d.CutAll()
			rest, err := io.ReadAll(br)
			if err != nil {
				t.Fatalf("read the rest: %v", err)
			}
			want := responsesEnd(tt.wantNext, `"server_error"`, "server_error", "server_error", message, "")
			if string(rest) != want {
				t.Errorf("the rest:\n got: %q\nwant: %q", rest, want)
			}
			gatewaytest.Eventually(t, "the log line of the request", func() bool {
				return requestLine(r.logs.String(), "/v1/responses") != ""
			})
			line := requestLine(r.logs.String(), "/v1/responses")
			if !strings.Contains(line, "status=200") || !strings.Contains(line, "code=gateway_stopping") {
				t.Errorf("the log line = %q, want status=200 and code=gateway_stopping", line)
			}
		})
	}
}

// TestAKnownFailureEndsAResponsesStream: a known failure refuses a load of
// /v1/responses. A stream ends with the two events, and the failure fields are
// in the nested error only, with no failed_at.
func TestAKnownFailureEndsAResponsesStream(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.prepareErr = errKnownFailure })
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/responses", responsesBody("beta-3b", false))
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"model_load_failed"`) {
		t.Errorf("plain: status %d, want 503 and model_load_failed: %s", resp.StatusCode, body)
	}

	resp, body = r.send(http.MethodPost, "/v1/responses", responsesBody("beta-3b", true))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 for a stream: %s", resp.StatusCode, body)
	}
	const extra = `,"failure_class":"model_known_failure","failure_code":"model_known_failure"`
	checkResponsesEnd(t, body, responsesEnd(0, `"server_error"`, "server_error", "server_error", knownFailureMessage, extra))
	for _, text := range []string{"model_load_failed", "[DONE]", "failed_at"} {
		if strings.Contains(body, text) {
			t.Errorf("the body holds %q, which the events of this refusal do not have", text)
		}
	}
}
