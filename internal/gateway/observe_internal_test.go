package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
	const text = `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
	if _, err := tp.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if tp.first.IsZero() || !tp.stream || string(tp.head) != text {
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

// countingClock returns a time one second later on each read, so a test can
// see which write took the clock.
type countingClock struct {
	base  time.Time
	reads int
}

func (c *countingClock) Now() time.Time {
	c.reads++
	return c.base.Add(time.Duration(c.reads) * time.Second)
}

func (c *countingClock) Sleep(context.Context, time.Duration) error { return nil }

func TestTapDoesNotCountAPromptReport(t *testing.T) {
	const (
		report = `data: {"choices":[{"delta":{"role":"assistant"}}],"prompt_progress":{"total":9,"cache":0,"processed":3,"time_ms":5}}` + "\n\n"
		text   = `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
		quoted = `data: {"choices":[{"delta":{"content":"a \"prompt_progress\" word"}}]}` + "\n\n"
		broke  = `data: {"error":{"message":"the engine stopped","type":"server_error"}}` + "\n\n"
	)
	// write sends the writes in order to a tap of an event stream and
	// returns the tap and the clock.
	write := func(t *testing.T, writes ...string) (*tap, *countingClock) {
		t.Helper()
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "text/event-stream")
		clock := &countingClock{base: time.Unix(1000, 0)}
		tp := &tap{ResponseWriter: rec, clock: clock}
		for _, w := range writes {
			if _, err := tp.Write([]byte(w)); err != nil {
				t.Fatal(err)
			}
		}
		return tp, clock
	}

	t.Run("a report alone is not the first byte", func(t *testing.T) {
		tp, _ := write(t, report, report, report)
		if !tp.first.IsZero() || !tp.stream {
			t.Errorf("first = %v, stream = %v; want no first byte in an event stream", tp.first, tp.stream)
		}
	})
	t.Run("the next text is the first byte", func(t *testing.T) {
		tp, clock := write(t, report, report, report, text)
		if want := clock.base.Add(time.Second); !tp.first.Equal(want) {
			t.Errorf("first = %v, want the time of the text %v", tp.first, want)
		}
	})
	t.Run("a write with a report and a text is the first byte", func(t *testing.T) {
		tp, _ := write(t, report+text)
		if tp.first.IsZero() {
			t.Error("the text in the same write does not count")
		}
	})
	t.Run("a reply text that holds the word does not count as a report", func(t *testing.T) {
		tp, _ := write(t, quoted)
		if tp.first.IsZero() {
			t.Error("a quoted word in a text is not the first byte")
		}
	})
	t.Run("an error after a report is not a first token", func(t *testing.T) {
		tp, _ := write(t, report, broke)
		if !tp.first.IsZero() {
			t.Errorf("first = %v, want none for a stream that failed after its report", tp.first)
		}
	})
	t.Run("an end marker after an error that followed a report is not a first token", func(t *testing.T) {
		tp, _ := write(t, report, broke, "data: [DONE]\n\n")
		if !tp.first.IsZero() {
			t.Errorf("first = %v, want none for a stream that ended after its error", tp.first)
		}
	})
	t.Run("an error is not a first token", func(t *testing.T) {
		tp, _ := write(t, broke)
		if !tp.first.IsZero() {
			t.Errorf("first = %v, want none for a stream that holds only an error", tp.first)
		}
	})
	t.Run("a report in a whole reply is not a stream", func(t *testing.T) {
		rec := httptest.NewRecorder()
		tp := &tap{ResponseWriter: rec, clock: &countingClock{base: time.Unix(1000, 0)}}
		if _, err := tp.Write([]byte(`{"prompt_progress":{"total":1}}`)); err != nil {
			t.Fatal(err)
		}
		if tp.first.IsZero() {
			t.Error("a whole reply with the word counts no first byte")
		}
	})
}

