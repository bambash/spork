package apitypes

import "time"

// The names of the query parameters of the usage history route.
const (
	// UsageFromParameter is the start of the span, in RFC 3339.
	UsageFromParameter = "from"
	// UsageToParameter is the end of the span, in RFC 3339.
	UsageToParameter = "to"
)

// UsageAPI is the API of a request: one of the UsageAPI constants.
type UsageAPI string

// The APIs of a request.
const (
	// UsageAPIOpenAIChat is POST /v1/chat/completions.
	UsageAPIOpenAIChat UsageAPI = "openai_chat"
	// UsageAPIOpenAICompletions is POST /v1/completions.
	UsageAPIOpenAICompletions UsageAPI = "openai_completions"
	// UsageAPIAnthropicMessages is POST /v1/messages.
	UsageAPIAnthropicMessages UsageAPI = "anthropic_messages"
	// UsageAPIOther is every other route of the gateway, such as the
	// embeddings.
	UsageAPIOther UsageAPI = "other"
)

// UsageRequest is one entry of the request log: a request that the gateway
// passed to a model. It holds counts, times and names. It never holds a
// text of the prompt or of the reply, a header or the value of a key.
type UsageRequest struct {
	// At is when the gateway received the request.
	At time.Time `json:"at"`
	// Model is the served name of the model that answered.
	Model string `json:"model"`
	// Engine is the ID of the engine that served the model, such as "fake".
	Engine string `json:"engine"`
	// API is the API of the request.
	API UsageAPI `json:"api"`
	// Status is the HTTP status of the reply. A reply that broke off is 502. A
	// stream in which the engine failed is 500, although the client saw 200.
	Status int `json:"status"`
	// Code is the code of the gateway for a request that failed, such as
	// engine_error. It is empty for a request with no such code.
	Code string `json:"code"`
	// PromptTokens counts the tokens of the prompt, the cached ones included.
	// It is null when the reply had no usage object.
	PromptTokens *int64 `json:"prompt_tokens" tstype:"number | null,required"`
	// CachedTokens counts the prompt tokens that came from the cache of the
	// engine. It is null when the reply had no usage object.
	CachedTokens *int64 `json:"cached_tokens" tstype:"number | null,required"`
	// OutputTokens counts the tokens of the reply. It is null when the reply
	// had no usage object.
	OutputTokens *int64 `json:"output_tokens" tstype:"number | null,required"`
	// LoadWaitSeconds is the time that the request waited for its model to
	// load. It is null when the request did not wait for a load.
	LoadWaitSeconds *float64 `json:"load_wait_seconds" tstype:"number | null,required"`
	// FirstTokenSeconds is the time from the start of the request to the first
	// token of a streamed reply: its first text, reasoning text or tool call.
	// It is null for a reply that was not a stream, and for a stream that held
	// none of them. A reply whose first token is a tool call has a first-token
	// time and no reply speed.
	FirstTokenSeconds *float64 `json:"first_token_seconds" tstype:"number | null,required"`
	// TotalSeconds is the time from the start of the request to the end of
	// the reply.
	TotalSeconds float64 `json:"total_seconds"`
	// DecodeTokensPerSecond is the output tokens after the first, over the
	// time from the first token to the end of a streamed reply, as the
	// gateway measured it. A reply whose first token is a tool call has no
	// speed. It is null when it cannot be known.
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second" tstype:"number | null,required"`
	// KeyName is the name of the gateway key of the request. It is empty for
	// a request without a key.
	KeyName string `json:"key_name"`
	// KeyID is the ID of that key, as the list of the keys shows it. It is
	// empty for a request without a key. A key that was revoked keeps its ID
	// here.
	KeyID string `json:"key_id"`
}

// UsageRequestsResponse is the answer of GET /api/v1/usage/requests.
type UsageRequestsResponse struct {
	// Requests holds the last requests, newest first.
	Requests []UsageRequest `json:"requests"`
	// Capacity is how many requests the log keeps.
	Capacity int `json:"capacity"`
}

