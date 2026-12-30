// Package usage keeps the numbers of the requests that the gateway passed
// to a model: the last requests in memory for the request log, and the
// totals of each model in each hour in files under the history folder.
//
// It keeps counts, times, a status, a code and the names of models, engines and
// keys. Record has no field for the text of a prompt or a reply, for a
// header or for the value of a key, so none can reach the log, the files or the API.
//
// The history has one file for each day in UTC, usage-YYYY-MM-DD.jsonl,
// with one JSON line for each model, hour and key ID. A file is written whole,
// in one step, at most once a minute and at Close. The files of the days
// before the retention are removed at the start and at each write.
package usage

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// DefaultRequests is how many requests the request log keeps.
	DefaultRequests = 500
	// DefaultRetentionDays is how many days of history are kept when the
	// options name no number.
	DefaultRetentionDays = 400
	// flushEvery is the longest time that a new total stays in memory only.
	flushEvery = time.Minute
)

// Record is one request that the gateway passed to a model.
type Record struct {
	// Time is when the gateway received the request.
	Time time.Time
	// Model is the served name of the model that answered.
	Model string
	// Engine is the ID of the engine that served the model.
	Engine string
	// Route is the gateway path, such as /v1/chat/completions.
	Route string
	// Status is the HTTP status of the reply.
	Status int
	// Code is the code of the gateway for a request that failed, or empty. It
	// holds no text of the engine.
	Code string
	// Stream says whether the reply was an event stream.
	Stream bool
	// TokensKnown says whether the reply had a usage object. The counts are
	// 0 when it had none.
	TokensKnown bool
	// PromptTokens counts the prompt tokens, the cached ones included.
	PromptTokens int64
	// CachedTokens counts the prompt tokens that came from the cache.
	CachedTokens int64
	// OutputTokens counts the tokens of the reply.
	OutputTokens int64
	// FirstByte is the time from Time to the first token of the reply, or 0
	// when a stream held none (D1544).
	FirstByte time.Duration
	// ToolCallFirst says that the first token is a tool call with no text in
	// the same event. The reply then has no speed, because such a call can
	// come whole at the end of the stream (D1544). It is not saved.
	ToolCallFirst bool
	// Total is the time from Time to the end of the reply.
	Total time.Duration
	// WaitedForLoad says whether the request waited for a load on demand.
	WaitedForLoad bool
	// LoadWait is how long the request waited for the load.
	LoadWait time.Duration
	// KeyName is the name of the gateway key of the request, or empty.
	KeyName string
	// KeyID is the ID of that key, or empty for a request without a key. It is
	// no part of the value of the key.
	KeyID string
}

// CountTokensRoute is the gateway route that counts the tokens of a prompt
// without a reply. Its answer has no usage object by design.
const CountTokensRoute = "/v1/messages/count_tokens"

// APIOf returns the API of a gateway route.
func APIOf(route string) apitypes.UsageAPI {
	switch route {
	case "/v1/chat/completions":
		return apitypes.UsageAPIOpenAIChat
	case "/v1/completions":
		return apitypes.UsageAPIOpenAICompletions
	case "/v1/messages":
		return apitypes.UsageAPIAnthropicMessages
	}
	return apitypes.UsageAPIOther
}

// Speed returns the decode speed of a streamed reply in tokens per second:
// the output tokens after the first, over the time from the first token to
// the end of the reply. The time from the first token to the last covers
// one token fewer than the reply holds (field note FN-76). It returns false
// when the speed cannot be known: the reply was not a stream, it had no
// usage object, it had fewer than two output tokens, it held no content, its
// first token was a tool call, or it took no time after its first token.
func (r Record) Speed() (float64, bool) {
	tokens, seconds, ok := r.decode()
	if !ok {
		return 0, false
	}
	return float64(tokens) / seconds, true
}

// decode returns the output tokens after the first, and the time from the
// first token to the end, of a streamed reply that has a speed. The request
// log and the history use this one rule, so their numbers agree.
func (r Record) decode() (tokens int64, seconds float64, ok bool) {
	if !r.Stream || !r.TokensKnown || r.OutputTokens < 2 || r.FirstByte <= 0 || r.ToolCallFirst {
		return 0, 0, false
	}
	seconds = (r.Total - r.FirstByte).Seconds()
	if seconds <= 0 {
		return 0, 0, false
	}
	return r.OutputTokens - 1, seconds, true
}

