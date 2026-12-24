package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestTheOtherRoutesKeepTheirErrorEvent: the error that ends a stream of the
// OpenAI API and of the Anthropic API keeps its exact bytes. The Responses API
// has its own events (D1696), so it is not here.
func TestTheOtherRoutesKeepTheirErrorEvent(t *testing.T) {
	const stopping = "Spork stopped while the model was answering, so the reply ends here. Send the request again when Spork runs again."
	failedAt := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	failure := &LoadFailure{Class: "refused_setting", Code: "engine_exited", At: failedAt}
	const loadMessage = "Spork could not load the model in the model field: the failure class is refused_setting. The Spork workbench shows the log."
	const badRequest = `{"error":{"message":"bad","type":"invalid_request_error"}}`

	tests := []struct {
		name, path, cut, failed, engineBody string
		engineWant                          string
	}{
		{
			name: "the OpenAI chat", path: "/v1/chat/completions",
			cut:        "data: {\"error\":{\"message\":\"" + stopping + "\",\"type\":\"server_error\",\"param\":null,\"code\":\"gateway_stopping\"}}\n\n",
			failed:     "data: {\"error\":{\"message\":\"" + loadMessage + "\",\"type\":\"server_error\",\"param\":null,\"code\":\"model_load_failed\",\"failure_class\":\"refused_setting\",\"failure_code\":\"engine_exited\",\"failed_at\":\"2026-12-24T15:00:00Z\"}}\n\n",
			engineBody: "{\n  \"error\": {\n    \"message\": \"bad\",\n    \"type\": \"invalid_request_error\"\n  }\n}\n",
			engineWant: "data: " + badRequest + "\n\n",
		},
		{
			name: "the OpenAI completions", path: "/v1/completions",
			cut:        "data: {\"error\":{\"message\":\"" + stopping + "\",\"type\":\"server_error\",\"param\":null,\"code\":\"gateway_stopping\"}}\n\n",
			failed:     "data: {\"error\":{\"message\":\"" + loadMessage + "\",\"type\":\"server_error\",\"param\":null,\"code\":\"model_load_failed\",\"failure_class\":\"refused_setting\",\"failure_code\":\"engine_exited\",\"failed_at\":\"2026-12-24T15:00:00Z\"}}\n\n",
			engineBody: "{\n  \"error\": {\n    \"message\": \"bad\",\n    \"type\": \"invalid_request_error\"\n  }\n}\n",
			engineWant: "data: " + badRequest + "\n\n",
		},
		{
			name: "the Anthropic messages", path: "/v1/messages",
			cut:        "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + stopping + "\",\"code\":\"gateway_stopping\"}}\n\n",
			failed:     "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + loadMessage + "\",\"code\":\"model_load_failed\",\"failure_class\":\"refused_setting\",\"failure_code\":\"engine_exited\",\"failed_at\":\"2026-12-24T15:00:00Z\"}}\n\n",
			engineBody: "{\n  \"error\": {\n    \"message\": \"bad\",\n    \"type\": \"invalid_request_error\"\n  }\n}\n",
			engineWant: "event: error\ndata: " + badRequest + "\n\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tt.path, nil)

			rec := httptest.NewRecorder()
			writeStreamProblemWith(rec, r, cutReply, nil)
			if got := rec.Body.String(); got != tt.cut {
				t.Errorf("cut:\n got: %q\nwant: %q", got, tt.cut)
			}

			// After events, the sequence number of the error is the next one.
			rec = httptest.NewRecorder()
			writeStreamProblemAt(rec, r, cutReply, nil, 7)
			if got := rec.Body.String(); got != tt.cut {
				t.Errorf("cut after events:\n got: %q\nwant: %q", got, tt.cut)
			}

			rec = httptest.NewRecorder()
			writeStreamProblemWith(rec, r, failedLoadProblem(failure), failure)
			if got := rec.Body.String(); got != tt.failed {
				t.Errorf("failed load:\n got: %q\nwant: %q", got, tt.failed)
			}

			// A started stream whose engine answers 400: watchEnd leaves the
			// engine's error as one event in the form of the route.
			req := httptest.NewRequest(http.MethodPost, "http://engine.invalid"+tt.path, nil)
			f := &flow{call: &call{}, started: true}
			req = req.WithContext(context.WithValue(req.Context(), flowKey{}, f))
			res := &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(tt.engineBody)),
				Request:    req,
			}
			if err := watchEnd(res); err != nil {
				t.Fatalf("watchEnd: %v", err)
			}
			data, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatalf("read the body: %v", err)
			}
			if string(data) != tt.engineWant {
				t.Errorf("engine error:\n got: %q\nwant: %q", data, tt.engineWant)
			}
		})
	}
}

