package fake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// streamOptions is the "stream_options" object of the OpenAI API.
type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// chatRequest is what the fake engine reads of a chat request. A client may
// send every field that a real engine takes. The fake engine ignores the
// others, the "model" field included: one engine serves one model.
type chatRequest struct {
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Stream              bool          `json:"stream"`
	StreamOptions       streamOptions `json:"stream_options"`
	MaxTokens           *int          `json:"max_tokens"`
	MaxCompletionTokens *int          `json:"max_completion_tokens"`
	// ReasoningEffort is "none" to turn thinking off. The fake engine reads
	// no other value as a change.
	ReasoningEffort string `json:"reasoning_effort"`
	// ReturnProgress asks for the reports of the prompt. The fake engine
	// sends them only when its Config.PromptProgress is set too.
	ReturnProgress bool `json:"return_progress"`
	// Tools is the list of tools that the request offers. The fake engine reads
	// only whether there is one.
	Tools json.RawMessage `json:"tools"`
}

// completionRequest is what the fake engine reads of a text completion
// request.
type completionRequest struct {
	Prompt        json.RawMessage `json:"prompt"`
	Stream        bool            `json:"stream"`
	StreamOptions streamOptions   `json:"stream_options"`
	MaxTokens     *int            `json:"max_tokens"`
}

// limitOf returns the first limit that the client set, or 0 when it set
// none. The second result is false for a limit below 1.
func limitOf(limits ...*int) (int, bool) {
	for _, limit := range limits {
		if limit != nil {
			return *limit, *limit >= 1
		}
	}
	return 0, true
}

func (s *Server) serveChat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if !s.decode(w, r, &req) {
		return
	}
	if len(req.Messages) == 0 {
		s.refuse(w, styleOpenAI, badRequest("messages must hold at least one message"))
		return
	}
	var p prompt
	for _, m := range req.Messages {
		p.addMessage(m.Role)
		text, err := p.addContent(m.Content)
		if err != nil {
			s.refuse(w, styleOpenAI, badRequest(err.Error()))
			return
		}
		if m.Role == "user" {
			p.seed = text
		}
	}
	limit, ok := limitOf(req.MaxCompletionTokens, req.MaxTokens)
	if !ok {
		s.refuse(w, styleOpenAI, badRequest("max_tokens must be at least 1"))
		return
	}
	p.think = s.cfg.Thinking && req.ReasoningEffort != engine.EffortNone
	out := &openAIWriter{
		w: w, chat: true, stream: req.Stream, includeUsage: req.StreamOptions.IncludeUsage,
		progress:  req.Stream && req.ReturnProgress && s.cfg.PromptProgress,
		toolCalls: req.Stream && s.cfg.ToolCalls && len(req.Tools) > 0 && string(req.Tools) != "null",
		id:        s.newID("chatcmpl-fake-"), model: s.cfg.Model, created: s.cfg.Clock.Now().Unix(),
	}
	s.generate(w, r, "chat", p, limit, req.Stream, out)
}

// serveTemplate renders a chat request as the prompt that the engine gives
// the model. It generates nothing. A model that thinks ends its prompt with
// the marker of thinking, and with an empty block when the request turns
// thinking off. Without Config.Thinking the prompt does not change with the
// effort.
func (s *Server) serveTemplate(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if !s.decode(w, r, &req) {
		return
	}
	if len(req.Messages) == 0 {
		s.refuse(w, styleOpenAI, badRequest("messages must hold at least one message"))
		return
	}
	var b strings.Builder
	for _, m := range req.Messages {
		// The text of a message is read with a throwaway prompt: the tokens
		// do not count here.
		var scratch prompt
		text, err := scratch.addContent(m.Content)
		if err != nil {
			s.refuse(w, styleOpenAI, badRequest(err.Error()))
			return
		}
		b.WriteString("<|message|>" + m.Role + "\n" + text + "\n")
	}
	if s.cfg.Thinking {
		if req.ReasoningEffort == engine.EffortNone {
			b.WriteString("<think></think>")
		} else {
			b.WriteString("<think>")
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Prompt string `json:"prompt"`
	}{b.String()})
}

