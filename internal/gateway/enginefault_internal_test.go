package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// fixedMessage is engineErrorMessage as it appears in a JSON string.
const fixedMessage = `"` + engineErrorMessage + `"`

func TestWithEngineCode(t *testing.T) {
	const plain = `"an illegal memory access was encountered"`
	tests := []struct {
		name, in, want string
	}{
		{
			name: "a Basalt error, compact",
			in:   `{"error":{"message":"an illegal memory access was encountered","type":"server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + plain + `,"type":"server_error"}}`,
		},
		{
			name: "a Basalt error, with spaces",
			in:   `{"error": {"message": "an illegal memory access was encountered", "type": "server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + plain + `,"type":"server_error"}}`,
		},
		{
			name: "an Anthropic error",
			in:   `{"type":"error","error":{"type":"api_error","message":"an illegal memory access was encountered"}}`,
			want: `{"error":{"code":"engine_error","message":` + plain + `,"type":"api_error"},"type":"error"}`,
		},
		{name: "an error without a type stays", in: `{"error":{}}`, want: `{"error":{}}`},
		{
			name: "an invalid_request_error stays",
			in:   `{"error":{"message":"bad input","type":"invalid_request_error"}}`,
			want: `{"error":{"message":"bad input","type":"invalid_request_error"}}`,
		},
		{
			name: "a grammar refusal stays with its message",
			in:   `{"error":{"message":"grammar: unexpected end of input","type":"server_error"}}`,
			want: `{"error":{"message":"grammar: unexpected end of input","type":"server_error"}}`,
		},
		{
			name: "a long context refusal with a quoted setting stays",
			in:   `{"error":{"message":"request exceeds the context window: prompt (13112 tokens) needs \"fit-max-tokens\" lowered","type":"server_error"}}`,
			want: `{"error":{"message":"request exceeds the context window: prompt (13112 tokens) needs \"fit-max-tokens\" lowered","type":"server_error"}}`,
		},
		{
			name: "a refusal with the type of an Anthropic error stays",
			in:   `{"type":"error","error":{"type":"api_error","message":"prompt is too long: 9000 tokens > 4096 maximum"}}`,
			want: `{"type":"error","error":{"type":"api_error","message":"prompt is too long: 9000 tokens > 4096 maximum"}}`,
		},
		{
			name: "a message with a path gets the fixed message",
			in:   `{"error":{"message":"failed in models\\x.gguf","type":"server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + fixedMessage + `,"type":"server_error"}}`,
		},
		{
			name: "a message with a quote gets the fixed message",
			in:   `{"error":{"message":"the prompt \"x\" failed","type":"server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + fixedMessage + `,"type":"server_error"}}`,
		},
		{
			name: "a message of 161 characters gets the fixed message",
			in:   `{"error":{"message":"` + strings.Repeat("a", 161) + `","type":"server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + fixedMessage + `,"type":"server_error"}}`,
		},
		{
			name: "a message that is not text gets the fixed message",
			in:   `{"error":{"message":{"x":1},"type":"server_error"}}`,
			want: `{"error":{"code":"engine_error","message":` + fixedMessage + `,"type":"server_error"}}`,
		},
		{
			name: "the engine's own code stays",
			in:   `{"error":{"code":"x","message":"m"}}`,
			want: `{"error":{"code":"x","message":"m"}}`,
		},
		{
			name: "a code as a number stays",
			in:   `{"error":{"code":7,"message":"m"}}`,
			want: `{"error":{"code":7,"message":"m"}}`,
		},
		{
			name: "a code as null stays",
			in:   `{"error":{"code":null,"message":"m"}}`,
			want: `{"error":{"code":null,"message":"m"}}`,
		},
		{name: "an error as a string stays", in: `{"error":"boom"}`, want: `{"error":"boom"}`},
		{name: "an error that is null stays", in: `{"error":null}`, want: `{"error":null}`},
		{name: "no JSON stays", in: `not json`, want: `not json`},
		{name: "an array stays", in: `[{"error":{}}]`, want: `[{"error":{}}]`},
		{
			name: "an error nested deeper stays",
			in:   `{"data":{"error":{"message":"m"}}}`,
			want: `{"data":{"error":{"message":"m"}}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(withEngineCode([]byte(tt.in)))
			if got != tt.want {
				t.Errorf("withEngineCode(%s)\n got %s\nwant %s", tt.in, got, tt.want)
			}
		})
	}
}

// flowReply returns a reply of an engine that the proxy copies, with the flow
// of a request of which the head was sent (started) or not.
func flowReply(status int, contentType, body string, started bool) *http.Response {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx := context.WithValue(req.Context(), flowKey{}, &flow{started: started, call: &call{}})
	header := http.Header{}
	header.Set("Content-Type", contentType)
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req.WithContext(ctx),
	}
}