// TestResponsesEngineError: the error object of an engine body for the
// Responses API. A code of the engine stays, a code that is a number is no
// code, and a refusal with no code gets none.
func TestResponsesEngineError(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name       string
		status     int
		body       string
		wantType   string
		wantMsg    string
		wantCode   *string
		wantParam  *string
		skipParams bool
	}{
		{name: "a number as code", status: 400, body: `{"error":{"message":"bad","type":"invalid_request_error","code":400}}`,
			wantType: "invalid_request_error", wantMsg: "bad"},
		{name: "an error that is a text", status: 400, body: `{"error":"bad input"}`,
			wantType: "invalid_request_error", wantMsg: "bad input"},
		{name: "a message at the root", status: 400, body: `{"message":"bad input"}`,
			wantType: "invalid_request_error", wantMsg: "bad input"},
		{name: "a body with no error, with 400", status: 400, body: `{"detail":"x"}`,
			wantType: "invalid_request_error", wantMsg: engineRefusedMessage},
		{name: "a body with no error, with 500", status: 500, body: `{"detail":"x"}`,
			wantType: "server_error", wantMsg: engineErrorMessage, wantCode: str("server_error")},
		{name: "a JSON array", status: 500, body: `[1,2]`,
			wantType: "server_error", wantMsg: engineErrorMessage, wantCode: str("server_error")},
		{name: "a refusal with no code, with 500", status: 500,
			body:     `{"error":{"message":"request exceeds the context window: prompt (13112 tokens)","type":"server_error"}}`,
			wantType: "server_error", wantMsg: "request exceeds the context window: prompt (13112 tokens)"},
		{name: "a param stays", status: 400,
			body:     `{"error":{"message":"m","type":"invalid_request_error","param":"input","code":"x"}}`,
			wantType: "invalid_request_error", wantMsg: "m", wantCode: str("x"), wantParam: str("input")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := responsesEngineError(tt.status, []byte(tt.body))
			if e.Type != tt.wantType || e.Message != tt.wantMsg {
				t.Errorf("type %q message %q, want %q and %q", e.Type, e.Message, tt.wantType, tt.wantMsg)
			}
			if !sameText(e.Code, tt.wantCode) {
				t.Errorf("code = %v, want %v", textOrNil(e.Code), textOrNil(tt.wantCode))
			}
			if !sameText(e.Param, tt.wantParam) {
				t.Errorf("param = %v, want %v", textOrNil(e.Param), textOrNil(tt.wantParam))
			}
		})
	}
}

// sameText reports whether two pointers are both nil, or hold the same text.
func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func textOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// TestNextSequence: the sequence number that follows the last event of a write.
func TestNextSequence(t *testing.T) {
	tests := []struct {
		name   string
		events string
		next   int64
		want   int64
	}{
		{"none keeps the old value", "event: x\ndata: {\"type\":\"x\"}\n\n", 4, 4},
		{"one event", "event: a\ndata: {\"sequence_number\":2}\n\n", 0, 3},
		{"two events in one write", "data: {\"sequence_number\":2}\n\ndata: {\"sequence_number\":3}\n\n", 0, 4},
		{"a comment after an event", "data: {\"sequence_number\":2}\n\n: spork\n\n", 0, 3},
		{"CRLF line ends", "data: {\"sequence_number\":5}\r\n\r\n", 0, 6},
		{"a text that holds the key, escaped", "data: {\"type\":\"d\",\"sequence_number\":7,\"delta\":\"\\\"sequence_number\\\":99\"}\n\n", 0, 8},
		{"a line that is not JSON", "data: \"sequence_number\" is text\n\n", 4, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextSequence([]byte(tt.events), tt.next); got != tt.want {
				t.Errorf("nextSequence = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestTheResponsesEndPassesTheWriterUnchanged: the two events that
// responsesError builds pass the writer byte for byte, for a failure and for a
// wrong request, with the code null and with a code. The texts are written by
// hand, so a change of the builder, such as a code that gets omitempty, fails
// here. The record is set by forward, which
// TestAnEngineErrorAfterALoadEndsAResponsesStream covers.
func TestTheResponsesEndPassesTheWriterUnchanged(t *testing.T) {
	const msg = "a message"
	// The events of a failure with the code null. A wrong request differs only in its type.
	nullCode := "event: error\n" +
		`data: {"type":"error","sequence_number":0,"code":null,"message":"a message","param":null,"error":{"type":"server_error","code":null,"message":"a message","param":null}}` + "\n\n" +
		"event: response.failed\n" +
		`data: {"type":"response.failed","sequence_number":1,"response":{"object":"response","status":"failed","error":{"code":"server_error","message":"a message"}}}` + "\n\n"
	serverCode := "event: error\n" +
		`data: {"type":"error","sequence_number":0,"code":"server_error","message":"a message","param":null,"error":{"type":"server_error","code":"server_error","message":"a message","param":null}}` + "\n\n" +
		"event: response.failed\n" +
		`data: {"type":"response.failed","sequence_number":1,"response":{"object":"response","status":"failed","error":{"code":"server_error","message":"a message"}}}` + "\n\n"
	wrongNullCode := strings.Replace(nullCode, `"type":"server_error","code":null`, `"type":"invalid_request_error","code":null`, 1)
	wrongServerCode := strings.Replace(serverCode, `"type":"server_error","code":"server_error"`, `"type":"invalid_request_error","code":"server_error"`, 1)

	tests := []struct {
		name   string
		status int
		typ    string
		code   *string
		want   string
	}{
		{"a failure with the code null", http.StatusInternalServerError, "server_error", nil, nullCode},
		{"a failure with the code server_error", http.StatusInternalServerError, "server_error", textPointer("server_error"), serverCode},
		{"a wrong request with the code null", http.StatusBadRequest, "invalid_request_error", nil, wrongNullCode},
		{"a wrong request with the code server_error", http.StatusBadRequest, "invalid_request_error", textPointer("server_error"), wrongServerCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := responsesError{Type: tt.typ, Code: tt.code, Message: msg}.events(0)
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "text/event-stream")
			ew := &eventWriter{ResponseWriter: rec, responses: true, isEnd: endMarkerOf(responsesRoute)}
			ew.WriteHeader(tt.status)
			if _, err := ew.Write([]byte(events)); err != nil {
				t.Fatalf("write: %v", err)
			}
			if got := rec.Body.String(); got != tt.want {
				t.Errorf("the writer changed the events:\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}
