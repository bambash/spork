package fake

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestChatWholeReply(t *testing.T) {
	srv, clock := readyServer(t, nil)
	const prompt = "How do I make a roux?"
	want := NewReply(prompt, 0)
	asked := clock.Now().Unix()

	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(prompt, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	reply := into[wireOpenAI](t, rec.Body.Bytes())
	if reply.Object != "chat.completion" || !strings.HasPrefix(reply.ID, "chatcmpl-") || reply.Created != asked {
		t.Errorf("reply = %s", rec.Body)
	}
	// One engine serves one model, whatever name the client sends.
	if reply.Model != testModel {
		t.Errorf("model = %q, want the served name %q", reply.Model, testModel)
	}
	if len(reply.Choices) != 1 {
		t.Fatalf("the reply has %d choices", len(reply.Choices))
	}
	choice := reply.Choices[0]
	if choice.Message == nil || choice.Message.Role != "assistant" || choice.Message.Content != want.Text() {
		t.Errorf("message = %+v, want the reply %q", choice.Message, want.Text())
	}
	if choice.FinishReason == nil || *choice.FinishReason != "stop" {
		t.Errorf("finish_reason = %v, want stop", choice.FinishReason)
	}
	usage := reply.usage(t)
	wantPrompt := messageOverhead + CountTokens(prompt)
	if usage == nil || usage.PromptTokens != wantPrompt || usage.CompletionTokens != len(want.Tokens) ||
		usage.TotalTokens != wantPrompt+len(want.Tokens) || usage.PromptTokensDetails.CachedTokens != 0 {
		t.Errorf("usage = %+v, want %d prompt tokens and %d completion tokens", usage, wantPrompt, len(want.Tokens))
	}
}

// The acceptance of the fake engine: a client completes a streamed chat and
// reads plausible usage numbers.
func TestChatStream(t *testing.T) {
	srv, clock := readyServer(t, nil)
	ts := listen(t, srv)
	const prompt = "What goes into a mirepoix?"
	want := NewReply(prompt, 0)
	before := clock.Now()

	events := stream(t, ts, "/v1/chat/completions", chat(prompt, map[string]any{
		"stream": true, "stream_options": map[string]any{"include_usage": true},
	}))
	if len(events) < 4 || events[len(events)-1].data != "[DONE]" {
		t.Fatalf("the stream has %d events and does not end with [DONE]", len(events))
	}
	chunks := make([]wireOpenAI, 0, len(events)-1)
	for _, ev := range events[:len(events)-1] {
		if ev.name != "" {
			t.Errorf("a chat event has the name %q, want data only", ev.name)
		}
		chunks = append(chunks, into[wireOpenAI](t, []byte(ev.data)))
	}

	first := chunks[0]
	if len(first.Choices) != 1 || first.Choices[0].Delta == nil || first.Choices[0].Delta.Role != "assistant" {
		t.Errorf("the first chunk does not open the message: %s", events[0].data)
	}
	var text strings.Builder
	finish, deltas := "", 0
	for i, chunk := range chunks[:len(chunks)-1] {
		if chunk.Object != "chat.completion.chunk" || chunk.ID != first.ID || chunk.Model != testModel {
			t.Errorf("chunk %d = %s", i, events[i].data)
		}
		if string(chunk.Usage) != "null" {
			t.Errorf("chunk %d has the usage %q, want null before the last chunk", i, chunk.Usage)
		}
		if len(chunk.Choices) != 1 || chunk.Choices[0].Delta == nil {
			t.Fatalf("chunk %d has no delta: %s", i, events[i].data)
		}
		choice := chunk.Choices[0]
		if choice.Delta.Content != nil && i > 0 {
			text.WriteString(*choice.Delta.Content)
			deltas++
		}
		if choice.FinishReason != nil {
			if i != len(chunks)-2 {
				t.Errorf("chunk %d has a finish reason and is not the last chunk with a choice", i)
			}
			finish = *choice.FinishReason
		}
	}
	if text.String() != want.Text() || deltas != len(want.Tokens) {
		t.Errorf("the stream gave %d tokens %q, want %d tokens %q", deltas, text.String(), len(want.Tokens), want.Text())
	}
	if finish != "stop" {
		t.Errorf("finish reason = %q, want stop", finish)
	}

	last := chunks[len(chunks)-1]
	usage := last.usage(t)
	wantPrompt := messageOverhead + CountTokens(prompt)
	if len(last.Choices) != 0 || usage == nil {
		t.Fatalf("the last chunk is not the usage chunk: %s", events[len(events)-2].data)
	}
	if usage.PromptTokens != wantPrompt || usage.CompletionTokens != len(want.Tokens) || usage.TotalTokens != wantPrompt+len(want.Tokens) {
		t.Errorf("usage = %+v, want %d prompt tokens and %d completion tokens", usage, wantPrompt, len(want.Tokens))
	}

	// The engine wrote at its set speed: 50 tokens each second after the
	// prompt, which it read at 2,000 tokens each second.
	wantTime := seconds(float64(wantPrompt)/DefaultPromptSpeed) + seconds(float64(len(want.Tokens)-1)/50)
	if got := clock.Now().Sub(before); absDuration(got-wantTime) > time.Microsecond {
		t.Errorf("the reply took %v on the clock, want %v", got, wantTime)
	}
	st := srv.Stats()
	if st.Requests != 1 || st.Running != 0 || st.Cancelled != 0 || st.GeneratedTokens != int64(len(want.Tokens)) {
		t.Errorf("stats after one stream = %+v", st)
	}
}

func TestChatStreamWithoutUsage(t *testing.T) {
	srv, _ := readyServer(t, nil)
	ts := listen(t, srv)
	events := stream(t, ts, "/v1/chat/completions", chat("no usage please", map[string]any{"stream": true}))
	if events[len(events)-1].data != "[DONE]" {
		t.Fatal("the stream does not end with [DONE]")
	}
	for i, ev := range events[:len(events)-1] {
		chunk := into[wireOpenAI](t, []byte(ev.data))
		if len(chunk.Usage) != 0 {
			t.Errorf("chunk %d has a usage field, and the client did not ask for it", i)
		}
		if len(chunk.Choices) != 1 {
			t.Errorf("chunk %d has %d choices", i, len(chunk.Choices))
		}
	}
	lastChoice := into[wireOpenAI](t, []byte(events[len(events)-2].data)).Choices[0]
	if lastChoice.FinishReason == nil || *lastChoice.FinishReason != "stop" {
		t.Error("the last chunk has no finish reason")
	}
}

func TestChatLimit(t *testing.T) {
	srv, _ := readyServer(t, nil)
	for _, field := range []string{"max_tokens", "max_completion_tokens"} {
		rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat("cut me short", map[string]any{field: 5}))
		reply := into[wireOpenAI](t, rec.Body.Bytes())
		usage := reply.usage(t)
		if rec.Code != http.StatusOK || usage == nil || usage.CompletionTokens != 5 || *reply.Choices[0].FinishReason != "length" {
			t.Errorf("%s = 5: %d %s", field, rec.Code, rec.Body)
		}
		if got := CountTokens(reply.Choices[0].Message.Content); got != 5 {
			t.Errorf("%s = 5: the reply has %d tokens", field, got)
		}

		rec = ask(t, srv, http.MethodPost, "/v1/chat/completions", chat("cut me short", map[string]any{field: 0}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = 0: status %d, want 400", field, rec.Code)
		}
	}
	// The newer name wins when a client sends both.
	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions",
		chat("cut me short", map[string]any{"max_tokens": 9, "max_completion_tokens": 4}))
	if usage := into[wireOpenAI](t, rec.Body.Bytes()).usage(t); usage == nil || usage.CompletionTokens != 4 {
		t.Errorf("both limits: usage = %+v, want 4 completion tokens", usage)
	}
}