const basaltFault = `{"error":{"message":"an illegal memory access was encountered","type":"server_error"}}`

// A failure that comes before the head of the reply gets the code in its body,
// and keeps its status.
func TestAFailureBeforeTheHeadGetsTheCode(t *testing.T) {
	res := flowReply(http.StatusInternalServerError, "application/json", basaltFault, false)
	if err := watchEnd(res); err != nil {
		t.Fatalf("watchEnd: %v", err)
	}
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", res.StatusCode)
	}
	if !strings.Contains(string(data), `"code":"engine_error"`) {
		t.Errorf("body has no engine_error: %s", data)
	}
	if got := res.Header.Get("Content-Length"); got != "" && got != strconv.Itoa(len(data)) {
		t.Errorf("Content-Length = %s, want %d", got, len(data))
	}
	if res.ContentLength != int64(len(data)) && res.ContentLength != -1 {
		t.Errorf("ContentLength = %d, want %d", res.ContentLength, len(data))
	}
}

// A failure after the head went out cannot change the status. The client
// gets the failure as an event of the stream that it already has, with the
// code.
func TestAFailureAfterTheHeadIsAnEventWithTheCode(t *testing.T) {
	res := flowReply(http.StatusInternalServerError, "application/json", basaltFault, true)
	if err := watchEnd(res); err != nil {
		t.Fatalf("watchEnd: %v", err)
	}
	data, _ := io.ReadAll(res.Body)
	if !strings.HasPrefix(string(data), "data: ") || !strings.HasSuffix(string(data), "\n\n") {
		t.Errorf("body is not one event: %q", data)
	}
	if strings.Count(string(data), `"code":"engine_error"`) != 1 {
		t.Errorf("body has the code %d times, want once: %s", strings.Count(string(data), `"code"`), data)
	}
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", res.Header.Get("Content-Type"))
	}
}

// A wrong request, with a status below 500, passes unchanged. Before the head
// it is the body as the engine sent it, and after the head its event.
func TestA400OfTheEnginePassesUnchanged(t *testing.T) {
	const bad = `{"error":{"message":"bad prompt","type":"invalid_request_error"}}`
	t.Run("before the head", func(t *testing.T) {
		res := flowReply(http.StatusBadRequest, "application/json", bad, false)
		if err := watchEnd(res); err != nil {
			t.Fatalf("watchEnd: %v", err)
		}
		if data, _ := io.ReadAll(res.Body); string(data) != bad {
			t.Errorf("body = %s, want %s", data, bad)
		}
	})
	t.Run("after the head", func(t *testing.T) {
		res := flowReply(http.StatusBadRequest, "application/json", bad, true)
		if err := watchEnd(res); err != nil {
			t.Fatalf("watchEnd: %v", err)
		}
		data, _ := io.ReadAll(res.Body)
		if strings.Contains(string(data), "engine_error") {
			t.Errorf("a 400 got the code: %s", data)
		}
	})
}