// wire returns the entry of the request log.
func (r Record) wire() apitypes.UsageRequest {
	out := apitypes.UsageRequest{
		At:           r.Time,
		Model:        r.Model,
		Engine:       r.Engine,
		API:          APIOf(r.Route),
		Status:       r.Status,
		Code:         r.Code,
		TotalSeconds: r.Total.Seconds(),
		KeyName:      r.KeyName,
		KeyID:        r.KeyID,
	}
	if r.TokensKnown {
		out.PromptTokens = ptr(r.PromptTokens)
		out.CachedTokens = ptr(r.CachedTokens)
		out.OutputTokens = ptr(r.OutputTokens)
	}
	if r.WaitedForLoad {
		out.LoadWaitSeconds = ptr(r.LoadWait.Seconds())
	}
	if r.Stream && r.FirstByte > 0 {
		out.FirstTokenSeconds = ptr(r.FirstByte.Seconds())
	}
	if speed, ok := r.Speed(); ok {
		out.DecodeTokensPerSecond = ptr(speed)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

// Options is what New needs.
type Options struct {
	// Dir is the history folder. It must exist. It is required when Enabled
	// is true.
	Dir string
	// Enabled turns the history on. Off, no file is written and History has
	// no hours. The request log works either way, in memory.
	Enabled bool
	// RetentionDays is how many days of history are kept. 0 or less means
	// DefaultRetentionDays.
	RetentionDays int
	// Requests is how many requests the request log keeps. 0 or less means
	// DefaultRequests.
	Requests int
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Logger takes the failures of the history files. Nil means
	// slog.Default.
	Logger *slog.Logger
	// ReadFile reads a history file. Nil means the system. A test gives a
	// function that fails.
	ReadFile func(path string) ([]byte, error)
}

// Recorder keeps the request log and the usage history. It is safe for
// concurrent use.
type Recorder struct {
	dir       string
	enabled   bool
	retention int
	now       func() time.Time
	log       *slog.Logger
	// readFile reads a history file. Nil means the system.
	readFile func(path string) ([]byte, error)
	// remove deletes a history file, in a clear and when a day is older than
	// the retention. It is os.Remove, and a test replaces it.
	remove func(path string) error
	// readDir lists the history folder. It is os.ReadDir, and a test replaces
	// it.
	readDir func(name string) ([]os.DirEntry, error)

	mu sync.Mutex
	// ring holds the last requests. next is the place of the next one, and
	// count is how many places hold a request.
	ring        []Record
	next, count int
	// days holds the totals of the days that changed since the start, by
	// day as YYYY-MM-DD in UTC.
	days map[string]*day
	// flushed is when the history files were last written.
	flushed time.Time
}

// New builds a recorder. With the history on, it removes the files of the
// days before the retention.
func New(opts Options) (*Recorder, error) {
	if opts.Enabled && opts.Dir == "" {
		return nil, errors.New("build the usage recorder: the history folder is required")
	}
	r := &Recorder{
		dir:       opts.Dir,
		enabled:   opts.Enabled,
		retention: opts.RetentionDays,
		now:       opts.Now,
		log:       opts.Logger,
		readFile:  opts.ReadFile,
		remove:    os.Remove,
		readDir:   os.ReadDir,
		days:      map[string]*day{},
	}
	if r.retention <= 0 {
		r.retention = DefaultRetentionDays
	}
	size := opts.Requests
	if size <= 0 {
		size = DefaultRequests
	}
	r.ring = make([]Record, size)
	if r.now == nil {
		r.now = time.Now
	}
	if r.log == nil {
		r.log = slog.Default()
	}
	r.flushed = r.now()
	if r.enabled {
		if err := r.pruneLocked(r.flushed); err != nil {
			r.log.Warn("old usage history could not be removed", "error", err)
		}
	}
	return r, nil
}

// Add takes the record of one finished request. With the history on, it
// adds the request to the totals of its model and hour, and writes the
// files when the last write is a minute old.
func (r *Recorder) Add(rec Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ring[r.next] = rec
	r.next = (r.next + 1) % len(r.ring)
	if r.count < len(r.ring) {
		r.count++
	}
	if !r.enabled {
		return
	}
	r.addHourLocked(rec)
	if now := r.now(); now.Sub(r.flushed) >= flushEvery {
		if err := r.flushLocked(now); err != nil {
			r.log.Warn("the usage history could not be written", "error", err)
		}
	}
}

// Requests returns the request log, newest first.
func (r *Recorder) Requests() apitypes.UsageRequestsResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]apitypes.UsageRequest, 0, r.count)
	for i := 1; i <= r.count; i++ {
		out = append(out, r.ring[(r.next-i+len(r.ring))%len(r.ring)].wire())
	}
	return apitypes.UsageRequestsResponse{Requests: out, Capacity: len(r.ring)}
}

// Close writes the totals that are in memory only. A day whose file is not read
// at the close is not written, and its file is kept as it is. The counts of this
// run for that day are lost: they cannot join a file that Spork cannot read.
func (r *Recorder) Close(_ context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled {
		return nil
	}
	return r.flushLocked(r.now())
}
