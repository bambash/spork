package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The bytes of a reply that a tap keeps to find the usage object: the
// first tapHead bytes and the last tapTail bytes. A reply is never held
// whole.
const (
	tapHead = 8 << 10
	tapTail = 16 << 10
)

// Observer takes one record for each request that the gateway passed to an
// engine, when its reply has ended. The gateway calls it on the goroutine
// of the request, so it must return soon and be safe for concurrent use.
type Observer interface {
	// Observe takes the record of one finished request.
	Observe(f Finished)
}

// Finished is what the gateway knows of one request that reached an
// engine. It holds counts, times and names. It holds no text of the
// request or of the reply, no header and no key.
type Finished struct {
	// Start is when the gateway received the request.
	Start time.Time
	// InstanceID is the instance that answered. For a request that waited for a
	// load that failed, it is the instance that failed.
	InstanceID string
	// Route is the path of the allow-list, such as /v1/chat/completions.
	Route string
	// Status is the status of the reply. A reply that broke off is 502. A stream
	// that sent 200 before a load failed, or before the engine failed, has the
	// status of the failure.
	Status int
	// Code is the code of the gateway for a request that failed, such as
	// engine_error, or empty. It is always one of the codes in errors.go. It
	// never holds a code or a text of the engine.
	Code string
	// Stream says whether the reply was an event stream.
	Stream bool
	// FirstByte is the time from Start to the first byte of the reply of
	// the engine. A keep-alive comment of a load does not count, and a chunk
	// that only reports the prompt does not count. It is 0 when no byte
	// came.
	FirstByte time.Duration
	// Total is the time from Start to the end of the reply.
	Total time.Duration
	// WaitedForLoad says whether the request waited for a load on demand.
	WaitedForLoad bool
	// LoadWait is how long the request waited for the load.
	LoadWait time.Duration
	// Tokens are the counts of the usage object of the reply.
	Tokens TokenCounts
	// KeyName is the name of the gateway key of the request. It is empty for
	// a request without a key.
	KeyName string
}

// TokenCounts are the token counts of the usage object of a reply.
type TokenCounts struct {
	// Known says whether the reply had a usage object. The counts are 0
	// when it had none, such as an OpenAI stream that did not ask for it.
	Known bool
	// Prompt counts the prompt tokens, the cached ones included.
	Prompt int64
	// Cached counts the prompt tokens that came from the cache of the
	// engine.
	Cached int64
	// Output counts the tokens of the reply.
	Output int64
}

// tap watches the bytes of a reply as they pass. It passes every byte on
// unchanged and keeps only the time of the first byte, the first and the
// last bytes, and the times of a load on demand.
type tap struct {
	http.ResponseWriter
	clock Clock
	// first is when the first byte of the engine's reply passed. A chunk
	// that only reports the prompt does not count.
	first time.Time
	// stream says whether the reply is an event stream.
	stream bool
	// reported says that the stream has sent a report of the prompt.
	reported bool
	// head and tail are the first and the last bytes of the reply.
	head, tail []byte
	// loadFrom and loadDone are when the wait for a load began and ended.
	loadFrom, loadDone time.Time
}

// tapFor returns the tap of one request, or nil when the gateway has no
// observer.
func (g *Gateway) tapFor(w http.ResponseWriter) *tap {
	if g.observer == nil {
		return nil
	}
	return &tap{ResponseWriter: w, clock: g.clock}
}

// writerOr returns the tap as the writer of the request, or w when there is
// no tap.
func (t *tap) writerOr(w http.ResponseWriter) http.ResponseWriter {
	if t == nil {
		return w
	}
	return t
}

// Write passes the bytes on and keeps what the observer needs. A
// keep-alive comment is not part of the reply.
func (t *tap) Write(b []byte) (int, error) {
	n, err := t.ResponseWriter.Write(b)
	if n > 0 && string(b) != keepAliveComment {
		t.see(b[:n])
	}
	return n, err
}

// see keeps the time of the first byte, the head and the tail.
func (t *tap) see(b []byte) {
	if len(t.head) == 0 {
		t.stream = strings.HasPrefix(t.Header().Get("Content-Type"), "text/event-stream")
	}
	if t.first.IsZero() && !t.reportOnly(b) {
		t.first = t.clock.Now()
	}
	if room := tapHead - len(t.head); room > 0 {
		t.head = append(t.head, b[:min(room, len(b))]...)
	}
	if len(b) >= tapTail {
		t.tail = append(t.tail[:0], b[len(b)-tapTail:]...)
		return
	}
	if over := len(t.tail) + len(b) - tapTail; over > 0 {
		t.tail = append(t.tail[:0], t.tail[over:]...)
	}
	t.tail = append(t.tail, b...)
}

