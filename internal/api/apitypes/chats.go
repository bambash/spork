package apitypes

import "time"

// TopicChats is the topic of the event that the daemon sends when the list
// of the conversations changes. Its data is a ConversationChange.
const TopicChats = "chats"

// The roles of a conversation message.
const (
	// ConversationRoleUser is the role of a prompt that the user wrote.
	ConversationRoleUser = "user"
	// ConversationRoleAssistant is the role of a reply of the model.
	ConversationRoleAssistant = "assistant"
)

// How a reply ended. A user message has an empty Ended.
const (
	// ConversationEndedDone: the model ended the reply.
	ConversationEndedDone = "done"
	// ConversationEndedLength: the reply reached its token limit.
	ConversationEndedLength = "length"
	// ConversationEndedStopped: the user stopped the reply.
	ConversationEndedStopped = "stopped"
	// ConversationEndedCut: the stream broke before its end.
	ConversationEndedCut = "cut"
	// ConversationEndedFailed: the request was refused, or the engine sent
	// an error.
	ConversationEndedFailed = "failed"
)

// ConversationMessage is one message of a conversation.
type ConversationMessage struct {
	// Role is ConversationRoleUser or ConversationRoleAssistant.
	Role string `json:"role"`
	// Content is the text of the message.
	Content string `json:"content"`
	// Thinking is the reasoning that came with a reply. It is empty for a
	// prompt.
	Thinking string `json:"thinking"`
	// Ended is how a reply ended: one of the ConversationEnded constants.
	// It is empty for a prompt.
	Ended string `json:"ended"`
}

// The limits of ConversationSettings. The longest reply goes up to MaxOutputMost.
const (
	// ConversationInstructionsMax is the longest instructions, in Unicode code points.
	ConversationInstructionsMax = 20000
	// ConversationTemperatureMax is the highest temperature. The lowest is 0.
	ConversationTemperatureMax = 2
)

// ConversationSettings are the values that a client sends with each request
// of a conversation. A value that is not set leaves the choice to the model.
type ConversationSettings struct {
	// Instructions go to the model as the first message, or empty.
	Instructions string `json:"instructions"`
	// Temperature is from 0 to ConversationTemperatureMax, or null.
	Temperature *float64 `json:"temperature" tstype:"number | null,required"`
	// MaxTokens is the longest reply in tokens, from 1 to MaxOutputMost, or null.
	MaxTokens *int `json:"max_tokens" tstype:"number | null,required"`
	// ThinkingOff asks the model to answer without thinking. False leaves the
	// choice to the model.
	ThinkingOff bool `json:"thinking_off"`
}

// ConversationSummary is a conversation without its messages. The list
// holds these.
type ConversationSummary struct {
	// ID is the ID that the daemon made.
	ID string `json:"id"`
	// Title is the title of the conversation.
	Title string `json:"title"`
	// Model is the name of the model of the last reply, or empty.
	Model string `json:"model"`
	// CreatedAt is the time when the conversation was made.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the time of the last change.
	UpdatedAt time.Time `json:"updated_at"`
	// Revision is 1 at first, and one more with each save. A save names the
	// revision that it read.
	Revision int `json:"revision"`
}

// Conversation is a conversation with its messages.
type Conversation struct {
	// ID is the ID that the daemon made.
	ID string `json:"id"`
	// Title is the title of the conversation.
	Title string `json:"title"`
	// Model is the name of the model of the last reply, or empty.
	Model string `json:"model"`
	// CreatedAt is the time when the conversation was made.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the time of the last change.
	UpdatedAt time.Time `json:"updated_at"`
	// Revision is the revision of the conversation.
	Revision int `json:"revision"`
	// Settings are the settings of the conversation.
	Settings ConversationSettings `json:"settings"`
	// Messages are the messages, oldest first.
	Messages []ConversationMessage `json:"messages"`
}

// ConversationList is the answer of the list of the conversations.
type ConversationList struct {
	// Chats are the conversations, newest change first. It is empty when
	// KeepHistory is false.
	Chats []ConversationSummary `json:"chats"`
	// KeepHistory is the value of chat.keep_history.
	KeepHistory bool `json:"keep_history"`
}

// ConversationCreateRequest is the body of the request that makes a
// conversation.
type ConversationCreateRequest struct {
	// Title is the title of the new conversation.
	Title string `json:"title"`
	// Model is the name of the model of the last reply, or empty.
	Model string `json:"model" openapi:"optional"`
	// Settings are the settings of the new conversation. A request without
	// the field sets none.
	Settings *ConversationSettings `json:"settings,omitempty"`
	// Messages are the messages of the new conversation.
	Messages []ConversationMessage `json:"messages"`
}

// ConversationSaveRequest is the body of the request that replaces the title
// and the messages of a conversation.
type ConversationSaveRequest struct {
	// Revision is the revision that the client read. A different one gets
	// the code chat_revision_stale.
	Revision int `json:"revision"`
	// Title is the new title.
	Title string `json:"title"`
	// Model is the name of the model of the last reply, or empty.
	Model string `json:"model" openapi:"optional"`
	// Settings replace the settings of the conversation. A request without
	// the field keeps the stored ones.
	Settings *ConversationSettings `json:"settings,omitempty"`
	// Messages replace the messages of the conversation. An empty list
	// empties it. Null is refused.
	Messages []ConversationMessage `json:"messages"`
}

// ConversationChange is the data of the event with the topic TopicChats. The
// event holds no title and no text. An empty ID means that more than one
// conversation can have changed.
type ConversationChange struct {
	// ID is the ID of the conversation that changed, or empty.
	ID string `json:"id"`
}

// ChatSettings is the answer of the setting of the conversations.
type ChatSettings struct {
	// KeepHistory is the value of chat.keep_history.
	KeepHistory bool `json:"keep_history"`
	// Stored is the number of conversations in the store. It counts also
	// when KeepHistory is false.
	Stored int `json:"stored"`
}

// ChatSettingsRequest is the body of the request that changes the setting of
// the conversations.
type ChatSettingsRequest struct {
	// KeepHistory is the new value of chat.keep_history.
	KeepHistory bool `json:"keep_history" openapi:"optional"`
}

// The codes of the conversation routes. A service puts its codes beside its
// wire types, as the bench does.
const (
	// CodeChatNotFound: no conversation has this ID. The status is 404.
	CodeChatNotFound = "chat_not_found"
	// CodeChatRevisionStale: the save names a revision that is not the
	// current one. The detail "revision" holds the current one. The status
	// is 409.
	CodeChatRevisionStale = "chat_revision_stale"
	// CodeChatHistoryOff: chat.keep_history is off, so a conversation is not
	// saved. The status is 409.
	CodeChatHistoryOff = "chat_history_off"
	// CodeChatStoreFull: the store holds the most conversations that it
	// takes. The detail "limit" holds that number. Spork never deletes a
	// conversation by itself. The status is 409.
	CodeChatStoreFull = "chat_store_full"
	// CodeChatTooLarge: a conversation is too large. The detail "limit_bytes"
	// or "limit_messages" names the limit that it passed. The status is 413.
	CodeChatTooLarge = "chat_too_large"
	// CodeChatTitleTooLong: the title has more characters than the limit.
	// The detail "field" is "title" and "limit" holds the limit. The status
	// is 400.
	CodeChatTitleTooLong = "chat_title_too_long"
)