// UsageHour is the totals of one model in one hour, over all keys.
type UsageHour struct {
	// Hour is the start of the hour, in UTC.
	Hour time.Time `json:"hour"`
	// Model is the served name of the model.
	Model string `json:"model"`
	// Requests counts the requests.
	Requests int64 `json:"requests"`
	// Errors counts the requests whose status was 400 or higher.
	Errors int64 `json:"errors"`
	// PromptTokens counts the prompt tokens, the cached ones included.
	PromptTokens int64 `json:"prompt_tokens"`
	// CachedTokens counts the prompt tokens that came from the cache.
	CachedTokens int64 `json:"cached_tokens"`
	// OutputTokens counts the tokens of the replies.
	OutputTokens int64 `json:"output_tokens"`
	// Seconds is the sum of the total times of the requests.
	Seconds float64 `json:"seconds"`
	// UncountedRequests counts the requests whose status was below 400 and
	// whose reply had no usage object. A token count request is not one of
	// them: its answer is the count itself. The tokens of a counted request
	// are in the totals. It is 0 in an hour that an earlier version of Spork
	// wrote.
	UncountedRequests int64 `json:"uncounted_requests"`
	// DecodeRequests counts the streamed replies that DecodeTokens and
	// DecodeSeconds cover.
	DecodeRequests int64 `json:"decode_requests"`
	// DecodeTokens is the sum of the output tokens after the first of each
	// of these replies.
	DecodeTokens int64 `json:"decode_tokens"`
	// DecodeSeconds is the sum of the times from the first token to the end
	// of each of these replies, as the gateway measured them. In hours that
	// an earlier version of Spork wrote, the time can start at an earlier
	// event of the stream.
	DecodeSeconds float64 `json:"decode_seconds"`
}

// UsageKeyTotals is the totals of one gateway key over the whole span.
type UsageKeyTotals struct {
	// KeyID is the ID of the key, as the list of the keys shows it. It is
	// empty for the requests without a key. It is null for the requests that
	// an earlier version of Spork saved, which kept no key. The ID of a revoked
	// key stays.
	KeyID *string `json:"key_id" tstype:"string | null,required"`
	// Requests counts the requests.
	Requests int64 `json:"requests"`
	// Errors counts the requests whose status was 400 or higher.
	Errors int64 `json:"errors"`
	// PromptTokens counts the prompt tokens, the cached ones included.
	PromptTokens int64 `json:"prompt_tokens"`
	// CachedTokens counts the prompt tokens that came from the cache.
	CachedTokens int64 `json:"cached_tokens"`
	// OutputTokens counts the tokens of the replies.
	OutputTokens int64 `json:"output_tokens"`
	// Seconds is the sum of the total times of the requests.
	Seconds float64 `json:"seconds"`
	// UncountedRequests counts the replies without token counts, by the rule
	// of UsageHour.
	UncountedRequests int64 `json:"uncounted_requests"`
	// DecodeRequests counts the streamed replies that DecodeTokens and
	// DecodeSeconds cover.
	DecodeRequests int64 `json:"decode_requests"`
	// DecodeTokens is the sum of the output tokens after the first of each of
	// these replies.
	DecodeTokens int64 `json:"decode_tokens"`
	// DecodeSeconds is the sum of the times from the first token to the end of
	// each of these replies.
	DecodeSeconds float64 `json:"decode_seconds"`
}

// UsageHistoryResponse is the answer of GET /api/v1/usage/history.
type UsageHistoryResponse struct {
	// Enabled says whether the history is on (the setting history.enabled).
	// When it is off, Hours and Keys are empty.
	Enabled bool `json:"enabled"`
	// RetentionDays is how many days of history are kept.
	RetentionDays int `json:"retention_days"`
	// Hours holds the totals of each model in each hour of the span, oldest
	// first, and by model within an hour.
	Hours []UsageHour `json:"hours"`
	// Keys holds the totals of each gateway key over the whole span, for all
	// models. The requests without a key come first, then the keys by ID, then
	// the requests whose key is not recorded. The rows add up to the totals of
	// Hours.
	Keys []UsageKeyTotals `json:"keys"`
}