// An error event of a stream gets the code, and the rest of the stream stays
// byte for byte.
func TestAnErrorEventGetsTheCode(t *testing.T) {
	const chunk = `data: {"id":"c1","choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
	const fault = `data: {"error":{"message":"an illegal memory access was encountered","type":"server_error"}}` + "\n\n"
	const done = "data: [DONE]\n\n"
	const coded = `data: {"error":{"code":"engine_error","message":"an illegal memory access was encountered","type":"server_error"}}` + "\n\n"

	tests := []struct {
		name   string
		status int
		writes []string
		want   string
	}{
		{name: "one write", status: http.StatusOK, writes: []string{chunk + fault + done}, want: chunk + coded + done},
		{
			name: "CRLF", status: http.StatusOK,
			writes: []string{strings.ReplaceAll(chunk+fault+done, "\n", "\r\n")},
			want:   strings.ReplaceAll(chunk+coded+done, "\n", "\r\n"),
		},
		{
			name: "split in two writes", status: http.StatusOK,
			writes: []string{chunk + fault[:30], fault[30:] + done},
			want:   chunk + coded + done,
		},
		{name: "an error of the engine with status 500", status: http.StatusInternalServerError, writes: []string{fault}, want: coded},
		{name: "an error event with status 400 passes", status: http.StatusBadRequest, writes: []string{fault}, want: fault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "text/event-stream")
			ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf("/v1/chat/completions")}
			ew.WriteHeader(tt.status)
			for _, w := range tt.writes {
				if n, err := ew.Write([]byte(w)); err != nil || n != len(w) {
					t.Fatalf("Write = %d, %v; want %d and no error", n, err, len(w))
				}
			}
			ew.flushHeld()
			if got := rec.Body.String(); got != tt.want {
				t.Errorf("stream\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// A token of a reply that holds the word error stays as it is.
func TestATokenThatHoldsTheWordErrorPasses(t *testing.T) {
	const event = `data: {"id":"c1","choices":[{"delta":{"content":"say \"error\" now"}}]}` + "\n\n"
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf("/v1/chat/completions")}
	ew.WriteHeader(http.StatusOK)
	if _, err := ew.Write([]byte(event)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := rec.Body.String(); got != event {
		t.Errorf("event changed:\n got %q\nwant %q", got, event)
	}
}

// A large error of the engine passes with every byte, and so does a body that
// breaks off: the reader gives back what it read, then the error.
func TestALargeErrorPassesUnchanged(t *testing.T) {
	large := `{"error":{"message":"` + strings.Repeat("a", 65<<10) + `","type":"server_error"}}`
	res := flowReply(http.StatusInternalServerError, "application/json", large, false)
	codeEngineReply(res, "/v1/chat/completions")
	data, err := io.ReadAll(res.Body)
	if err != nil || string(data) != large {
		t.Errorf("large body: %d bytes, err %v; want the %d bytes of the engine", len(data), err, len(large))
	}
}

func TestAnEngineBodyThatBreaksOffPassesWhatWasRead(t *testing.T) {
	part := `{"error":{"message":"half`
	res := flowReply(http.StatusInternalServerError, "application/json", "", false)
	res.Body = io.NopCloser(io.MultiReader(strings.NewReader(part), errReader{}))
	codeEngineReply(res, "/v1/chat/completions")
	data, err := io.ReadAll(res.Body)
	if string(data) != part || err == nil {
		t.Errorf("read %q, %v; want %q and the read error", data, err, part)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("the engine went away") }

// An error body that cannot be read keeps the status of the engine in the
// flow. The stream had sent 200, so without it a client that leaves here is
// recorded as 200. The error was not read whole, so it gets no code.
func TestAnErrorThatCannotBeReadKeepsItsStatus(t *testing.T) {
	part := `{"error":{"message":"half`
	res := flowReply(http.StatusInternalServerError, "application/json", "", true)
	res.Body = io.NopCloser(io.MultiReader(strings.NewReader(part), errReader{}))
	if err := watchEnd(res); err == nil {
		t.Fatal("watchEnd: no error, want the read error of the body")
	}
	f := res.Request.Context().Value(flowKey{}).(*flow)
	if f.call.failed != http.StatusInternalServerError {
		t.Errorf("call.failed = %d, want 500", f.call.failed)
	}
	if f.call.code != "" {
		t.Errorf("call.code = %q, want none: the error was not read whole", f.call.code)
	}
}

// A refusal of the request inside a stream keeps its bytes, even when its type
// is server_error, its text is not plain, or the stream has the status 200.
func TestAStreamRefusalKeepsItsBytes(t *testing.T) {
	const done = "data: [DONE]\n\n"
	tests := []struct {
		name, event string
	}{
		{"a grammar error", `data: {"error":{"message":"grammar: unexpected end of input","type":"server_error"}}` + "\n\n"},
		{"a long context refusal with a quoted setting",
			`data: {"error":{"message":"request exceeds the context window: prompt (13112 tokens) needs \"fit-max-tokens\" lowered","type":"server_error"}}` + "\n\n"},
		{"an invalid_request_error", `data: {"error":{"message":"bad input","type":"invalid_request_error"}}` + "\n\n"},
		{"an Anthropic refusal", "event: error\n" +
			`data: {"type":"error","error":{"type":"api_error","message":"prompt is too long: 9000 tokens > 4096 maximum"}}` + "\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "text/event-stream")
			ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf("/v1/chat/completions")}
			ew.WriteHeader(http.StatusOK)
			in := tt.event + done
			if _, err := ew.Write([]byte(in)); err != nil {
				t.Fatalf("Write: %v", err)
			}
			if got := rec.Body.String(); got != in {
				t.Errorf("the refusal changed:\n got %q\nwant %q", got, in)
			}
		})
	}
}

// A stream error of the measured engine failure still gets the code.
func TestAStreamFailureOfTheEngineGetsTheCode(t *testing.T) {
	const in = `data: {"error":{"message":"mistral5 stream_step: an illegal memory access was encountered","type":"server_error"}}` + "\n\n"
	const want = `data: {"error":{"code":"engine_error","message":"mistral5 stream_step: an illegal memory access was encountered","type":"server_error"}}` + "\n\n"
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf("/v1/chat/completions")}
	ew.WriteHeader(http.StatusOK)
	if _, err := ew.Write([]byte(in)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := rec.Body.String(); got != want {
		t.Errorf("failure of the engine:\n got %q\nwant %q", got, want)
	}
}

// replyOf returns a JSON reply of an engine with the headers given.
func replyOf(status int, headers map[string]string, body string) *http.Response {
	header := http.Header{"Content-Type": {"application/json"}}
	for k, v := range headers {
		header.Set(k, v)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

// A 503 with Retry-After is the engine that starts or pauses: it gets no code,
// whatever its type. A dead engine answers 503 without Retry-After, and keeps
// the code. A type that is no engine failure gets no code either.
func TestA503AnswersTheCodeOnlyWhenTheEngineFailed(t *testing.T) {
	const busy = `{"error":{"message":"the engine is starting","type":"server_error"}}`
	const overloaded = `{"type":"error","error":{"type":"overloaded_error","message":"the queue is full"}}`
	const dead = `{"error":{"message":"an illegal memory access was encountered","type":"server_error"}}`
	tests := []struct {
		name    string
		headers map[string]string
		body    string
		coded   bool
	}{
		{"a starting engine with Retry-After", map[string]string{"Retry-After": "5"}, busy, false},
		{"a server_error with Retry-After", map[string]string{"Retry-After": "5"}, dead, false},
		{"an overloaded queue with Retry-After", map[string]string{"Retry-After": "5"}, overloaded, false},
		{"an overloaded queue without Retry-After", nil, overloaded, false},
		{"a dead engine without Retry-After", nil, dead, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := replyOf(http.StatusServiceUnavailable, tt.headers, tt.body)
			codeEngineReply(res, "/v1/chat/completions")
			data, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			got := strings.Contains(string(data), `"code":"engine_error"`)
			if got != tt.coded {
				t.Errorf("coded = %v, want %v: %s", got, tt.coded, data)
			}
			if !tt.coded && (string(data) != tt.body || res.Header.Get("Content-Length") != "") {
				t.Errorf("a reply with no code changed: %s; Content-Length %q", data, res.Header.Get("Content-Length"))
			}
		})
	}
}

// A response.failed event is a failure of the engine unless its message is a
// refusal of the request. Each form of the event is read on its own, and a
// text of a reply never looks like the event line.
func TestFailedResponse(t *testing.T) {
	const failed = `data: {"type":"response.failed","sequence_number":1,"response":{"id":"r-1","error":{"code":"server_error","message":"an illegal memory access was encountered"}}}`
	const refusal = `data: {"type":"response.failed","sequence_number":1,"response":{"id":"r-1","error":{"code":"server_error","message":"request exceeds the context window: prompt (13112 tokens)"}}}`
	const delta = `data: {"type":"response.output_text.delta","sequence_number":2,"delta":"event: response.failed\n\"code\":\"server_error\""}`
	tests := []struct {
		name, events string
		want         bool
	}{
		{"a failed event", "event: response.failed\n" + failed + "\n\n", true},
		{"a failed event with CRLF", "event: response.failed\r\n" + failed + "\r\n\r\n", true},
		{"a data line with no space", "event: response.failed\ndata:" + failed[len("data: "):] + "\n\n", true},
		{"a failure in a later event", "event: response.created\ndata: {}\n\nevent: response.failed\n" + failed + "\n\n", true},
		{"a refusal", "event: response.failed\n" + refusal + "\n\n", false},
		{"a rate limit", "event: response.failed\n" + strings.Replace(failed, "server_error", "rate_limit_exceeded", 1) + "\n\n", false},
		{"an event without data", "event: response.failed\n\n", false},
		{"data of an event that has no name", "event: response.failed\n\ndata: " + failed[len("data: "):] + "\n\n", false},
		{"bad JSON", "event: response.failed\ndata: {\"type\":\n\n", false},
		{"a text that holds the event line", "event: response.output_text.delta\n" + delta + "\n\n", false},
		{"a completed stream", "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", false},
		{"no event at all", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := failedResponse([]byte(tt.events)); got != tt.want {
				t.Errorf("failedResponse = %v, want %v", got, tt.want)
			}
		})
	}
}

// An event that arrives in two writes is read whole: the writer holds the
// first part until the blank line that ends the event.
func TestAResponsesEventSplitOverTwoWritesIsAFailure(t *testing.T) {
	const event = "event: response.failed\ndata: {\"type\":\"response.failed\",\"sequence_number\":1,\"response\":{\"id\":\"r-1\",\"error\":{\"code\":\"server_error\",\"message\":\"an illegal memory access was encountered\"}}}\n\n"
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf(responsesRoute), responses: true}
	ew.WriteHeader(http.StatusOK)
	_, _ = ew.Write([]byte(event[:20]))
	_, _ = ew.Write([]byte(event[20:]))
	if !ew.failed {
		t.Errorf("the split event is no failure")
	}
	if rec.Body.String() != event {
		t.Errorf("the reply changed:\n got: %q\nwant: %q", rec.Body.String(), event)
	}
}
