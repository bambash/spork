package apitypes

// The chat route of the control API, POST /api/v1/chat/completions, takes
// the body of the OpenAI chat API and answers in the shape of that API. The
// gateway passes the request to the ready instance whose served name is
// ChatRequest.Model. The types below are the part of that shape that the
// workbench sends and reads.

// ChatMessage is one message of a conversation, in the shape of the OpenAI
// chat API.
type ChatMessage struct {
	// Role is "system", "user" or "assistant".
	Role string `json:"role"`
	// Content is the text of the message.
	Content string `json:"content"`
}

// ChatStreamOptions are the stream options of a ChatRequest.
type ChatStreamOptions struct {
	// IncludeUsage asks for one last chunk with the token counts.
	IncludeUsage bool `json:"include_usage"`
}

// ChatRequest is the body that the workbench sends to
// POST /api/v1/chat/completions. The route passes every field to the engine
// unchanged; these are the fields that the workbench sets.
type ChatRequest struct {
	// Model is the served name of the instance: Instance.ServedName.
	Model string `json:"model" openapi:"optional"`
	// Messages is the conversation, oldest first. It is never empty.
	Messages []ChatMessage `json:"messages"`
	// Stream asks for the answer as server-sent events of ChatChunk.
	Stream bool `json:"stream" openapi:"optional"`
	// StreamOptions can be left out.
	StreamOptions *ChatStreamOptions `json:"stream_options,omitempty"`
	// Temperature is left out when the model chooses it.
	Temperature *float64 `json:"temperature,omitempty"`
	// MaxTokens is the longest reply in tokens. It is left out when the
	// model chooses it.
	MaxTokens *int `json:"max_tokens,omitempty"`
	// ReasoningEffort is ReasoningLevelNone to turn thinking off. It is left
	// out when the model decides, and for an instance without ThinkingSwitch.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// ReturnProgress asks for ChatChunk.PromptProgress while the engine reads
	// the prompt. The workbench sets it only for an instance whose
	// ReportsPromptProgress is true, and leaves it out otherwise.
	ReturnProgress bool `json:"return_progress,omitempty"`
}

// ChatPromptProgress is how much of the prompt the engine has read.
type ChatPromptProgress struct {
	// Total is the number of tokens of the prompt.
	Total int `json:"total"`
	// Cache is the number of tokens that came from the cache of the engine.
	Cache int `json:"cache"`
	// Processed is the number of tokens read so far, Cache included.
	Processed int `json:"processed"`
	// TimeMS is the time that the engine has spent on the prompt, in
	// milliseconds.
	TimeMS int `json:"time_ms"`
}

// ChatDelta is the new part of the reply in one ChatChunk.
type ChatDelta struct {
	// Role is set in the first chunk only.
	Role string `json:"role,omitempty"`
	// Content is the new text. It is missing or null in a chunk without text.
	Content *string `json:"content,omitempty" tstype:"string | null"`
}

// ChatChunkChoice is one entry of ChatChunk.Choices.
type ChatChunkChoice struct {
	// Index is the number of the choice. The workbench asks for one.
	Index int `json:"index"`
	// Delta is the new part of the reply.
	Delta ChatDelta `json:"delta"`
	// FinishReason is null until the last chunk of the choice: then "stop",
	// or "length" when the reply reached its token limit.
	FinishReason *string `json:"finish_reason" tstype:"string | null,required"`
}

// ChatUsage holds the token counts of a reply.
type ChatUsage struct {
	// PromptTokens is the number of tokens of the prompt.
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens is the number of tokens of the reply.
	CompletionTokens int `json:"completion_tokens"`
	// TotalTokens is the sum of both.
	TotalTokens int `json:"total_tokens"`
}

// ChatFault is the error of an answer in the shape of the OpenAI API, of the
// gateway or of an engine. (Not "ChatError": the error codes of this
// package are Code constants, and the name stays clear of them.)
type ChatFault struct {
	// Message is for people.
	Message string `json:"message"`
	// Type is the class of the error, such as "invalid_request_error".
	Type string `json:"type"`
	// Code is stable and for programs. An engine may send null.
	Code *string `json:"code" tstype:"string | null"`
}

// ChatFaultBody is the body of an error answer of the chat route in the
// shape of the OpenAI API. An engine may also send it as one event in the
// middle of a stream.
type ChatFaultBody struct {
	// Error is the error.
	Error ChatFault `json:"error"`
}

// ChatChunk is one event of a streamed chat answer. The stream ends with an
// event whose data is "[DONE]" (ChatStreamDone).
type ChatChunk struct {
	// ID names the reply.
	ID string `json:"id"`
	// Model is the served name that answered.
	Model string `json:"model"`
	// Choices holds one entry, or none in the usage chunk.
	Choices []ChatChunkChoice `json:"choices"`
	// Usage is set in the last chunk when ChatStreamOptions.IncludeUsage
	// was asked for. It is null or missing otherwise.
	Usage *ChatUsage `json:"usage,omitempty" tstype:"ChatUsage | null"`
	// Error is set by an engine that fails in the middle of a stream.
	Error *ChatFault `json:"error,omitempty"`
	// PromptProgress is set in the chunks before the first token, when
	// ChatRequest.ReturnProgress asked for it.
	PromptProgress *ChatPromptProgress `json:"prompt_progress,omitempty"`
}

// ChatStreamDone is the data of the last event of a streamed chat answer.
const ChatStreamDone = "[DONE]"
