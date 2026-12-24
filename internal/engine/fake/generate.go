package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// usage is the token count of one request.
type usage struct {
	// prompt includes cached.
	prompt, cached, generated int
}

// replyWriter turns the steps of one generation into the reply of one API,
// as a stream or as one body.
type replyWriter interface {
	// begin is called when the prompt is read, before the first token. With
	// Config.OpenFirst it is also called before the prompt is read. A second
	// call does nothing.
	begin(u usage) error
	// token is called for each token.
	token(text string) error
	// thinking is called for each token of the thinking, before the text.
	thinking(text string) error
	// end is called after the last token.
	end(truncated bool, u usage) error
}

// step is one token of a reply: a token of the text, or of the thinking.
type step struct {
	text     string
	thinking bool
}

// replySteps returns the tokens of the reply to a prompt, in the order that
// they are written: the thinking first, when the prompt asks for it, then the
// text. The limit counts both. The second result is true when the limit cut
// the reply.
func replySteps(p prompt, limit int) ([]step, bool) {
	var steps []step
	if p.think {
		for _, text := range ThinkingTokens() {
			steps = append(steps, step{text: text, thinking: true})
		}
	}
	for _, text := range NewReply(p.seed, 0).Tokens {
		steps = append(steps, step{text: text})
	}
	if limit > 0 && len(steps) > limit {
		return steps[:limit], true
	}
	return steps, false
}

// generate runs one request for text: it waits for a slot, reads the prompt
// at the prompt speed, and writes the reply token by token at the set speed.
// It stops when the client goes away and when the server closes. A reply
// that is not a stream is written whole at the end, after the same time.
func (s *Server) generate(w http.ResponseWriter, r *http.Request, route string, p prompt, limit int, stream bool, out replyWriter) {
	style := styleOf(r.URL.Path)
	tokens := len(p.tokens)
	if p.images > 0 && !s.cfg.Vision {
		s.refuse(w, style, badRequest("this model does not take images"))
		return
	}
	if tokens >= s.cfg.ContextLength {
		s.refuse(w, style, tooLong(tokens, s.cfg.ContextLength))
		return
	}
	if room := s.cfg.ContextLength - tokens; limit <= 0 || limit > room {
		limit = room
	}
	if s.done.Err() != nil {
		s.refuse(w, style, stopping())
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(s.done, cancel)()

	if !s.acquire(ctx) {
		s.abandon(w, r)
		return
	}
	defer s.release()
	if s.cfg.Fail == FailRequest {
		if err := s.revive(ctx); err != nil {
			s.abandon(w, r)
			return
		}
	}

	u := usage{prompt: tokens, cached: s.cachedPrefix(p.tokens)}
	promptSeconds := s.promptTime(u)
	started, err := s.readPrompt(ctx, u, stream, out)
	if err != nil {
		s.count(func(st *Stats) { st.Cancelled++ })
		// A stream that has begun cannot take a refusal: it just ends.
		if !started {
			s.abandon(w, r)
		}
		return
	}
	s.rememberPrompt(p.tokens)
	if s.cfg.Fail == FailRequest && s.fails() {
		s.failRequest(w, style, stream, started)
		return
	}

	steps, truncated := replySteps(p, limit)
	err = out.begin(u)
	decodeStart := s.cfg.Clock.Now()
	for i, st := range steps {
		if err != nil {
			break
		}
		// Each token has its own due time, counted from the first one. A
		// late token does not make the next one late, so the speed holds.
		if i > 0 {
			due := decodeStart.Add(seconds(float64(i) / s.speed))
			if err = s.cfg.Clock.Sleep(ctx, due.Sub(s.cfg.Clock.Now())); err != nil {
				break
			}
		}
		if s.exited(s.cfg.Clock.Now()) {
			panic(http.ErrAbortHandler)
		}
		if st.thinking {
			err = out.thinking(st.text)
		} else {
			err = out.token(st.text)
		}
		if err == nil {
			u.generated++
		}
	}
	if err == nil {
		err = out.end(truncated, u)
	} else if !stream {
		// Nothing of a whole reply is written before its end.
		s.abandon(w, r)
	}

	s.count(func(st *Stats) {
		st.PromptTokens += int64(u.prompt)
		st.CachedPromptTokens += int64(u.cached)
		st.PromptSeconds += promptSeconds
		st.GeneratedTokens += int64(u.generated)
		st.ContextUsed = u.prompt + u.generated
		if u.generated > 0 {
			st.Requests++
			// The decode timer starts at the first token, so it covers one
			// token fewer than the request wrote.
			st.DecodeSeconds += float64(u.generated-1) / s.speed
		}
		if err != nil {
			st.Cancelled++
		}
	})
	s.cfg.Logger.LogAttrs(ctx, slog.LevelInfo, "request",
		slog.String("route", route),
		slog.Bool("stream", stream),
		slog.Int("prompt_tokens", u.prompt),
		slog.Int("cached_tokens", u.cached),
		slog.Int("generated_tokens", u.generated),
		slog.Bool("complete", err == nil),
	)
}

// promptStep is how many prompt tokens the fake engine reads between two reports.
const promptStep = 512

// promptReporter is a replyWriter that can report the read of the prompt.
type promptReporter interface {
	reportsPrompt() bool
	reading(u usage, read int, spent time.Duration) error
}

// promptTime is the time that the engine takes to read the prompt. The
// cached tokens take no time.
func (s *Server) promptTime(u usage) float64 {
	return float64(u.prompt-u.cached) / s.cfg.PromptSpeed
}

// readPrompt takes the time of the prompt, and reports it when the client
// asked for that. The reports come at the due time of each step, counted from
// the start, so the total time is the same with and without them. started
// says that a part of the reply was written. With Config.OpenFirst a stream
// opens before the read.
func (s *Server) readPrompt(ctx context.Context, u usage, stream bool, out replyWriter) (started bool, err error) {
	if stream && s.cfg.OpenFirst {
		started = true
		if err := out.begin(u); err != nil {
			return started, err
		}
	}
	rep, ok := out.(promptReporter)
	if !ok || !rep.reportsPrompt() {
		return started, s.cfg.Clock.Sleep(ctx, seconds(s.promptTime(u)))
	}
	start := s.cfg.Clock.Now()
	read := u.cached
	for {
		// The stream opens with the first report, so a failure after this
		// point cannot take a refusal.
		started = true
		if err := rep.reading(u, read, s.cfg.Clock.Now().Sub(start)); err != nil {
			return started, err
		}
		if read == u.prompt {
			return started, nil
		}
		read = min(read+promptStep, u.prompt)
		due := start.Add(seconds(float64(read-u.cached) / s.cfg.PromptSpeed))
		if err := s.cfg.Clock.Sleep(ctx, due.Sub(s.cfg.Clock.Now())); err != nil {
			return started, err
		}
	}
}

func seconds(s float64) time.Duration {
	return time.Duration(s * float64(time.Second))
}

// acquire waits for a free slot. It returns false when the request ended
// first.
func (s *Server) acquire(ctx context.Context) bool {
	s.count(func(st *Stats) { st.Waiting++ })
	select {
	case s.slots <- struct{}{}:
		s.count(func(st *Stats) { st.Waiting--; st.Running++ })
		return true
	case <-ctx.Done():
		s.count(func(st *Stats) { st.Waiting--; st.Cancelled++ })
		return false
	}
}

func (s *Server) release() {
	<-s.slots
	s.count(func(st *Stats) { st.Running-- })
}

// abandon ends a request that wrote nothing yet. A client that is still
// there learns that the engine is stopping.
func (s *Server) abandon(w http.ResponseWriter, r *http.Request) {
	if r.Context().Err() == nil {
		s.refuse(w, styleOf(r.URL.Path), stopping())
	}
}

func (s *Server) count(change func(st *Stats)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.stats)
}