// TestHoldsContent checks which writes of a stream hold a token of the reply.
// The events are the ones of the four API shapes that the tap sees.
func TestHoldsContent(t *testing.T) {
	tests := []struct {
		name  string
		write string
		want  bool
	}{
		{"a chat role chunk with an empty text", `data: {"choices":[{"delta":{"role":"assistant","content":""}}]}` + "\n\n", false},
		{"a chat role chunk with a null text", `data: {"choices":[{"delta":{"role":"assistant","content":null}}]}` + "\n\n", false},
		{"a chat text", `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n", true},
		{"a chat reasoning_content", `data: {"choices":[{"delta":{"reasoning_content":"hm"}}]}` + "\n\n", true},
		{"a chat reasoning", `data: {"choices":[{"delta":{"reasoning":"hm"}}]}` + "\n\n", true},
		{"a chat tool call with a name and empty arguments", `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"save","arguments":""}}]}}]}` + "\n\n", true},
		{"a chat with an empty tool_calls list", `data: {"choices":[{"delta":{"tool_calls":[]}}]}` + "\n\n", false},
		{"a chat finish chunk", `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n", false},
		{"a chat usage chunk", `data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":3}}` + "\n\n", false},
		{"the end marker", "data: [DONE]\n\n", false},
		{"a Messages message_start", `event: message_start` + "\n" + `data: {"type":"message_start","message":{"content":[],"usage":{"input_tokens":7}}}` + "\n\n", false},
		{"a Messages ping", `event: ping` + "\n" + `data: {"type":"ping"}` + "\n\n", false},
		{"a Messages text block that opens", `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n", false},
		{"a Messages thinking block that opens", `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}` + "\n\n", false},
		{"a Messages tool_use block that opens", `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"save","input":{}}}` + "\n\n", true},
		{"a Messages text_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}` + "\n\n", true},
		{"a Messages thinking_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}` + "\n\n", true},
		{"a Messages input_json_delta with an empty part", `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":""}}` + "\n\n", false},
		{"a Messages input_json_delta with a part", `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"a"}}` + "\n\n", true},
		{"a Messages signature_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"abc"}}` + "\n\n", false},
		{"a Responses response.created", `data: {"type":"response.created","sequence_number":0,"response":{"id":"r","output":[]}}` + "\n\n", false},
		{"a Responses response.in_progress", `data: {"type":"response.in_progress","sequence_number":1,"response":{"id":"r"}}` + "\n\n", false},
		{"a Responses message item that opens", `data: {"type":"response.output_item.added","sequence_number":2,"item":{"type":"message","content":[]}}` + "\n\n", false},
		{"a Responses reasoning item that opens", `data: {"type":"response.output_item.added","sequence_number":2,"item":{"type":"reasoning","summary":[]}}` + "\n\n", false},
		{"a Responses function call item that opens", `data: {"type":"response.output_item.added","sequence_number":2,"item":{"type":"function_call","name":"save","arguments":""}}` + "\n\n", true},
		{"a Responses output text delta", `data: {"type":"response.output_text.delta","sequence_number":3,"delta":"hi"}` + "\n\n", true},
		{"a Responses reasoning text delta", `data: {"type":"response.reasoning_text.delta","sequence_number":3,"delta":"hm"}` + "\n\n", true},
		{"a Responses reasoning summary delta", `data: {"type":"response.reasoning_summary_text.delta","sequence_number":3,"delta":"s"}` + "\n\n", true},
		{"a Responses function arguments delta", `data: {"type":"response.function_call_arguments.delta","sequence_number":4,"delta":"{"}` + "\n\n", true},
		{"a Responses output text delta with an empty text", `data: {"type":"response.output_text.delta","sequence_number":3,"delta":""}` + "\n\n", false},
		{"a Responses response.completed", `data: {"type":"response.completed","sequence_number":9,"response":{"output":[]}}` + "\n\n", false},
		{"a Responses response.failed", `data: {"type":"response.failed","sequence_number":9,"response":{"error":null}}` + "\n\n", false},
		{"an opening event and a text in one write", `data: {"choices":[{"delta":{"role":"assistant","content":""}}]}` + "\n\n" +
			`data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n", true},
		{"a stream with CRLF line ends", "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n\r\n", true},
		{"half an event", `data: {"choices":[{"delta":{"content":"hi"`, false},
		{"a text that quotes tool_calls", `data: {"choices":[{"delta":{"role":"assistant","content":"say \"tool_calls\" here"}}]}` + "\n\n", true},
		{"an event that quotes tool_calls in another field", `data: {"type":"response.created","response":{"instructions":"\"tool_calls\""}}` + "\n\n", false},
		{"a content that is a list with one part", `data: {"choices":[{"delta":{"content":[{"type":"text","text":"hi"}]}}]}` + "\n\n", true},
		{"a content that is an empty list", `data: {"choices":[{"delta":{"content":[]}}]}` + "\n\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := firstContent([]byte(tt.write)); got != tt.want {
				t.Errorf("firstContent held = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestTheTapReadsTheClockOnce checks that a stream costs one clock read until
// its first token, and none after it.
func TestTheTapReadsTheClockOnce(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	clock := &countingClock{base: time.Unix(1000, 0)}
	tp := &tap{ResponseWriter: rec, clock: clock}
	writes := []string{
		`data: {"choices":[{"delta":{"role":"assistant","content":""}}]}` + "\n\n",
		`data: {"choices":[{"delta":{"content":"a"}}]}` + "\n\n",
		`data: {"choices":[{"delta":{"content":"b"}}]}` + "\n\n",
		`data: {"choices":[{"delta":{"content":"c"}}]}` + "\n\n",
	}
	for _, w := range writes {
		if _, err := tp.Write([]byte(w)); err != nil {
			t.Fatal(err)
		}
	}
	if clock.reads != 1 {
		t.Errorf("the clock was read %d times, want 1", clock.reads)
	}
	if want := clock.base.Add(time.Second); !tp.first.Equal(want) {
		t.Errorf("first = %v, want the time of the first text %v", tp.first, want)
	}
}

// TestFirstContentIsAToolCall checks which first content is a tool call with
// no text in it. Such a call can come whole at the end of a stream, so the
// reply has no speed (D1544).
func TestFirstContentIsAToolCall(t *testing.T) {
	const (
		chatCall = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"save","arguments":"{\"text\":\"hi\"}"}}]}}]}` + "\n\n"
		chatText = `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
	)
	tests := []struct {
		name       string
		write      string
		held, tool bool
	}{
		{"a chat tool call", chatCall, true, true},
		{"a chat tool call with an empty tool_calls list", `data: {"choices":[{"delta":{"tool_calls":[]}}]}` + "\n\n", false, false},
		{"a chat tool call and a text in one event", `data: {"choices":[{"delta":{"content":"hi","tool_calls":[{"index":0,"function":{"arguments":"{"}}]}}]}` + "\n\n", true, false},
		{"a chat text", chatText, true, false},
		{"a chat reasoning", `data: {"choices":[{"delta":{"reasoning_content":"hm"}}]}` + "\n\n", true, false},
		{"a chat role chunk", `data: {"choices":[{"delta":{"role":"assistant","content":""}}]}` + "\n\n", false, false},
		{"a Messages tool_use block that opens", `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"save","input":{}}}` + "\n\n", true, true},
		{"a Messages text block that opens", `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n", false, false},
		{"a Messages input_json_delta with a part", `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"a"}}` + "\n\n", true, true},
		{"a Messages input_json_delta with an empty part", `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":""}}` + "\n\n", false, false},
		{"a Messages text_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}` + "\n\n", true, false},
		{"a Messages thinking_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}` + "\n\n", true, false},
		{"a Responses function call item that opens", `data: {"type":"response.output_item.added","sequence_number":2,"item":{"type":"function_call","name":"save","arguments":""}}` + "\n\n", true, true},
		{"a Responses message item that opens", `data: {"type":"response.output_item.added","sequence_number":2,"item":{"type":"message","content":[]}}` + "\n\n", false, false},
		{"a Responses function arguments delta", `data: {"type":"response.function_call_arguments.delta","sequence_number":4,"delta":"{"}` + "\n\n", true, true},
		{"a Responses custom tool input delta", `data: {"type":"response.custom_tool_call_input.delta","sequence_number":4,"delta":"x"}` + "\n\n", true, true},
		{"a Responses output text delta", `data: {"type":"response.output_text.delta","sequence_number":3,"delta":"hi"}` + "\n\n", true, false},
		{"a tool call, then a text, in one write", chatCall + chatText, true, true},
		{"a text, then a tool call, in one write", chatText + chatCall, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held, tool := firstContent([]byte(tt.write))
			if held != tt.held || tool != tt.tool {
				t.Errorf("firstContent = (%v, %v), want (%v, %v)", held, tool, tt.held, tt.tool)
			}
		})
	}
}
