package fake

import (
	"encoding/json"
	"net/http"
	"strings"
)

// messagesRequest is what the fake engine reads of a request of the
// Anthropic Messages API. It ignores every other field.
type messagesRequest struct {
	System   json.RawMessage `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	MaxTokens *int `json:"max_tokens"`
	Stream    bool `json:"stream"`
}

// read returns the prompt of the request. The second result is the reason,
// when the request cannot be read.
func (req messagesRequest) read() (prompt, string) {
	var p prompt
	if len(req.Messages) == 0 {
		return p, "messages: at least one message is required"
	}
	if system := strings.TrimSpace(string(req.System)); system != "" && system != "null" {
		p.addMessage("system")
		if _, err := p.addContent(req.System); err != nil {
			return p, "system: must be a text or a list of text blocks"
		}
	}
	for _, m := range req.Messages {
		p.addMessage(m.Role)
		text, err := p.addContent(m.Content)
		if err != nil {
			return p, "messages: " + err.Error()
		}
		if m.Role == "user" {
			p.seed = text
		}
	}
	return p, ""
}

func (s *Server) serveMessages(w http.ResponseWriter, r *http.Request) {
	var req messagesRequest
	if !s.decode(w, r, &req) {
		return
	}
	p, reason := req.read()
	if reason != "" {
		s.refuse(w, styleAnthropic, badRequest(reason))
		return
	}
	// The Messages API has no default for the limit.
	if req.MaxTokens == nil {
		s.refuse(w, styleAnthropic, badRequest("max_tokens: Field required"))
		return
	}
	limit, ok := limitOf(req.MaxTokens)
	if !ok {
		s.refuse(w, styleAnthropic, badRequest("max_tokens: must be at least 1"))
		return
	}
	out := &anthropicWriter{w: w, stream: req.Stream, id: s.newID("msg_fake_"), model: s.cfg.Model}
	s.generate(w, r, "messages", p, limit, req.Stream, out)
}

func (s *Server) serveCountTokens(w http.ResponseWriter, r *http.Request) {
	var req messagesRequest
	if !s.decode(w, r, &req) {
		return
	}
	p, reason := req.read()
	if reason != "" {
		s.refuse(w, styleAnthropic, badRequest(reason))
		return
	}
	if p.images > 0 && !s.cfg.Vision {
		s.refuse(w, styleAnthropic, badRequest("this model does not take images"))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		InputTokens int `json:"input_tokens"`
	}{len(p.tokens)})
}

// anthropicUsage is the "usage" object of the Messages API. The input
// tokens do not include the ones that came from the cache.
type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func anthropicUsageOf(u usage) anthropicUsage {
	return anthropicUsage{InputTokens: u.prompt - u.cached, OutputTokens: u.generated, CacheReadInputTokens: u.cached}
}

// anthropicBlock is a text block of a message.
type anthropicBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// anthropicMessage is a whole reply, and the "message" of the first event
// of a stream.
type anthropicMessage struct {
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Role         string           `json:"role"`
	Model        string           `json:"model"`
	Content      []anthropicBlock `json:"content"`
	StopReason   *string          `json:"stop_reason"`
	StopSequence *string          `json:"stop_sequence"`
	Usage        anthropicUsage   `json:"usage"`
}

// anthropicWriter writes a reply of the Messages API, as a stream of events
// or as one body.
type anthropicWriter struct {
	w         http.ResponseWriter
	events    *eventStream
	stream    bool
	id, model string
	text      strings.Builder
}

func (a *anthropicWriter) message(u usage) anthropicMessage {
	return anthropicMessage{
		ID: a.id, Type: "message", Role: "assistant", Model: a.model,
		Content: []anthropicBlock{}, Usage: anthropicUsageOf(u),
	}
}

func (a *anthropicWriter) begin(u usage) error {
	if !a.stream || a.events != nil {
		return nil
	}
	a.events = startEventStream(a.w)
	start := struct {
		Type    string           `json:"type"`
		Message anthropicMessage `json:"message"`
	}{"message_start", a.message(u)}
	if err := a.events.send("message_start", start); err != nil {
		return err
	}
	block := struct {
		Type         string         `json:"type"`
		Index        int            `json:"index"`
		ContentBlock anthropicBlock `json:"content_block"`
	}{"content_block_start", 0, anthropicBlock{Type: "text"}}
	return a.events.send("content_block_start", block)
}

func (a *anthropicWriter) token(text string) error {
	if !a.stream {
		a.text.WriteString(text)
		return nil
	}
	delta := struct {
		Type  string         `json:"type"`
		Index int            `json:"index"`
		Delta anthropicBlock `json:"delta"`
	}{"content_block_delta", 0, anthropicBlock{Type: "text_delta", Text: text}}
	return a.events.send("content_block_delta", delta)
}

// thinking writes nothing. The Messages API of this engine does not turn
// thinking on or off, so the reply has no thinking block.
func (a *anthropicWriter) thinking(string) error { return nil }

func (a *anthropicWriter) end(truncated bool, u usage) error {
	reason := "end_turn"
	if truncated {
		reason = "max_tokens"
	}
	if !a.stream {
		whole := a.message(u)
		whole.Content = []anthropicBlock{{Type: "text", Text: a.text.String()}}
		whole.StopReason = &reason
		writeJSON(a.w, http.StatusOK, whole)
		return nil
	}

	stop := struct {
		Type  string `json:"type"`
		Index int    `json:"index"`
	}{"content_block_stop", 0}
	if err := a.events.send("content_block_stop", stop); err != nil {
		return err
	}
	type stopDelta struct {
		StopReason   string  `json:"stop_reason"`
		StopSequence *string `json:"stop_sequence"`
	}
	// The usage of this event holds the totals of the whole message.
	delta := struct {
		Type  string         `json:"type"`
		Delta stopDelta      `json:"delta"`
		Usage anthropicUsage `json:"usage"`
	}{"message_delta", stopDelta{StopReason: reason}, anthropicUsageOf(u)}
	if err := a.events.send("message_delta", delta); err != nil {
		return err
	}
	return a.events.send("message_stop", struct {
		Type string `json:"type"`
	}{"message_stop"})
}