// reportOnly says whether a write holds only the report of the prompt, or an
// error that follows a report. Neither is a token, so neither is the first
// byte of the reply.
func (t *tap) reportOnly(b []byte) bool {
	if !t.stream {
		return false
	}
	last := lastEventOf(b)
	if bytes.Contains(last, promptProgressKey) {
		t.reported = true
		return true
	}
	return t.reported && (bytes.Contains(last, errorKey) || bytes.Contains(last, doneMark))
}

// Unwrap gives the real writer to http.ResponseController, which flushes a
// stream and sets deadlines.
func (t *tap) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// tapOf returns the tap under w, or nil.
func tapOf(w http.ResponseWriter) *tap {
	for {
		switch v := w.(type) {
		case *tap:
			return v
		case interface{ Unwrap() http.ResponseWriter }:
			w = v.Unwrap()
		default:
			return nil
		}
	}
}

// loadBegins notes that the request starts to wait for a load on demand.
func (g *Gateway) loadBegins(w http.ResponseWriter) {
	if t := tapOf(w); t != nil {
		t.loadFrom = g.clock.Now()
	}
}

// loadEnds notes that the load the request waited for is ready.
func (g *Gateway) loadEnds(w http.ResponseWriter) {
	if t := tapOf(w); t != nil && t.loadDone.IsZero() {
		t.loadDone = g.clock.Now()
	}
}

// observe gives the observer the record of a request that reached an
// engine. A request that reached none, such as a refused one, is only in
// the log. A request that waited for a load which failed is recorded against
// the instance that failed, with the status of the failure.
func (g *Gateway) observe(r *http.Request, c *call, t *tap, status int, start time.Time) {
	if g.observer == nil || t == nil || c.instance == "" {
		return
	}
	end := g.clock.Now()
	f := Finished{
		Start:      start,
		InstanceID: c.instance,
		Route:      r.URL.Path,
		Status:     status,
		Code:       c.code,
		Stream:     t.stream,
		Total:      end.Sub(start),
		Tokens:     usageOf(r.URL.Path, t.head, t.tail),
		KeyName:    c.keyName,
	}
	// An error that took the place of a reply is not a first token.
	if !t.first.IsZero() && c.failed == 0 {
		f.FirstByte = t.first.Sub(start)
	}
	if !t.loadFrom.IsZero() {
		done := t.loadDone
		if done.IsZero() {
			done = end
		}
		f.WaitedForLoad = true
		f.LoadWait = done.Sub(t.loadFrom)
	}
	g.notify(f)
}

// notify gives the record to the observer. A panic in the observer must not
// reach the server: the caller already has its reply, and the server would
// log a stack trace for it. The panic value is left out of the log, because
// it could hold text of a request.
func (g *Gateway) notify(f Finished) {
	defer func() {
		if recover() != nil {
			g.log.Warn("the usage observer failed; this request is not counted")
		}
	}()
	g.observer.Observe(f)
}

// usageBlock is the usage object of a reply in any API shape. A field that
// the reply does not have stays nil.
type usageBlock struct {
	PromptTokens        *int64       `json:"prompt_tokens"`
	CompletionTokens    *int64       `json:"completion_tokens"`
	PromptTokensDetails *cachedBlock `json:"prompt_tokens_details"`
	InputTokens         *int64       `json:"input_tokens"`
	OutputTokens        *int64       `json:"output_tokens"`
	InputTokensDetails  *cachedBlock `json:"input_tokens_details"`
	CacheReadTokens     *int64       `json:"cache_read_input_tokens"`
	CacheCreationTokens *int64       `json:"cache_creation_input_tokens"`
}

// cachedBlock is the details object of the prompt tokens.
type cachedBlock struct {
	CachedTokens *int64 `json:"cached_tokens"`
}

// maxCount is the largest token count that the gateway keeps. A larger count
// is capped at it, so no sum of counts can come near the 64-bit limit.
const maxCount = 1 << 40

// negative says whether a count of the object is below zero. Such an object
// is not a usage object: the counts it holds are unknown.
func (b usageBlock) negative() bool {
	for _, p := range []*int64{b.PromptTokens, b.CompletionTokens, b.InputTokens, b.OutputTokens,
		b.CacheReadTokens, b.CacheCreationTokens} {
		if p != nil && *p < 0 {
			return true
		}
	}
	for _, d := range []*cachedBlock{b.PromptTokensDetails, b.InputTokensDetails} {
		if d != nil && d.CachedTokens != nil && *d.CachedTokens < 0 {
			return true
		}
	}
	return false
}

func (b usageBlock) empty() bool {
	return b.PromptTokens == nil && b.CompletionTokens == nil && b.InputTokens == nil && b.OutputTokens == nil
}

