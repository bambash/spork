package chats

import (
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestValidID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"c-0011223344556677", true},
		{"c-ffffffffffffffff", true},
		{"c-", false},
		{"c-001122334455667", false},
		{"c-00112233445566778", false},
		{"c-00112233445566AB", false},
		{"n-0011223344556677", false},
		{"../0011223344556677", false},
		{"c-0011223344556677.json", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := validID(tt.id); got != tt.want {
			t.Errorf("validID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

// okMessage is a prompt that passes every rule.
var okMessage = apitypes.ConversationMessage{Role: apitypes.ConversationRoleUser, Content: "x"}

func TestAMessageThatDoesNotFitIsRefused(t *testing.T) {
	reply := func(ended string) apitypes.ConversationMessage {
		return apitypes.ConversationMessage{Role: apitypes.ConversationRoleAssistant, Content: "y", Ended: ended}
	}
	tests := []struct {
		name     string
		title    string
		model    string
		messages []apitypes.ConversationMessage
		field    string
		index    int
		hasIndex bool
	}{
		{name: "empty title", title: "", messages: []apitypes.ConversationMessage{}, field: "title"},
		{name: "blank title", title: "  \t ", messages: []apitypes.ConversationMessage{}, field: "title"},
		{name: "title with a newline", title: "a\nb", messages: []apitypes.ConversationMessage{}, field: "title"},
		{name: "model with a control character", title: "t", model: "m\x07", messages: []apitypes.ConversationMessage{}, field: "model"},
		{name: "messages missing", title: "t", messages: nil, field: "messages"},
		{name: "unknown role", title: "t", messages: []apitypes.ConversationMessage{{Role: "system", Content: "x"}}, field: "messages", index: 0, hasIndex: true},
		{name: "prompt with thinking", title: "t", messages: []apitypes.ConversationMessage{okMessage, {Role: apitypes.ConversationRoleUser, Thinking: "x"}}, field: "messages", index: 1, hasIndex: true},
		{name: "prompt with an end", title: "t", messages: []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Ended: apitypes.ConversationEndedDone}}, field: "messages", index: 0, hasIndex: true},
		{name: "reply without an end", title: "t", messages: []apitypes.ConversationMessage{reply("")}, field: "messages", index: 0, hasIndex: true},
		{name: "reply with an unknown end", title: "t", messages: []apitypes.ConversationMessage{reply("paused")}, field: "messages", index: 0, hasIndex: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRequest(tt.title, tt.model, nil, tt.messages)
			if errCode(err) != apitypes.CodeInvalidRequest && errCode(err) != apitypes.CodeChatTitleTooLong {
				t.Fatalf("checkRequest = %v, want a refusal", err)
			}
			if got := errDetail2(err, "field"); got != tt.field {
				t.Errorf("field = %v, want %q", got, tt.field)
			}
			if tt.hasIndex {
				if got := errDetail2(err, "index"); got != tt.index {
					t.Errorf("index = %v, want %d", got, tt.index)
				}
			}
		})
	}
}

// TestEveryEndIsAccepted checks each of the five ways that a reply ends.
func TestEveryEndIsAccepted(t *testing.T) {
	for _, ended := range []string{
		apitypes.ConversationEndedDone,
		apitypes.ConversationEndedLength,
		apitypes.ConversationEndedStopped,
		apitypes.ConversationEndedCut,
		apitypes.ConversationEndedFailed,
	} {
		msgs := []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleAssistant, Content: "y", Ended: ended}}
		if err := checkRequest("t", "", nil, msgs); err != nil {
			t.Errorf("reply ended %q: %v", ended, err)
		}
	}
}

// TestSettingsOutsideTheirLimitsAreRefused checks the edges of each limit.
// Each refusal names its field and never its value.
func TestSettingsOutsideTheirLimitsAreRefused(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	n := func(v int) *int { return &v }
	longest := strings.Repeat("é", apitypes.ConversationInstructionsMax)
	tests := []struct {
		name     string
		settings *apitypes.ConversationSettings
		field    string // "" means the settings pass
	}{
		{name: "nil settings", settings: nil},
		{name: "empty settings", settings: &apitypes.ConversationSettings{}},
		{name: "temperature 0", settings: &apitypes.ConversationSettings{Temperature: f(0)}},
		{name: "temperature 2", settings: &apitypes.ConversationSettings{Temperature: f(2)}},
		{name: "temperature -0.1", settings: &apitypes.ConversationSettings{Temperature: f(-0.1)}, field: "settings.temperature"},
		{name: "temperature 2.1", settings: &apitypes.ConversationSettings{Temperature: f(2.1)}, field: "settings.temperature"},
		{name: "longest reply 1", settings: &apitypes.ConversationSettings{MaxTokens: n(1)}},
		{name: "longest reply most", settings: &apitypes.ConversationSettings{MaxTokens: n(apitypes.MaxOutputMost)}},
		{name: "longest reply 0", settings: &apitypes.ConversationSettings{MaxTokens: n(0)}, field: "settings.max_tokens"},
		{name: "longest reply one over", settings: &apitypes.ConversationSettings{MaxTokens: n(apitypes.MaxOutputMost + 1)}, field: "settings.max_tokens"},
		{name: "instructions of the limit", settings: &apitypes.ConversationSettings{Instructions: longest}},
		{name: "instructions one over", settings: &apitypes.ConversationSettings{Instructions: longest + "é"}, field: "settings.instructions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRequest("t", "", tt.settings, []apitypes.ConversationMessage{})
			if tt.field == "" {
				if err != nil {
					t.Fatalf("checkRequest = %v, want no refusal", err)
				}
				return
			}
			if got := errDetail2(err, "field"); got != tt.field {
				t.Fatalf("checkRequest = %v, want a refusal of %q", err, tt.field)
			}
			if strings.Contains(err.Error(), "é") {
				t.Errorf("the refusal holds a value: %v", err)
			}
		})
	}
}

// errDetail2 returns one value of the detail of a refusal, or nil.
func errDetail2(err error, key string) any {
	var e *Error
	if !errors.As(err, &e) {
		return nil
	}
	return e.Detail[key]
}
