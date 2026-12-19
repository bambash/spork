package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUsageOfEachAPIShape(t *testing.T) {
	const openAIStreamTail = `data: {"choices":[{"delta":{"content":"hi"}}],"usage":null}` + "\n\n" +
		`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":3}}` + "\n\n" +
		"data: [DONE]\n\n"
	const messageStart = `event: message_start` + "\n" +
		`data: {"type":"message_start","message":{"usage":{"input_tokens":7,"cache_read_input_tokens":5,"output_tokens":1}}}` + "\n\n"
	const messageDelta = `event: message_delta` + "\n" +
		`data: {"type":"message_delta","usage":{"output_tokens":20}}` + "\n\n"
	const whole = `{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":12,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":4}}}`

	tests := []struct {
		name       string
		route      string
		head, tail string
		want       TokenCounts
	}{
		{"an OpenAI whole reply", "/v1/chat/completions", whole, whole,
			TokenCounts{Known: true, Prompt: 12, Cached: 4, Output: 5}},
		{"an OpenAI stream with usage", "/v1/chat/completions", "data: {}\n\n", openAIStreamTail,
			TokenCounts{Known: true, Prompt: 9, Output: 3}},
		{"an OpenAI stream without usage", "/v1/chat/completions", "data: {}\n\n",
			`data: {"choices":[],"usage":null}` + "\n\n" + "data: [DONE]\n\n", TokenCounts{}},
		{"an Anthropic stream", "/v1/messages", messageStart, messageDelta,
			TokenCounts{Known: true, Prompt: 12, Cached: 5, Output: 20}},
		{"a Responses reply", "/v1/responses",
			`{"usage":{"input_tokens":30,"input_tokens_details":{"cached_tokens":10},"output_tokens":4}}`,
			`{"usage":{"input_tokens":30,"input_tokens_details":{"cached_tokens":10},"output_tokens":4}}`,
			TokenCounts{Known: true, Prompt: 30, Cached: 10, Output: 4}},
		{"a text that quotes a usage object", "/v1/chat/completions",
			`{"choices":[{"message":{"content":"a \"usage\": {\"prompt_tokens\": 999} here"}}],` +
				`"usage":{"prompt_tokens":3,"completion_tokens":2}}`,
			`{"choices":[{"message":{"content":"a \"usage\": {\"prompt_tokens\": 999} here"}}],` +
				`"usage":{"prompt_tokens":3,"completion_tokens":2}}`,
			TokenCounts{Known: true, Prompt: 3, Output: 2}},
		{"a tail that starts inside a usage object", "/v1/chat/completions", "",
			`ompt_tokens":1},"x":1}` + "\n" + `"usage":{"prompt_tokens":6,"completion_tokens":2}}`,
			TokenCounts{Known: true, Prompt: 6, Output: 2}},
		{"a negative count is unknown", "/v1/chat/completions", "", `{"choices":[],"usage":{"prompt_tokens":-5,"completion_tokens":3}}`,
			TokenCounts{}},
		{"a count near the 64-bit limit is capped", "/v1/chat/completions", "",
			`{"usage":{"prompt_tokens":9223372036854775807,"completion_tokens":3}}`,
			TokenCounts{Known: true, Prompt: maxCount, Output: 3}},
		{"the Anthropic input sum saturates", "/v1/messages", "",
			`{"usage":{"input_tokens":9223372036854775807,"cache_read_input_tokens":9223372036854775807,"output_tokens":2}}`,
			TokenCounts{Known: true, Prompt: maxCount, Cached: maxCount, Output: 2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := usageOf(tc.route, []byte(tc.head), []byte(tc.tail))
			if got != tc.want {
				t.Errorf("usageOf = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTapKeepsABoundedHeadAndTail(t *testing.T) {
	rec := httptest.NewRecorder()
	tp := &tap{ResponseWriter: rec, clock: systemClock{}}
	var all []byte
	for i := range 100 {
		chunk := bytes.Repeat([]byte{byte(i)}, 1<<10)
		all = append(all, chunk...)
		if n, err := tp.Write(chunk); err != nil || n != len(chunk) {
			t.Fatalf("Write %d = %d, %v", i, n, err)
		}
	}
	if len(tp.head) != tapHead || !bytes.Equal(tp.head, all[:tapHead]) {
		t.Errorf("head holds %d bytes, want the first %d", len(tp.head), tapHead)
	}
	if len(tp.tail) != tapTail || !bytes.Equal(tp.tail, all[len(all)-tapTail:]) {
		t.Errorf("tail holds %d bytes, want the last %d", len(tp.tail), tapTail)
	}
	if !bytes.Equal(rec.Body.Bytes(), all) {
		t.Errorf("the writer got %d bytes, want all %d unchanged", rec.Body.Len(), len(all))
	}
}

func TestTapSkipsKeepAliveComments(t *testing.T) {
	rec := httptest.NewRecorder()
	tp := &tap{ResponseWriter: rec, clock: systemClock{}}
	if _, err := tp.Write([]byte(keepAliveComment)); err != nil {
		t.Fatal(err)
	}
	if !tp.first.IsZero() || len(tp.head) != 0 {
		t.Errorf("a keep-alive comment counted: first %v, head %d bytes", tp.first, len(tp.head))
	}

	tp.Header().Set("Content-Type", "text/event-stream")
	if _, err := tp.Write([]byte("data: x\n\n")); err != nil {
		t.Fatal(err)
	}
	if tp.first.IsZero() || !tp.stream || string(tp.head) != "data: x\n\n" {
		t.Errorf("reply: first %v, stream %v, head %q", tp.first, tp.stream, tp.head)
	}
}

// The tap must reach the real writer through Unwrap, so that flushing a
// stream still works.
func TestTapUnwrapsToTheRealWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	var w http.ResponseWriter = &recorder{ResponseWriter: &tap{ResponseWriter: rec, clock: systemClock{}}}
	if got := tapOf(w); got == nil {
		t.Fatal("tapOf did not find the tap under the recorder")
	}
	if got := tapOf(rec); got != nil {
		t.Error("tapOf found a tap where there is none")
	}
}