// fill sets each field that b lacks from other.
func (b *usageBlock) fill(other usageBlock) {
	if b.PromptTokens == nil {
		b.PromptTokens = other.PromptTokens
	}
	if b.CompletionTokens == nil {
		b.CompletionTokens = other.CompletionTokens
	}
	if b.PromptTokensDetails == nil {
		b.PromptTokensDetails = other.PromptTokensDetails
	}
	if b.InputTokens == nil {
		b.InputTokens = other.InputTokens
	}
	if b.OutputTokens == nil {
		b.OutputTokens = other.OutputTokens
	}
	if b.InputTokensDetails == nil {
		b.InputTokensDetails = other.InputTokensDetails
	}
	if b.CacheReadTokens == nil {
		b.CacheReadTokens = other.CacheReadTokens
	}
	if b.CacheCreationTokens == nil {
		b.CacheCreationTokens = other.CacheCreationTokens
	}
}

// usageKey is the key of the usage object in every API shape. Inside a
// JSON text a quote is escaped, so a text of a reply that holds the word
// with quotes reads \"usage\" and does not match.
var usageKey = []byte(`"usage"`)

// promptProgressKey is the key of a report of the prompt. A text of a reply
// cannot match it, for the same reason as usageKey.
var promptProgressKey = []byte(`"prompt_progress"`)

// errorKey is the key of an error object in a stream. doneMark is the end
// marker of a stream. Both count as no first token only after a report of
// the prompt, so that a stream that fails while it reads is not counted.
var (
	errorKey = []byte(`"error"`)
	doneMark = []byte("[DONE]")
)

// findUsage returns the first usage object in data that decodes and holds a
// count, searched from the end when last is true. An object that is cut off
// at the edge of data does not decode and is skipped.
func findUsage(data []byte, last bool) (usageBlock, bool) {
	var at []int
	for i := 0; ; {
		j := bytes.Index(data[i:], usageKey)
		if j < 0 {
			break
		}
		at = append(at, i+j)
		i += j + len(usageKey)
	}
	if last {
		slices.Reverse(at)
	}
	for _, i := range at {
		rest := bytes.TrimLeft(data[i+len(usageKey):], " \t\r\n")
		if len(rest) == 0 || rest[0] != ':' {
			continue
		}
		var b usageBlock
		if err := json.NewDecoder(bytes.NewReader(rest[1:])).Decode(&b); err != nil || b.empty() || b.negative() {
			continue
		}
		return b, true
	}
	return usageBlock{}, false
}

// usageOf reads the token counts of a reply from its first and its last
// bytes. The last usage object counts, because a stream sends its totals
// at its end. A count that the last object lacks comes from the first: an
// Anthropic stream can send the input tokens in its first event only.
func usageOf(route string, head, tail []byte) TokenCounts {
	b, ok := findUsage(tail, true)
	if first, found := findUsage(head, false); found {
		if ok {
			b.fill(first)
		} else {
			b, ok = first, true
		}
	}
	if !ok {
		return TokenCounts{}
	}
	return b.counts(route == "/v1/messages")
}

// counts turns a usage object into the counts. OpenAI counts the cached
// tokens inside the prompt tokens. The Messages API leaves the tokens that
// were read from or written to the cache out of its input tokens. The
// Responses API counts the cached tokens inside its input tokens.
func (b usageBlock) counts(anthropic bool) TokenCounts {
	c := TokenCounts{Known: true}
	switch {
	case b.PromptTokens != nil || b.CompletionTokens != nil:
		c.Prompt = value(b.PromptTokens)
		c.Output = value(b.CompletionTokens)
		if b.PromptTokensDetails != nil {
			c.Cached = value(b.PromptTokensDetails.CachedTokens)
		}
	case anthropic || b.CacheReadTokens != nil || b.CacheCreationTokens != nil:
		c.Cached = value(b.CacheReadTokens)
		// Each input part is at most maxCount, so the sum cannot wrap; it
		// saturates at maxCount.
		c.Prompt = min(value(b.InputTokens)+c.Cached+value(b.CacheCreationTokens), maxCount)
		c.Output = value(b.OutputTokens)
	default:
		c.Prompt = value(b.InputTokens)
		c.Output = value(b.OutputTokens)
		if b.InputTokensDetails != nil {
			c.Cached = value(b.InputTokensDetails.CachedTokens)
		}
	}
	return c
}

// value returns a count, capped at maxCount. A missing count is 0. A count
// below zero never gets here: such an object is skipped by findUsage.
func value(p *int64) int64 {
	if p == nil {
		return 0
	}
	return min(*p, maxCount)
}