func (s *Server) serveCompletions(w http.ResponseWriter, r *http.Request) {
	var req completionRequest
	if !s.decode(w, r, &req) {
		return
	}
	text, ok := onePrompt(req.Prompt)
	if !ok {
		s.refuse(w, styleOpenAI, badRequest("prompt must be one text"))
		return
	}
	var p prompt
	p.addText(text)
	p.seed = text
	limit, ok := limitOf(req.MaxTokens)
	if !ok {
		s.refuse(w, styleOpenAI, badRequest("max_tokens must be at least 1"))
		return
	}
	out := &openAIWriter{
		w: w, stream: req.Stream, includeUsage: req.StreamOptions.IncludeUsage,
		id: s.newID("cmpl-fake-"), model: s.cfg.Model, created: s.cfg.Clock.Now().Unix(),
	}
	s.generate(w, r, "completions", p, limit, req.Stream, out)
}

// onePrompt reads the "prompt" of a completion request: a text, or a list
// with one text.
func onePrompt(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	var text string
	if json.Unmarshal(raw, &text) == nil && len(raw) > 0 && raw[0] == '"' {
		return text, true
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) == 1 {
		return list[0], true
	}
	return "", false
}

// openAIUsage is the "usage" object of the OpenAI API.
type openAIUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func openAIUsageOf(u usage) openAIUsage {
	out := openAIUsage{PromptTokens: u.prompt, CompletionTokens: u.generated, TotalTokens: u.prompt + u.generated}
	out.PromptTokensDetails.CachedTokens = u.cached
	return out
}

// chatDelta is the "delta" of a chat chunk.
type chatDelta struct {
	Role             string      `json:"role,omitempty"`
	Content          *string     `json:"content,omitempty"`
	ReasoningContent *string     `json:"reasoning_content,omitempty"`
	ToolCalls        []toolDelta `json:"tool_calls,omitempty"`
}

