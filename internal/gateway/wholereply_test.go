package gateway_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// byteCase is one route with the reply of a raw engine. The replies hold the
// texts that a naive rewrite would change: an escaped error key, an error
// object in a text, the type server_error, and an event that names a failed
// response. The keys are unsorted and the spacing is odd, so a rewrite of the
// reply shows at once.
type byteCase struct {
	route   string
	request func(stream bool) string
	whole   string
	// stream is the whole event stream. The engine sends it in two parts, and
	// the first part ends inside the first event.
	stream string
}

// promptRequest is a request with the field of the prompt of its route.
func promptRequest(field string) func(bool) string {
	return func(stream bool) string {
		b, _ := json.Marshal(map[string]any{
			"model":  model,
			"stream": stream,
			field:    "tell me a story " + promptMarker,
		})
		return string(b)
	}
}

var byteCases = []byteCase{
	{
		route:   "/v1/chat/completions",
		request: func(stream bool) string { return chatBody(model, stream, 5) },
		whole:   `{ "id" : "c-1" , "object":"chat.completion", "choices" : [ { "index":0, "message" : { "role":"assistant", "content" : "a \"error\" of {\"error\" and server_error" } } ] , "usage":{"total_tokens":3,"prompt_tokens":1,"completion_tokens":2} }`,
		stream: "data: {\"id\":\"c-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a \\\"error\\\" of {\\\"error\\\"\"}}]}\n\n" +
			"data: {\"id\":\"c-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\" server_error\"}}]}\n\n" +
			"data: [DONE]\n\n",
	},
	{
		route:   "/v1/completions",
		request: promptRequest("prompt"),
		whole:   `{"object":"text_completion" , "id":"t-1","choices":[{"text":"x \"error\" {\"error\" server_error event: response.failed","index":0,"finish_reason":"stop"}],"usage":{"total_tokens":3,"prompt_tokens":1,"completion_tokens":2}}`,
		stream: "data: {\"id\":\"t-1\",\"choices\":[{\"text\":\"x \\\"error\\\" {\\\"error\\\"\",\"index\":0}]}\n\n" +
			"data: {\"id\":\"t-1\",\"choices\":[{\"text\":\" server_error event: response.failed\",\"index\":0}]}\n\n" +
			"data: [DONE]\n\n",
	},
	{
		route:   "/v1/messages",
		request: func(stream bool) string { return messagesBody(model, stream, 5) },
		whole:   `{ "type":"message", "id":"m-1" , "role" : "assistant", "content" : [ { "text" : "a \"error\" of {\"error\" and server_error", "type":"text" } ] , "usage":{"output_tokens":2,"input_tokens":1} , "stop_reason":"end_turn" }`,
		stream: "event: message_start\n" +
			"data: {\"type\":\"message_start\",\"message\":{\"id\":\"m-1\",\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
			"event: content_block_delta\n" +
			"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"a \\\"error\\\" of {\\\"error\\\" and server_error\"}}\n\n" +
			"event: message_stop\n" +
			"data: {\"type\":\"message_stop\"}\n\n",
	},
	{
		route:   "/v1/responses",
		request: promptRequest("input"),
		whole:   `{ "id":"r-1" , "object" : "response", "output_text":"event: response.failed \"error\" {\"error\" server_error", "error" : null , "usage" : {"input_tokens":1,"output_tokens":2,"total_tokens":3} }`,
		stream: "event: response.output_text.delta\n" +
			"data: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"delta\":\"event: response.failed \\\"error\\\" {\\\"error\\\"\"}\n\n" +
			"event: response.output_text.delta\n" +
			"data: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"delta\":\" server_error\"}\n\n" +
			"event: response.completed\n" +
			"data: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"id\":\"r-1\",\"error\":null}}\n\n",
	},
}

// rawTarget is the target of a raw engine at the address of url.
func rawTarget(url string) gateway.Target {
	return gateway.Target{
		InstanceID: "inst-1",
		ModelID:    "org/" + model,
		Names:      []string{model, "org/" + model},
		Endpoint:   engine.Endpoint{BaseURL: url, Key: engine.NewSecret(gatewaytest.Key)},
	}
}

// byteEngine is a raw engine that sends the reply of c, whole or as a stream
// in two parts.
func byteEngine(c byteCase, stream bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(c.whole)))
			_, _ = io.WriteString(w, c.whole)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		cut := strings.Index(c.stream, "\n\n") / 2
		_, _ = io.WriteString(w, c.stream[:cut])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		_, _ = io.WriteString(w, c.stream[cut:])
	})
}

// A successful reply reaches the client unchanged, byte for byte, with its
// Content-Type and, for a whole reply, its Content-Length. Its record has the
// status 200.
func TestASuccessfulReplyPassesByteForByte(t *testing.T) {
	for _, c := range byteCases {
		for _, stream := range []bool{false, true} {
			name := c.route + " whole"
			want := c.whole
			wantType := "application/json"
			if stream {
				name = c.route + " stream"
				want = c.stream
				wantType = "text/event-stream"
			}
			t.Run(name, func(t *testing.T) {
				e := httptest.NewServer(byteEngine(c, stream))
				t.Cleanup(e.Close)
				obs := &observed{}
				r := newRig(t, []gateway.Target{rawTarget(e.URL)}, func(o *gateway.Options) { o.Observer = obs })

				resp, body := r.send(http.MethodPost, c.route, c.request(stream))
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("status = %d, want 200: %s", resp.StatusCode, body)
				}
				if got := resp.Header.Get("Content-Type"); got != wantType {
					t.Errorf("Content-Type = %q, want %q", got, wantType)
				}
				if !stream {
					if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
						t.Errorf("Content-Length = %q, want %d", got, len(want))
					}
				}
				if body != want {
					t.Errorf("the reply changed:\n got: %q\nwant: %q", body, want)
				}

				gatewaytest.Eventually(t, "the record of the request", func() bool {
					return len(obs.all()) == 1
				})
				if rec := obs.all()[0]; rec.Status != http.StatusOK || rec.Code != "" {
					t.Errorf("record = status %d, code %q; want 200 and no code", rec.Status, rec.Code)
				}
			})
		}
	}
}
