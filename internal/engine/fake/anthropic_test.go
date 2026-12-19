package fake

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The acceptance of the fake engine: a client completes a streamed
// Anthropic message and reads plausible usage numbers.
func TestMessagesStream(t *testing.T) {
	srv, clock := readyServer(t, nil)
	ts := listen(t, srv)
	const prompt = "How do I proof yeast?"
	want := NewReply(prompt, 0)
	wantInput := messageOverhead + CountTokens(prompt)
	before := clock.Now()

	events := stream(t, ts, "/v1/messages", message(prompt, map[string]any{"stream": true}))

	// The events come in the order of the Messages API, and each says its
	// own name in its data.
	names := make([]string, len(events))
	for i, ev := range events {
		names[i] = ev.name
		kind := into[struct {
			Type string `json:"type"`
		}](t, []byte(ev.data))
		if kind.Type != ev.name {
			t.Errorf("event %d has the name %q and the type %q", i, ev.name, kind.Type)
		}
	}
	wantNames := []string{"message_start", "content_block_start"}
	for range want.Tokens {
		wantNames = append(wantNames, "content_block_delta")
	}
	wantNames = append(wantNames, "content_block_stop", "message_delta", "message_stop")
	if strings.Join(names, " ") != strings.Join(wantNames, " ") {
		t.Fatalf("events = %v\nwant     %v", names, wantNames)
	}

	start := into[struct {
		Message wireMessage `json:"message"`
	}](t, []byte(events[0].data)).Message
	if !strings.HasPrefix(start.ID, "msg_") || start.Type != "message" || start.Role != "assistant" || start.Model != testModel {
		t.Errorf("message_start = %s", events[0].data)
	}
	if len(start.Content) != 0 || start.StopReason != nil {
		t.Errorf("message_start holds content or a stop reason: %s", events[0].data)
	}
	if !strings.Contains(events[0].data, `"content":[]`) || !strings.Contains(events[0].data, `"stop_reason":null`) {
		t.Errorf("message_start does not write its empty fields: %s", events[0].data)
	}
	if start.Usage.InputTokens != wantInput || start.Usage.OutputTokens != 0 {
		t.Errorf("message_start usage = %+v, want %d input tokens", start.Usage, wantInput)
	}

	block := into[struct {
		Index        int `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content_block"`
	}](t, []byte(events[1].data))
	if block.Index != 0 || block.ContentBlock.Type != "text" || block.ContentBlock.Text != "" {
		t.Errorf("content_block_start = %s", events[1].data)
	}

	var text strings.Builder
	for _, ev := range events[2 : 2+len(want.Tokens)] {
		delta := into[struct {
			Index int `json:"index"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}](t, []byte(ev.data))
		if delta.Index != 0 || delta.Delta.Type != "text_delta" {
			t.Errorf("content_block_delta = %s", ev.data)
		}
		text.WriteString(delta.Delta.Text)
	}
	if text.String() != want.Text() {
		t.Errorf("the stream gave %q, want %q", text.String(), want.Text())
	}

	end := into[struct {
		Delta struct {
			StopReason   string  `json:"stop_reason"`
			StopSequence *string `json:"stop_sequence"`
		} `json:"delta"`
		Usage wireAnthropicUsage `json:"usage"`
	}](t, []byte(events[len(events)-2].data))
	if end.Delta.StopReason != "end_turn" || end.Delta.StopSequence != nil {
		t.Errorf("message_delta = %s", events[len(events)-2].data)
	}
	if end.Usage.OutputTokens != len(want.Tokens) || end.Usage.InputTokens != wantInput {
		t.Errorf("message_delta usage = %+v, want %d output tokens and %d input tokens", end.Usage, len(want.Tokens), wantInput)
	}

	wantTime := seconds(float64(wantInput)/DefaultPromptSpeed) + seconds(float64(len(want.Tokens)-1)/50)
	if got := clock.Now().Sub(before); absDuration(got-wantTime) > time.Microsecond {
		t.Errorf("the reply took %v on the clock, want %v", got, wantTime)
	}
}

func TestMessagesWholeReply(t *testing.T) {
	srv, _ := readyServer(t, nil)
	const prompt = "Why rest the dough?"
	want := NewReply(prompt, 0)

	// The Messages API takes the key in the x-api-key header.
	rec := call(t, srv, http.MethodPost, "/v1/messages", message(prompt, nil),
		"x-api-key", testKey, "anthropic-version", "2023-06-01")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	reply := into[wireMessage](t, rec.Body.Bytes())
	if !strings.HasPrefix(reply.ID, "msg_") || reply.Type != "message" || reply.Role != "assistant" || reply.Model != testModel {
		t.Errorf("reply = %s", rec.Body)
	}
	if len(reply.Content) != 1 || reply.Content[0].Type != "text" || reply.Content[0].Text != want.Text() {
		t.Errorf("content = %+v, want the reply %q", reply.Content, want.Text())
	}
	if reply.StopReason == nil || *reply.StopReason != "end_turn" || reply.StopSequence != nil {
		t.Errorf("stop reason = %v", reply.StopReason)
	}
	wantInput := messageOverhead + CountTokens(prompt)
	if reply.Usage.InputTokens != wantInput || reply.Usage.OutputTokens != len(want.Tokens) ||
		reply.Usage.CacheReadInputTokens != 0 || reply.Usage.CacheCreationInputTokens != 0 {
		t.Errorf("usage = %+v, want %d input tokens and %d output tokens", reply.Usage, wantInput, len(want.Tokens))
	}
}

func TestMessagesLimit(t *testing.T) {
	srv, _ := readyServer(t, nil)
	ts := listen(t, srv)

	rec := ask(t, srv, http.MethodPost, "/v1/messages", message("cut me short", map[string]any{"max_tokens": 3}))
	reply := into[wireMessage](t, rec.Body.Bytes())
	if rec.Code != http.StatusOK || reply.StopReason == nil || *reply.StopReason != "max_tokens" || reply.Usage.OutputTokens != 3 {
		t.Errorf("a limit of 3: %d %s", rec.Code, rec.Body)
	}

	events := stream(t, ts, "/v1/messages", message("cut me short", map[string]any{"max_tokens": 3, "stream": true}))
	end := into[struct {
		Delta struct {
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
	}](t, []byte(events[len(events)-2].data))
	if end.Delta.StopReason != "max_tokens" || len(events) != 2+3+3 {
		t.Errorf("a stream with a limit of 3: %d events, stop reason %q", len(events), end.Delta.StopReason)
	}
}

func TestMessagesRefusals(t *testing.T) {
	srv, _ := readyServer(t, nil)
	bodies := map[string]string{
		"no max_tokens":             `{"messages":[{"role":"user","content":"hello"}]}`,
		"max_tokens of zero":        `{"max_tokens":0,"messages":[{"role":"user","content":"hello"}]}`,
		"no messages":               `{"max_tokens":16}`,
		"content that is a number":  `{"max_tokens":16,"messages":[{"role":"user","content":7}]}`,
		"a system that is a number": `{"max_tokens":16,"system":7,"messages":[{"role":"user","content":"hello"}]}`,
	}
	for name, body := range bodies {
		rec := ask(t, srv, http.MethodPost, "/v1/messages", body)
		got := into[wireAnthropicError](t, rec.Body.Bytes())
		if rec.Code != http.StatusBadRequest || got.Type != "error" || got.Error.Type != "invalid_request_error" ||
			got.Error.Message == "" || !strings.HasPrefix(got.RequestID, "req_") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestCountTokensRoute(t *testing.T) {
	srv, _ := readyServer(t, nil)
	request := map[string]any{
		"model":  "any-name",
		"system": "You are a patient cook.",
		"messages": []map[string]any{
			{"role": "user", "content": "How long do I rest a roast?"},
			{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "Ten minutes."}}},
			{"role": "user", "content": "And a chicken?"},
		},
	}
	want := 4*messageOverhead + 5 + 7 + 2 + 3

	rec := ask(t, srv, http.MethodPost, "/v1/messages/count_tokens", request)
	count := into[struct {
		InputTokens *int `json:"input_tokens"`
	}](t, rec.Body.Bytes())
	if rec.Code != http.StatusOK || count.InputTokens == nil || *count.InputTokens != want {
		t.Fatalf("count_tokens: %d %s, want %d input tokens", rec.Code, rec.Body, want)
	}
	if st := srv.Stats(); st.Requests != 0 || st.PromptTokens != 0 {
		t.Errorf("counting tokens changed the counters: %+v", st)
	}

	// The count is the number that a message with the same input reports.
	request["max_tokens"] = 64
	rec = ask(t, srv, http.MethodPost, "/v1/messages", request)
	reply := into[wireMessage](t, rec.Body.Bytes())
	if rec.Code != http.StatusOK || reply.Usage.InputTokens != want {
		t.Errorf("the message reports %d input tokens, and count_tokens said %d", reply.Usage.InputTokens, want)
	}

	// A system prompt may be a list of text blocks.
	request["system"] = []map[string]any{{"type": "text", "text": "You are a patient cook."}}
	rec = ask(t, srv, http.MethodPost, "/v1/messages/count_tokens", request)
	if got := into[map[string]json.RawMessage](t, rec.Body.Bytes()); string(got["input_tokens"]) != strconv.Itoa(want) || len(got) != 1 {
		t.Errorf("count_tokens with a system list = %s, want only input_tokens = %d", rec.Body, want)
	}
}

func TestMessagesReportCachedInput(t *testing.T) {
	srv, _ := readyServer(t, nil)
	request := message("one two three", nil)
	total := messageOverhead + 3

	first := into[wireMessage](t, ask(t, srv, http.MethodPost, "/v1/messages", request).Body.Bytes())
	if first.Usage.InputTokens != total || first.Usage.CacheReadInputTokens != 0 {
		t.Errorf("first usage = %+v", first.Usage)
	}
	// The input tokens of the Messages API do not include the cached ones.
	second := into[wireMessage](t, ask(t, srv, http.MethodPost, "/v1/messages", request).Body.Bytes())
	if second.Usage.InputTokens != 1 || second.Usage.CacheReadInputTokens != total-1 {
		t.Errorf("second usage = %+v, want 1 input token and %d cached", second.Usage, total-1)
	}
}