// toolDelta is one tool call of a chat delta. Only its arguments are set.
type toolDelta struct {
	Index    int `json:"index"`
	Function struct {
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// chatMessage is the "message" of a whole chat reply. The reasoning is left
// out when the model did not think.
type chatMessage struct {
	Role             string `json:"role"`
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
}

// openAIChoice is one entry of "choices", for every kind of reply. The
// fields that a kind does not have are left out.
type openAIChoice struct {
	Index   int          `json:"index"`
	Delta   *chatDelta   `json:"delta,omitempty"`
	Message *chatMessage `json:"message,omitempty"`
	Text    *string      `json:"text,omitempty"`
	// FinishReason is null until the last chunk.
	FinishReason *string `json:"finish_reason"`
}

// openAIReply is a chat reply, a text completion reply, or one chunk of
// either.
type openAIReply struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []openAIChoice `json:"choices"`
	// Usage is left out, null or the counts: the API has all three.
	Usage any `json:"usage,omitempty"`
	// PromptProgress is set in a report of the prompt, and left out otherwise.
	PromptProgress *promptProgress `json:"prompt_progress,omitempty"`
}

// promptProgress is the "prompt_progress" of a report of the prompt. The
// names are those of Basalt and llama.cpp.
type promptProgress struct {
	Total     int `json:"total"`
	Cache     int `json:"cache"`
	Processed int `json:"processed"`
	TimeMS    int `json:"time_ms"`
}

// openAIWriter writes a chat reply or a text completion reply, as a stream
// or as one body.
type openAIWriter struct {
	w            http.ResponseWriter
	events       *eventStream
	chat         bool
	stream       bool
	includeUsage bool
	// progress says that the client asked for the reports of the prompt,
	// and that the engine sends them.
	progress bool
	// toolCalls says that each token of the text is sent as the arguments of
	// a tool call (Config.ToolCalls).
	toolCalls bool
	id, model string
	created   int64
	text      strings.Builder
	reasoning strings.Builder
}

func (o *openAIWriter) reply(choices ...openAIChoice) openAIReply {
	r := openAIReply{ID: o.id, Created: o.created, Model: o.model, Choices: choices}
	switch {
	case !o.chat:
		r.Object = "text_completion"
	case o.stream:
		r.Object = "chat.completion.chunk"
	default:
		r.Object = "chat.completion"
	}
	if r.Choices == nil {
		r.Choices = []openAIChoice{}
	}
	// A stream that ends with the usage says "usage": null on every chunk
	// before.
	if o.stream && o.includeUsage {
		r.Usage = json.RawMessage("null")
	}
	return r
}

func (o *openAIWriter) begin(usage) error { return o.open() }

// open starts the event stream and sends the first chunk of a chat stream,
// with the role. It does nothing once the stream is open.
func (o *openAIWriter) open() error {
	if !o.stream || o.events != nil {
		return nil
	}
	o.events = startEventStream(o.w)
	if !o.chat {
		return nil
	}
	empty := ""
	return o.events.send("", o.reply(openAIChoice{Delta: &chatDelta{Role: "assistant", Content: &empty}}))
}

func (o *openAIWriter) reportsPrompt() bool { return o.progress }

// reading writes one report of the prompt. The chunk has no text, as the
// engines write it: the content is left out, which reads the same as null.
func (o *openAIWriter) reading(u usage, read int, spent time.Duration) error {
	if err := o.open(); err != nil {
		return err
	}
	r := o.reply(openAIChoice{Delta: &chatDelta{Role: "assistant"}})
	r.PromptProgress = &promptProgress{
		Total: u.prompt, Cache: u.cached, Processed: read, TimeMS: int(spent / time.Millisecond),
	}
	return o.events.send("", r)
}

func (o *openAIWriter) token(text string) error {
	switch {
	case !o.stream:
		o.text.WriteString(text)
		return nil
	case o.chat && o.toolCalls:
		var d chatDelta
		d.ToolCalls = []toolDelta{{}}
		d.ToolCalls[0].Function.Arguments = text
		return o.events.send("", o.reply(openAIChoice{Delta: &d}))
	case o.chat:
		return o.events.send("", o.reply(openAIChoice{Delta: &chatDelta{Content: &text}}))
	default:
		return o.events.send("", o.reply(openAIChoice{Text: &text}))
	}
}

// thinking writes one token of the reasoning of a chat reply. It goes in
// reasoning_content, which the OpenAI API and llama.cpp use, and it is never
// part of the content.
func (o *openAIWriter) thinking(text string) error {
	if !o.stream {
		o.reasoning.WriteString(text)
		return nil
	}
	return o.events.send("", o.reply(openAIChoice{Delta: &chatDelta{ReasoningContent: &text}}))
}

func (o *openAIWriter) end(truncated bool, u usage) error {
	reason := "stop"
	if truncated {
		reason = "length"
	}
	if !o.stream {
		choice := openAIChoice{FinishReason: &reason}
		text := o.text.String()
		if o.chat {
			choice.Message = &chatMessage{Role: "assistant", Content: text, ReasoningContent: o.reasoning.String()}
		} else {
			choice.Text = &text
		}
		whole := o.reply(choice)
		whole.Usage = openAIUsageOf(u)
		writeJSON(o.w, http.StatusOK, whole)
		return nil
	}

	last := openAIChoice{FinishReason: &reason}
	if o.chat {
		last.Delta = &chatDelta{}
	} else {
		empty := ""
		last.Text = &empty
	}
	if err := o.events.send("", o.reply(last)); err != nil {
		return err
	}
	if o.includeUsage {
		counts := o.reply()
		counts.Usage = openAIUsageOf(u)
		if err := o.events.send("", counts); err != nil {
			return err
		}
	}
	return o.events.raw("[DONE]")
}