// cachedPrefix returns the number of tokens at the start of a prompt that
// the prompt before had too. A real engine keeps those in its cache and
// does not read them again. At least one token is always read.
func (s *Server) cachedPrefix(tokens []uint64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for n < len(tokens) && n < len(s.lastPrompt) && tokens[n] == s.lastPrompt[n] {
		n++
	}
	if n == len(tokens) && n > 0 {
		n--
	}
	return n
}

func (s *Server) rememberPrompt(tokens []uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastPrompt = tokens
}

// eventStream writes server-sent events and sends each one at once.
type eventStream struct {
	w     http.ResponseWriter
	flush *http.ResponseController
}

func startEventStream(w http.ResponseWriter) *eventStream {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	return &eventStream{w: w, flush: http.NewResponseController(w)}
}

// send writes one event. An empty name writes data only, as the OpenAI API
// does.
func (e *eventStream) send(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("write an event: %w", err)
	}
	if name != "" {
		if _, err := fmt.Fprintf(e.w, "event: %s\n", name); err != nil {
			return fmt.Errorf("write an event: %w", err)
		}
	}
	return e.raw(string(data))
}

// raw writes one data line and sends it.
func (e *eventStream) raw(data string) error {
	if _, err := fmt.Fprintf(e.w, "data: %s\n\n", data); err != nil {
		return fmt.Errorf("write an event: %w", err)
	}
	if err := e.flush.Flush(); err != nil {
		return fmt.Errorf("send an event: %w", err)
	}
	return nil
}