func TestChatRefusesBadMessages(t *testing.T) {
	srv, _ := readyServer(t, nil)
	bodies := map[string]string{
		"no messages":              `{"model":"m"}`,
		"an empty list":            `{"messages":[]}`,
		"content that is a number": `{"messages":[{"role":"user","content":7}]}`,
	}
	for name, body := range bodies {
		rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", body)
		got := into[wireOpenAIError](t, rec.Body.Bytes())
		if rec.Code != http.StatusBadRequest || got.Error.Type != "invalid_request_error" || got.Error.Message == "" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if st := srv.Stats(); st.Requests != 0 || st.Running != 0 || st.Waiting != 0 {
		t.Errorf("refused requests left a trace: %+v", st)
	}
}

func TestChatReadsTheLastUserMessage(t *testing.T) {
	srv, _ := readyServer(t, nil)
	conversation := map[string]any{"messages": []map[string]any{
		{"role": "system", "content": "You are a cook."},
		{"role": "user", "content": "first question"},
		{"role": "assistant", "content": "first answer"},
		{"role": "user", "content": "second question"},
	}}
	rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", conversation)
	reply := into[wireOpenAI](t, rec.Body.Bytes())
	if got, want := reply.Choices[0].Message.Content, NewReply("second question", 0).Text(); got != want {
		t.Errorf("the reply does not follow the last user message:\n%s\n%s", got, want)
	}
	if usage := reply.usage(t); usage.PromptTokens != 4*messageOverhead+4+2+2+2 {
		t.Errorf("prompt tokens = %d, want every message counted", usage.PromptTokens)
	}
}

func TestPromptCache(t *testing.T) {
	srv, _ := readyServer(t, nil)
	first := map[string]any{"messages": []map[string]any{
		{"role": "user", "content": "one two three"},
	}}
	second := map[string]any{"messages": []map[string]any{
		{"role": "user", "content": "one two three"},
		{"role": "assistant", "content": "four five"},
		{"role": "user", "content": "six"},
	}}
	other := map[string]any{"messages": []map[string]any{
		{"role": "user", "content": "nothing in common"},
	}}
	cached := func(body any) (prompt, hit int) {
		t.Helper()
		rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", body)
		usage := into[wireOpenAI](t, rec.Body.Bytes()).usage(t)
		if rec.Code != http.StatusOK || usage == nil {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		return usage.PromptTokens, usage.PromptTokensDetails.CachedTokens
	}

	if _, hit := cached(first); hit != 0 {
		t.Errorf("the first prompt had %d cached tokens", hit)
	}
	// The engine always reads at least one token again.
	if total, hit := cached(first); hit != total-1 {
		t.Errorf("the same prompt again: %d of %d tokens cached, want all but one", hit, total)
	}
	// A longer conversation reuses the part that it shares.
	if _, hit := cached(second); hit != messageOverhead+3 {
		t.Errorf("a longer conversation: %d tokens cached, want %d", hit, messageOverhead+3)
	}
	// The role is part of the template, so a prompt with other words shares
	// the template tokens of its first message only.
	if _, hit := cached(other); hit != messageOverhead {
		t.Errorf("another prompt: %d tokens cached, want %d", hit, messageOverhead)
	}

	st := srv.Stats()
	if st.CachedPromptTokens == 0 || st.CachedPromptTokens >= st.PromptTokens {
		t.Errorf("stats = %+v, want some cached tokens and fewer than all", st)
	}
}

func TestCompletions(t *testing.T) {
	srv, _ := readyServer(t, nil)
	const prompt = "Once upon a time"
	want := NewReply(prompt, 0)

	for name, body := range map[string]any{
		"a text":             map[string]any{"prompt": prompt},
		"a list of one text": map[string]any{"prompt": []string{prompt}},
	} {
		rec := ask(t, srv, http.MethodPost, "/v1/completions", body)
		reply := into[wireOpenAI](t, rec.Body.Bytes())
		if rec.Code != http.StatusOK || reply.Object != "text_completion" || !strings.HasPrefix(reply.ID, "cmpl-") || reply.Model != testModel {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		choice := reply.Choices[0]
		if choice.Text == nil || *choice.Text != want.Text() || choice.FinishReason == nil || *choice.FinishReason != "stop" {
			t.Errorf("%s: choice = %s", name, rec.Body)
		}
		// A text completion has no chat template around the prompt.
		if usage := reply.usage(t); usage == nil || usage.PromptTokens != 4 || usage.CompletionTokens != len(want.Tokens) {
			t.Errorf("%s: usage = %+v", name, usage)
		}
	}

	for name, body := range map[string]string{
		"no prompt":           `{}`,
		"a list of two texts": `{"prompt":["a","b"]}`,
		"a number":            `{"prompt":7}`,
		"a limit of zero":     `{"prompt":"a","max_tokens":0}`,
	} {
		if rec := ask(t, srv, http.MethodPost, "/v1/completions", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
}

func TestCompletionsStream(t *testing.T) {
	srv, _ := readyServer(t, nil)
	ts := listen(t, srv)
	const prompt = "The stock simmers"
	want := NewReply(prompt, 6)

	events := stream(t, ts, "/v1/completions", map[string]any{
		"prompt": prompt, "stream": true, "max_tokens": 6, "stream_options": map[string]any{"include_usage": true},
	})
	if events[len(events)-1].data != "[DONE]" {
		t.Fatal("the stream does not end with [DONE]")
	}
	var text strings.Builder
	finish := ""
	var usage *wireUsage
	for _, ev := range events[:len(events)-1] {
		chunk := into[wireOpenAI](t, []byte(ev.data))
		if chunk.Object != "text_completion" {
			t.Errorf("object = %q", chunk.Object)
		}
		if u := chunk.usage(t); u != nil {
			usage = u
			continue
		}
		choice := chunk.Choices[0]
		if choice.Text == nil {
			t.Fatalf("a chunk has no text: %s", ev.data)
		}
		text.WriteString(*choice.Text)
		if choice.FinishReason != nil {
			finish = *choice.FinishReason
		}
	}
	if text.String() != want.Text() || finish != "length" {
		t.Errorf("stream = %q with the finish reason %q, want %q and length", text.String(), finish, want.Text())
	}
	if usage == nil || usage.PromptTokens != 3 || usage.CompletionTokens != 6 || usage.TotalTokens != 9 {
		t.Errorf("usage = %+v", usage)
	}
}

// thinkingReply is the part of a whole chat reply that the thinking tests read.
type thinkingReply struct {
	Choices []struct {
		Message struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// thinkingChunk is one chunk of a streamed chat reply, as the thinking tests
// read it.
type thinkingChunk struct {
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
		} `json:"delta"`
	} `json:"choices"`
}

// thinkingCase is one request of TestChatThinking. The thinking and the text
// that the reply must hold are the expected ones.
type thinkingCase struct {
	name     string
	thinking bool
	extra    map[string]any
	// thought and text are the reasoning and the content of the reply.
	thought, text string
	reason        string
	tokens        int
}

// thinkingCases returns the cases, for a prompt. The thinking is the fixed
// text of the fake engine, and the reply is the reply of the prompt.
func thinkingCases(prompt string) []thinkingCase {
	thought := ThinkingTokens()
	text := NewReply(prompt, 0).Tokens
	return []thinkingCase{
		{"thinks first", true, nil, strings.Join(thought, ""), strings.Join(text, ""), "stop", len(thought) + len(text)},
		{"the effort none turns it off", true, map[string]any{"reasoning_effort": "none"}, "", strings.Join(text, ""), "stop", len(text)},
		{"a model that does not think", false, nil, "", strings.Join(text, ""), "stop", len(text)},
		{"the limit cuts the thinking", true, map[string]any{"max_tokens": 3}, strings.Join(thought[:3], ""), "", "length", 3},
	}
}

func TestChatThinkingWhole(t *testing.T) {
	const prompt = "Is the sauce ready?"
	for _, tc := range thinkingCases(prompt) {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := readyServer(t, func(c *Config) { c.Thinking = tc.thinking })
			rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", chat(prompt, tc.extra))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			reply := into[thinkingReply](t, rec.Body.Bytes())
			if len(reply.Choices) != 1 {
				t.Fatalf("%d choices", len(reply.Choices))
			}
			got := reply.Choices[0]
			if got.Message.ReasoningContent != tc.thought || got.Message.Content != tc.text {
				t.Errorf("reasoning %q and content %q, want %q and %q", got.Message.ReasoningContent, got.Message.Content, tc.thought, tc.text)
			}
			if got.FinishReason != tc.reason || reply.Usage.CompletionTokens != tc.tokens {
				t.Errorf("finish %q and %d completion tokens, want %q and %d", got.FinishReason, reply.Usage.CompletionTokens, tc.reason, tc.tokens)
			}
		})
	}
}

func TestChatThinkingStream(t *testing.T) {
	const prompt = "Is the sauce ready?"
	for _, tc := range thinkingCases(prompt) {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := readyServer(t, func(c *Config) { c.Thinking = tc.thinking })
			ts := listen(t, srv)
			req := chat(prompt, map[string]any{"stream": true})
			for k, v := range tc.extra {
				req[k] = v
			}
			var thought, text strings.Builder
			textStarted := false
			for _, ev := range stream(t, ts, "/v1/chat/completions", req) {
				if ev.data == "[DONE]" {
					continue
				}
				chunk := into[thinkingChunk](t, []byte(ev.data))
				if len(chunk.Choices) == 0 {
					continue
				}
				delta := chunk.Choices[0].Delta
				if delta.ReasoningContent != nil {
					if textStarted {
						t.Error("a reasoning chunk came after the content")
					}
					thought.WriteString(*delta.ReasoningContent)
				}
				if delta.Content != nil && *delta.Content != "" {
					textStarted = true
					text.WriteString(*delta.Content)
				}
			}
			if thought.String() != tc.thought || text.String() != tc.text {
				t.Errorf("streamed reasoning %q and content %q, want %q and %q", thought.String(), text.String(), tc.thought, tc.text)
			}
		})
	}
}

// TestChatStreamReportsThePrompt checks the reports of a long prompt: the
// role chunk comes first, the counts rise to the total before the text, and
// the reply takes the same time as without the reports.
func TestChatStreamReportsThePrompt(t *testing.T) {
	srv, clock := readyServer(t, func(c *Config) { c.PromptProgress = true })
	ts := listen(t, srv)
	prompt := strings.Repeat("alpha beta gamma ", 430)
	wantPrompt := messageOverhead + CountTokens(prompt)
	if wantPrompt <= promptStep {
		t.Fatalf("the prompt has %d tokens, want more than %d", wantPrompt, promptStep)
	}
	before := clock.Now()

	events := stream(t, ts, "/v1/chat/completions", chat(prompt, map[string]any{
		"stream": true, "return_progress": true,
	}))
	chunks := make([]wireOpenAI, 0, len(events))
	for _, ev := range events[:len(events)-1] {
		chunks = append(chunks, into[wireOpenAI](t, []byte(ev.data)))
	}
	if events[len(events)-1].data != "[DONE]" {
		t.Fatalf("the stream does not end with [DONE]")
	}
	if len(chunks) == 0 || len(chunks[0].Choices) != 1 || chunks[0].Choices[0].Delta == nil || chunks[0].Choices[0].Delta.Role != "assistant" {
		t.Fatalf("the first chunk does not open the message: %s", events[0].data)
	}

	var reports []wireProgress
	firstText := -1
	for i, chunk := range chunks {
		if chunk.PromptProgress != nil {
			if firstText >= 0 {
				t.Errorf("chunk %d reports the prompt after the first text", i)
			}
			reports = append(reports, *chunk.PromptProgress)
			continue
		}
		if firstText < 0 && len(chunk.Choices) == 1 && chunk.Choices[0].Delta != nil && chunk.Choices[0].Delta.Content != nil && *chunk.Choices[0].Delta.Content != "" {
			firstText = i
		}
	}
	if len(reports) < 3 {
		t.Fatalf("the stream has %d reports, want at least 3", len(reports))
	}
	if reports[0].Processed != 0 || reports[0].Cache != 0 {
		t.Errorf("the first report = %+v, want no tokens read and no cache", reports[0])
	}
	for i, r := range reports {
		if r.Total != wantPrompt {
			t.Errorf("report %d has the total %d, want %d", i, r.Total, wantPrompt)
		}
		if i > 0 && r.Processed < reports[i-1].Processed {
			t.Errorf("report %d counts %d tokens after %d", i, r.Processed, reports[i-1].Processed)
		}
	}
	if last := reports[len(reports)-1]; last.Processed != wantPrompt {
		t.Errorf("the last report counts %d tokens, want the total %d", last.Processed, wantPrompt)
	}
	if firstText < 0 {
		t.Fatal("the stream has no text")
	}

	want := NewReply(prompt, 0)
	wantTime := seconds(float64(wantPrompt)/DefaultPromptSpeed) + seconds(float64(len(want.Tokens)-1)/50)
	if got := clock.Now().Sub(before); absDuration(got-wantTime) > time.Microsecond {
		t.Errorf("the reply took %v on the clock, want %v", got, wantTime)
	}
}

// TestChatStreamWithoutReturnProgressHasNone checks that no report comes
// without the request field, without the engine's setting, or outside a
// stream.
func TestChatStreamWithoutReturnProgressHasNone(t *testing.T) {
	prompt := strings.Repeat("alpha beta gamma ", 430)
	cases := []struct {
		name    string
		setting bool
		body    map[string]any
		stream  bool
	}{
		{"stream without the field", true, chat(prompt, map[string]any{"stream": true}), true},
		{"stream without the setting", false, chat(prompt, map[string]any{"stream": true, "return_progress": true}), true},
		{"whole reply with the field", true, chat(prompt, map[string]any{"return_progress": true}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := readyServer(t, func(c *Config) { c.PromptProgress = tc.setting })
			ts := listen(t, srv)
			if tc.stream {
				for _, ev := range stream(t, ts, "/v1/chat/completions", tc.body) {
					if strings.Contains(ev.data, "prompt_progress") {
						t.Fatalf("an event has a report: %s", ev.data)
					}
				}
				return
			}
			rec := ask(t, srv, http.MethodPost, "/v1/chat/completions", tc.body)
			if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "prompt_progress") {
				t.Errorf("status %d, body %s: want no report", rec.Code, rec.Body)
			}
		})
	}
}
