package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Clock is the time source of the bench. fake.ManualClock fits it.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
}

type systemClock struct{}

// Now returns the real time.
func (systemClock) Now() time.Time { return time.Now() }

// maxLine is the longest line of a stream that the reader reads. A longer
// line is skipped.
const maxLine = 1 << 20

// maxErrorBody is how much of an error answer the reader keeps.
const maxErrorBody = 8 << 10

// usageBlock is the usage object of an OpenAI chat stream.
type usageBlock struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// streamChunk is what the reader reads of one chunk. Reasoning text counts
// as output, as the engines that send it count it.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *usageBlock `json:"usage"`
}

// reading is what one streamed reply gave.
type reading struct {
	status int
	// first and last are when the first and the last chunk with text
	// arrived. first is zero when no chunk held text.
	first, last time.Time
	// chunks counts the chunks that held text.
	chunks int
	// usage is the last usage block of the reply, or nil.
	usage *usageBlock
	// errBody is the start of the body of an answer that is not 200.
	errBody []byte
}

// streamReader is the http.ResponseWriter that the bench gives the
// gateway. It reads the server-sent events of a chat stream as they are
// written, and notes the time of each write that ends a chunk with text.
// It keeps no text of the reply.
type streamReader struct {
	clock    Clock
	header   http.Header
	r        reading
	line     []byte
	overlong bool
}

func newStreamReader(clock Clock) *streamReader {
	return &streamReader{clock: clock, header: make(http.Header)}
}

// Header returns the headers of the answer.
func (s *streamReader) Header() http.Header { return s.header }

// WriteHeader keeps the first final status.
func (s *streamReader) WriteHeader(status int) {
	if s.r.status == 0 && status >= 200 {
		s.r.status = status
	}
}

// Flush does nothing: the reader reads each write at once. It must exist,
// because the gateway and the engines flush after each event.
func (s *streamReader) Flush() {}

// Write reads the bytes of the answer.
func (s *streamReader) Write(p []byte) (int, error) {
	if s.r.status == 0 {
		s.r.status = http.StatusOK
	}
	if s.r.status != http.StatusOK {
		if room := maxErrorBody - len(s.r.errBody); room > 0 {
			s.r.errBody = append(s.r.errBody, p[:min(room, len(p))]...)
		}
		return len(p), nil
	}
	at := s.clock.Now()
	for _, b := range p {
		if b == '\n' {
			if !s.overlong {
				s.readLine(s.line, at)
			}
			s.line, s.overlong = s.line[:0], false
			continue
		}
		if len(s.line) >= maxLine {
			s.overlong = true
			continue
		}
		s.line = append(s.line, b)
	}
	return len(p), nil
}

// readLine reads one line of the stream that arrived at the time at.
func (s *streamReader) readLine(line []byte, at time.Time) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return
	}
	var c streamChunk
	if err := json.Unmarshal(data, &c); err != nil {
		return
	}
	if c.Usage != nil {
		s.r.usage = c.Usage
	}
	for _, choice := range c.Choices {
		d := choice.Delta
		if d.Content == "" && d.ReasoningContent == "" && d.Reasoning == "" {
			continue
		}
		if s.r.first.IsZero() {
			s.r.first = at
		}
		s.r.last = at
		s.r.chunks++
		break
	}
}

// measure sends one request through the handler and measures its reply. It
// returns the error of ctx when ctx ended, and a *runFailure when the
// request failed.
func measure(ctx context.Context, h http.Handler, clock Clock, body []byte) (apitypes.BenchSample, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatPath, bytes.NewReader(body))
	if err != nil {
		return apitypes.BenchSample{}, fmt.Errorf("build a bench request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	rd := newStreamReader(clock)
	start := clock.Now()
	broke := serve(h, rd, req)
	if err := ctx.Err(); err != nil {
		return apitypes.BenchSample{}, err
	}
	if broke {
		return apitypes.BenchSample{}, requestFailed("The reply of the model broke off.")
	}
	return sampleOf(start, rd.r)
}

// serve runs the handler and reports whether it panicked. The reverse
// proxy and the fake engine panic with http.ErrAbortHandler when a reply
// breaks off; an http.Server would recover that, and here nothing else
// does.
func serve(h http.Handler, w http.ResponseWriter, r *http.Request) (broke bool) {
	defer func() {
		if recover() != nil {
			broke = true
		}
	}()
	h.ServeHTTP(w, r)
	return false
}

// sampleOf turns a reading into a sample. The decode time runs from the
// first token to the last, so it covers one token fewer than the reply
// holds (field note FN-76).
func sampleOf(start time.Time, r reading) (apitypes.BenchSample, error) {
	if r.status != http.StatusOK {
		return apitypes.BenchSample{}, requestFailed(errorText(r))
	}
	if r.first.IsZero() {
		return apitypes.BenchSample{}, requestFailed("The model wrote no token.")
	}
	out := apitypes.BenchSample{TTFTSeconds: r.first.Sub(start).Seconds(), OutputTokens: r.chunks}
	if u := r.usage; u != nil {
		if u.CompletionTokens > 0 {
			out.OutputTokens = u.CompletionTokens
		}
		out.PromptTokens = u.PromptTokens
		if u.PromptTokensDetails != nil {
			out.CachedTokens = u.PromptTokensDetails.CachedTokens
		}
	}
	if span := r.last.Sub(r.first).Seconds(); out.OutputTokens >= 2 && span > 0 {
		v := float64(out.OutputTokens-1) / span
		out.DecodeTokensPerSecond = &v
	}
	if read := out.PromptTokens - out.CachedTokens; read > 0 && out.TTFTSeconds > 0 {
		v := float64(read) / out.TTFTSeconds
		out.PromptTokensPerSecond = &v
	}
	return out, nil
}

// errorText returns the failure message for an answer that is not 200. It
// holds the message of the error body, which the gateway or the engine
// wrote, and never reply text.
func errorText(r reading) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	text := fmt.Sprintf("The model answered with the status %d.", r.status)
	if json.Unmarshal(r.errBody, &body) == nil && body.Error.Message != "" {
		text += " " + shorten(body.Error.Message, 300)
	}
	return text
}

// shorten cuts a text to n characters.
func shorten(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// median returns the median of the values that are not nil, or nil when
// there is none. Of an even count it returns the mean of the two middle
// values.
func median(values []*float64) *float64 {
	var xs []float64
	for _, v := range values {
		if v != nil {
			xs = append(xs, *v)
		}
	}
	if len(xs) == 0 {
		return nil
	}
	slices.Sort(xs)
	m := xs[len(xs)/2]
	if len(xs)%2 == 0 {
		m = (xs[len(xs)/2-1] + xs[len(xs)/2]) / 2
	}
	return &m
}

// mediansOf returns the medians of the samples of one case.
func mediansOf(samples []apitypes.BenchSample) apitypes.BenchMedians {
	var ttft, decode, prompt []*float64
	for _, s := range samples {
		t := s.TTFTSeconds
		ttft = append(ttft, &t)
		decode = append(decode, s.DecodeTokensPerSecond)
		prompt = append(prompt, s.PromptTokensPerSecond)
	}
	return apitypes.BenchMedians{
		TTFTSeconds:           median(ttft),
		DecodeTokensPerSecond: median(decode),
		PromptTokensPerSecond: median(prompt),
	}
}
