package chats

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The limits of a conversation. A save over a limit changes nothing.
const (
	// MaxConversations is the most conversations that the store holds. A
	// new one is refused past it, and the store never deletes one itself.
	MaxConversations = 500
	// MaxConversationBytes is the size of the compact JSON of the title,
	// the model and the messages. It leaves room below the 1 MiB body limit
	// of the API, so the store gives its own code.
	MaxConversationBytes = 960 << 10
	// MaxTitleRunes is the longest title, in Unicode code points.
	MaxTitleRunes = 200
	// MaxMessages is the most messages of one conversation.
	MaxMessages = 1000
	// maxModelBytes is the longest model name, in bytes.
	maxModelBytes = 512
	// maxFileBytes is the most that a conversation file is read. It holds
	// the content limit, the indentation and the metadata.
	maxFileBytes = 2 << 20
)

// The messages of the refusals. They hold no title and no text.
const (
	msgNotFound     = "no conversation has this ID"
	msgStale        = "the conversation changed since you read it"
	msgHistoryOff   = "chat.keep_history is off, so Spork saves no conversation"
	msgStoreFull    = "the store holds the most conversations that it takes"
	msgTooLarge     = "the conversation is too large"
	msgTitleTooLong = "the title is too long"
	msgInvalid      = "the request does not fit the rules of a conversation"
)

// validID reports whether id has the form that the daemon makes: "c-" and
// 16 lower-case hexadecimal digits. An ID of this form holds no separator, no
// dot, no colon and no NUL, so the path of the ID stays in the folder.
func validID(id string) bool {
	if len(id) != 18 || !strings.HasPrefix(id, "c-") {
		return false
	}
	for i := 2; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// checkRequest returns the refusal of a title, a model name, settings or
// messages that break a rule, or nil. The refusal of a rule is a *Error with
// the code invalid_request, except for the limits.
func checkRequest(title, model string, settings *apitypes.ConversationSettings, messages []apitypes.ConversationMessage) error {
	if strings.TrimSpace(title) == "" || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return invalidField("title")
	}
	if n := utf8.RuneCountInString(title); n > MaxTitleRunes {
		return &Error{
			Code:    apitypes.CodeChatTitleTooLong,
			Message: msgTitleTooLong,
			Detail:  map[string]any{"field": "title", "limit": MaxTitleRunes},
		}
	}
	if len(model) > maxModelBytes || strings.IndexFunc(model, unicode.IsControl) >= 0 {
		return invalidField("model")
	}
	if err := checkSettings(settings); err != nil {
		return err
	}
	if messages == nil {
		return invalidField("messages")
	}
	if len(messages) > MaxMessages {
		return &Error{
			Code:    apitypes.CodeChatTooLarge,
			Message: msgTooLarge,
			Detail:  map[string]any{"limit_messages": MaxMessages},
		}
	}
	for i, m := range messages {
		if !validMessage(m) {
			return &Error{
				Code:    apitypes.CodeInvalidRequest,
				Message: msgInvalid,
				Detail:  map[string]any{"field": "messages", "index": i},
			}
		}
	}
	return checkSize(title, model, settings, messages)
}

// checkSettings returns the refusal of settings that break a limit, or nil.
// A nil value passes. The detail names the field and never holds its value.
func checkSettings(settings *apitypes.ConversationSettings) error {
	if settings == nil {
		return nil
	}
	if n := utf8.RuneCountInString(settings.Instructions); n > apitypes.ConversationInstructionsMax {
		return &Error{
			Code:    apitypes.CodeInvalidRequest,
			Message: msgInvalid,
			Detail:  map[string]any{"field": "settings.instructions", "limit": apitypes.ConversationInstructionsMax},
		}
	}
	// The negated form also refuses NaN.
	if t := settings.Temperature; t != nil && !(*t >= 0 && *t <= apitypes.ConversationTemperatureMax) {
		return invalidField("settings.temperature")
	}
	if m := settings.MaxTokens; m != nil && (*m < 1 || *m > apitypes.MaxOutputMost) {
		return invalidField("settings.max_tokens")
	}
	return nil
}

// validMessage reports whether a message follows the rules of its role. A
// prompt has no thinking and no end. A reply ends in one of the five ways.
func validMessage(m apitypes.ConversationMessage) bool {
	switch m.Role {
	case apitypes.ConversationRoleUser:
		return m.Thinking == "" && m.Ended == ""
	case apitypes.ConversationRoleAssistant:
		switch m.Ended {
		case apitypes.ConversationEndedDone, apitypes.ConversationEndedLength,
			apitypes.ConversationEndedStopped, apitypes.ConversationEndedCut,
			apitypes.ConversationEndedFailed:
			return true
		}
	}
	return false
}

// checkSize returns the refusal of a conversation whose compact JSON is over
// MaxConversationBytes, or nil. Settings count only when they are given.
func checkSize(title, model string, settings *apitypes.ConversationSettings, messages []apitypes.ConversationMessage) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	body := struct {
		Title    string                         `json:"title"`
		Model    string                         `json:"model"`
		Settings *apitypes.ConversationSettings `json:"settings,omitempty"`
		Messages []apitypes.ConversationMessage `json:"messages"`
	}{title, model, settings, messages}
	if err := enc.Encode(body); err != nil {
		return fmt.Errorf("measure the conversation: %w", err)
	}
	// The encoder ends each value with a newline, which is not part of the
	// conversation.
	if buf.Len()-1 > MaxConversationBytes {
		return &Error{
			Code:    apitypes.CodeChatTooLarge,
			Message: msgTooLarge,
			Detail:  map[string]any{"limit_bytes": MaxConversationBytes},
		}
	}
	return nil
}

// invalidField returns the refusal of a field that breaks a rule. The detail
// names the field and never holds its value.
func invalidField(field string) *Error {
	return &Error{
		Code:    apitypes.CodeInvalidRequest,
		Message: msgInvalid,
		Detail:  map[string]any{"field": field},
	}
}
