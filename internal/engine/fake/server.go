package fake

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// Failure is a way in which the fake engine fails on purpose.
type Failure string

// The failures that the fake engine can inject.
const (
	// FailNone is a healthy engine.
	FailNone Failure = "none"
	// FailLoad makes the load fail. The engine reports the failure half way
	// through the load time, and its process ends with ExitFailed at the end
	// of the load time, after a log line that says "out of memory".
	FailLoad Failure = "load"
	// FailCrash makes the engine crash after it became ready. Its process
	// ends with ExitCrashed.
	FailCrash Failure = "crash"
	// FailRefuse makes the engine refuse its settings. Its process ends
	// with ExitRefused before it listens.
	FailRefuse Failure = "refuse"
	// FailSlow makes the load take ten times as long and the engine write
	// ten times as slowly.
	FailSlow Failure = "slow"
	// FailStop is a healthy engine whose stop the demo reports as failed. The
	// engine itself behaves as with FailNone.
	FailStop Failure = "stop"
	// FailLoadStop makes the load fail as FailLoad does, and the demo reports
	// the stop after it as failed.
	FailLoadStop Failure = "load-stop"
	// FailLoadRAM makes the load fail as FailLoad does, with the line that
	// Basalt prints when the free RAM runs out.
	FailLoadRAM Failure = "load-ram"
	// FailRequest makes every second request for text fail, the first one
	// included. The process stays. The engine behind it ends, and the next
	// request loads it again and is answered.
	FailRequest Failure = "request"
)

// Failures returns every value of Failure, with FailNone first.
func Failures() []Failure {
	return []Failure{FailNone, FailLoad, FailCrash, FailRefuse, FailSlow, FailStop, FailLoadStop, FailLoadRAM, FailRequest}
}

// The exit codes of the fake engine process.
const (
	// ExitOK means that the engine stopped as asked.
	ExitOK = 0
	// ExitFailed means that the load failed or that the engine could not
	// listen. The last log line says why.
	ExitFailed = 1
	// ExitUsage means that the command line could not be read.
	ExitUsage = 2
	// ExitRefused means that the engine refuses a setting. The same start
	// fails again.
	ExitRefused = 78
	// ExitExpired means that the maximum lifetime of the process was over.
	// The timeout command ends with the same code.
	ExitExpired = 124
	// ExitCrashed is the code of the injected crash. A shell reports an
	// abort with the same code.
	ExitCrashed = 134
)

// The defaults of the settings.
const (
	DefaultModel         = "mirepoix-9b"
	DefaultContextLength = 8192
	DefaultSpeed         = 40.0
	DefaultPromptSpeed   = 2000.0
	DefaultSlots         = 4
)

// slowFactor is how much slower FailSlow makes the load and the writing.
const slowFactor = 10

// loadFailureText is what the engine says when FailLoad fails the load. A
// real engine that runs out of memory says the same words.
const loadFailureText = "out of memory: the pretend model does not fit"

// ramFailureMark is the start of the line that Basalt prints when the free RAM
// runs out during a load.
const ramFailureMark = "RAM ran out loading"

// ramFailureText is what the engine says when FailLoadRAM fails the load. The
// numbers are invented.
const ramFailureText = ramFailureMark + " (412 MiB free); the resident copy is only 96 MiB, so something else is " +
	"holding the memory (other programs, or file pages read while loading)"

// maxBodyBytes limits the body of a request. An image as a data URL is
// large, so the limit is generous.
const maxBodyBytes = 32 << 20

// ErrRefused is the error of NewServer for a configuration with FailRefuse.
var ErrRefused = errors.New("the fake engine refuses its settings, as it was told to")

// Config is the configuration of a fake engine.
type Config struct {
	// Model is the served name: the "model" value of the replies.
	Model string
	// ContextLength is the context length in tokens. 0 means
	// DefaultContextLength.
	ContextLength int
	// Vision makes the engine accept images.
	Vision bool
	// Thinking makes the engine think before a chat reply, and take the
	// effort that turns it off. The route that renders a prompt then shows
	// the difference too.
	Thinking bool
	// PromptProgress makes the engine report how much of the prompt it has
	// read, in a stream that asks for it. Without it the engine sends no
	// report, as before the field existed.
	PromptProgress bool
	// OpenFirst makes a stream open before the engine reads the prompt: a
	// chat stream sends its chunk with the role, and a stream of the Messages
	// API sends message_start. Without it, both come after the prompt, unless
	// the stream reports the prompt.
	OpenFirst bool
	// ToolCalls makes a chat stream that offers tools send its text as the
	// arguments of a tool call, as a model answers a request that calls for a
	// tool. The reasoning is sent as before. Without it the engine sends no
	// tool call.
	ToolCalls bool
	// Key is the key that a request must carry, on every route but /health.
	// The engine does not run with no key and with a masked key.
	Key engine.Secret
	// LoadTime is how long the pretend load takes.
	LoadTime time.Duration
	// Speed is the number of tokens that the engine writes each second. 0
	// means DefaultSpeed.
	Speed float64
	// PromptSpeed is the number of prompt tokens that the engine reads each
	// second. 0 means DefaultPromptSpeed.
	PromptSpeed float64
	// Slots is the number of requests that the engine works on at once. The
	// others wait. 0 means DefaultSlots.
	Slots int
	// Fail is the failure to inject. Empty means FailNone.
	Fail Failure
	// CrashAfter is the time between ready and the crash, with FailCrash.
	CrashAfter time.Duration
	// Clock is the time source. Nil means the real time.
	Clock Clock
	// Logger gets a line for each request, with counts and never with text.
	// Nil means no log.
	Logger *slog.Logger
	// Print gets a line of the log as the engine writes it. Nil means no line.
	Print func(line string)
}

// Stats are the counters of a fake engine. The totals count from its start.
type Stats struct {
	// Running and Waiting are the requests in work and in the queue now.
	Running, Waiting int
	// Requests is the number of requests that wrote at least one token.
	Requests int64
	// Cancelled is the number of requests that ended before their reply was
	// complete, because the client went away or the engine stopped.
	Cancelled int64
	// PromptTokens includes CachedPromptTokens.
	PromptTokens, CachedPromptTokens, GeneratedTokens int64
	// PromptSeconds and DecodeSeconds are the engine's own timers. The
	// decode timer runs from the first token of a request to its last. The
	// timers count the time that the set speeds give, not measured time, so
	// a speed that is computed from them is exactly the set speed.
	PromptSeconds, DecodeSeconds float64
	// ContextUsed is the number of tokens in the context after the last
	// request.
	ContextUsed int
}

// Server is the HTTP server of a fake engine. It is an http.Handler. It has
// no goroutine of its own: its state follows from its clock.
type Server struct {
	cfg   Config
	start time.Time
	load  time.Duration
	speed float64
	slots chan struct{}
	// maxBody limits the body of a request, in bytes.
	maxBody int64
	// loadError is what the engine says when its load fails.
	loadError string

	// done ends when the server is closed. Every running request ends then.
	done   context.Context
	cancel context.CancelFunc

	mu         sync.Mutex
	stats      Stats
	lastPrompt []uint64
	ids        int64
	// asked counts the requests for text so far, with FailRequest.
	asked int64
	// broken says that the engine ended in a request and has not started
	// again. back is the end of the load that the next request starts.
	broken bool
	back   time.Time
}

// NewServer returns a fake engine that starts its pretend load now.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Model == "" {
		return nil, errors.New("the fake engine needs a model name")
	}
	// A masked secret reveals nothing. An engine with it as its key would
	// take a request that carries an empty key.
	switch {
	case cfg.Key.IsMasked():
		return nil, errors.New("the key of the fake engine is masked: a masked secret holds no key")
	case cfg.Key.IsZero():
		return nil, errors.New("the fake engine needs a key")
	}
	if cfg.ContextLength == 0 {
		cfg.ContextLength = DefaultContextLength
	}
	if cfg.ContextLength < 16 {
		return nil, errors.New("the context length must be at least 16 tokens")
	}
	if cfg.LoadTime < 0 || cfg.CrashAfter < 0 {
		return nil, errors.New("a time must not be negative")
	}
	var err error
	if cfg.Speed, err = positive(cfg.Speed, DefaultSpeed, "the speed"); err != nil {
		return nil, err
	}
	if cfg.PromptSpeed, err = positive(cfg.PromptSpeed, DefaultPromptSpeed, "the prompt speed"); err != nil {
		return nil, err
	}
	if cfg.Slots == 0 {
		cfg.Slots = DefaultSlots
	}
	if cfg.Slots < 0 {
		return nil, errors.New("the number of slots must be more than 0")
	}
	loadError := loadFailureText
	switch cfg.Fail {
	case "":
		cfg.Fail = FailNone
	case FailStop:
		cfg.Fail = FailNone
	case FailLoadStop:
		cfg.Fail = FailLoad
	case FailLoadRAM:
		cfg.Fail, loadError = FailLoad, ramFailureText
	case FailNone, FailLoad, FailCrash, FailSlow, FailRequest:
	case FailRefuse:
		return nil, ErrRefused
	default:
		return nil, fmt.Errorf("%q is not a failure that the fake engine knows", cfg.Fail)
	}
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Print == nil {
		cfg.Print = func(string) {}
	}

	s := &Server{
		cfg:       cfg,
		start:     cfg.Clock.Now(),
		load:      cfg.LoadTime,
		speed:     cfg.Speed,
		slots:     make(chan struct{}, cfg.Slots),
		maxBody:   maxBodyBytes,
		loadError: loadError,
	}
	if cfg.Fail == FailSlow {
		s.load *= slowFactor
		s.speed /= slowFactor
	}
	// The server lives until Close. No caller's context covers that time.
	s.done, s.cancel = context.WithCancel(context.Background())
	return s, nil
}

// positive returns v, or the fallback when v is 0. It refuses a number that
// is not above 0.
func positive(v, fallback float64, what string) (float64, error) {
	if v == 0 {
		return fallback, nil
	}
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%s must be more than 0", what)
	}
	return v, nil
}

// Close stops every running request for text, and refuses the ones that
// come later. It does not close a listener: the caller owns that.
func (s *Server) Close() { s.cancel() }

// Stats returns the counters.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Exit returns when the process of this engine must end by itself, and with
// which code. The third result is false for an engine that runs until it is
// stopped.
func (s *Server) Exit() (at time.Time, code int, ok bool) {
	switch s.cfg.Fail {
	case FailLoad:
		return s.start.Add(s.load), ExitFailed, true
	case FailCrash:
		return s.start.Add(s.load + s.cfg.CrashAfter), ExitCrashed, true
	default:
		return time.Time{}, 0, false
	}
}

// exited reports whether the process of this engine has ended by itself.
func (s *Server) exited(now time.Time) bool {
	at, _, ok := s.Exit()
	return ok && !now.Before(at)
}

// phase is how far the pretend load is.
type phase int

const (
	phaseStarting phase = iota
	phaseLoading
	phaseReady
	phaseFailed
	// phaseStopped is an engine that ended in a request. The next request
	// starts it again.
	phaseStopped
)

// phaseAt returns the phase at a time, and the progress of the load from 0
// to 1 while it runs. The first tenth of the load time is the start of the
// process, when a real engine reports no progress yet.
func (s *Server) phaseAt(now time.Time) (phase, float64) {
	elapsed := now.Sub(s.start)
	warm := s.load / 10
	switch {
	case s.cfg.Fail == FailLoad && elapsed >= s.load/2:
		return phaseFailed, 0
	case elapsed < warm:
		return phaseStarting, 0
	case elapsed < s.load:
		return phaseLoading, float64(elapsed-warm) / float64(s.load-warm)
	default:
		return s.readyPhaseAt(now)
	}
}

// readyPhaseAt returns the phase of an engine whose first load is done. With
// FailRequest, a failure inside a request stops the engine, and the next
// request loads it again.
func (s *Server) readyPhaseAt(now time.Time) (phase, float64) {
	if s.cfg.Fail != FailRequest {
		return phaseReady, 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.broken:
		return phaseStopped, 0
	case now.Before(s.back):
		progress := 0.0
		if s.load > 0 {
			progress = 1 - float64(s.back.Sub(now))/float64(s.load)
		}
		return phaseLoading, progress
	}
	return phaseReady, 1
}

// revives reports whether a request for text can start the engine now: the
// engine is stopped, or it loads again.
func (s *Server) revives(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken || now.Before(s.back)
}

// isGeneration reports whether a route writes a reply that the engine
// generates.
func isGeneration(path string) bool {
	switch path {
	case engine.APIOpenAIChat.Path(), engine.APIOpenAICompletions.Path(), engine.APIAnthropicMessages.Path():
		return true
	}
	return false
}

// The routes of the fake engine besides the APIs of the data plane.
const (
	pathHealth   = "/health"
	pathModels   = "/v1/models"
	pathMetrics  = "/metrics"
	pathTemplate = "/apply-template"
)

// ServeHTTP answers one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Clock.Now()
	if s.exited(now) {
		// A process that has ended answers nothing. The connection breaks,
		// as it does when a real engine dies.
		panic(http.ErrAbortHandler)
	}
	ph, progress := s.phaseAt(now)
	if r.URL.Path == pathHealth {
		s.serveHealth(w, r, ph, progress)
		return
	}

	style := styleOf(r.URL.Path)
	if !s.authorised(r) {
		s.refuse(w, style, unauthorised())
		return
	}
	method, handler := s.route(r.URL.Path)
	switch {
	case handler == nil:
		s.refuse(w, style, notFound())
	case r.Method != method:
		w.Header().Set("Allow", method)
		s.refuse(w, style, wrongMethod(method))
	case ph == phaseFailed:
		s.refuse(w, style, loadFailed())
	case ph != phaseReady && (!s.revives(now) || !isGeneration(r.URL.Path)):
		s.refuse(w, style, notReady())
	default:
		handler(w, r)
	}
}

func (s *Server) route(path string) (method string, handler http.HandlerFunc) {
	switch path {
	case pathModels:
		return http.MethodGet, s.serveModels
	case pathMetrics:
		return http.MethodGet, s.serveMetrics
	case pathTemplate:
		return http.MethodPost, s.serveTemplate
	case engine.APIOpenAIChat.Path():
		return http.MethodPost, s.serveChat
	case engine.APIOpenAICompletions.Path():
		return http.MethodPost, s.serveCompletions
	case engine.APIAnthropicMessages.Path():
		return http.MethodPost, s.serveMessages
	case engine.APIAnthropicCountTokens.Path():
		return http.MethodPost, s.serveCountTokens
	default:
		return "", nil
	}
}

// authorised reports whether a request carries the key. A request may carry
// it as a bearer token or in the x-api-key header. A credential that is
// present and wrong refuses the request, even beside a right one.
func (s *Server) authorised(r *http.Request) bool {
	key := []byte(s.cfg.Key.Reveal())
	right := 0
	if header := r.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(token), key) != 1 {
			return false
		}
		right++
	}
	if header := r.Header.Get("X-Api-Key"); header != "" {
		if subtle.ConstantTimeCompare([]byte(header), key) != 1 {
			return false
		}
		right++
	}
	return right > 0
}

// The values of "status" in the health reply.
const (
	healthStarting = "starting"
	healthLoading  = "loading"
	healthOK       = "ok"
	healthFailed   = "failed"
	// healthStopped is an engine that ended in a request and starts again
	// with the next one.
	healthStopped = "stopped"
)

// healthReply is the body of the health route. The adapter reads it.
type healthReply struct {
	Status string `json:"status"`
	// Progress is the part of the load that is done. The engine reports
	// none while its process starts.
	Progress      *float64 `json:"progress,omitempty"`
	Model         string   `json:"model,omitempty"`
	ContextLength int      `json:"context_length,omitempty"`
	Error         string   `json:"error,omitempty"`
}

func (s *Server) serveHealth(w http.ResponseWriter, r *http.Request, ph phase, progress float64) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		s.refuse(w, styleOpenAI, wrongMethod(http.MethodGet))
		return
	}
	switch ph {
	case phaseStarting:
		writeJSON(w, http.StatusServiceUnavailable, healthReply{Status: healthStarting})
	case phaseLoading:
		writeJSON(w, http.StatusServiceUnavailable, healthReply{Status: healthLoading, Progress: &progress})
	case phaseFailed:
		writeJSON(w, http.StatusInternalServerError, healthReply{Status: healthFailed, Error: s.loadError})
	case phaseStopped:
		writeJSON(w, http.StatusOK, healthReply{Status: healthStopped})
	default:
		writeJSON(w, http.StatusOK, healthReply{
			Status: healthOK, Progress: &progress, Model: s.cfg.Model, ContextLength: s.cfg.ContextLength,
		})
	}
}

func (s *Server) serveModels(w http.ResponseWriter, _ *http.Request) {
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	writeJSON(w, http.StatusOK, struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}{"list", []model{{ID: s.cfg.Model, Object: "model", Created: s.start.Unix(), OwnedBy: "spork"}}})
}

// The names of the metrics. The adapter reads them.
const (
	metricRunning         = "fake:requests_running"
	metricWaiting         = "fake:requests_waiting"
	metricRequests        = "fake:requests_total"
	metricCancelled       = "fake:requests_cancelled_total"
	metricPromptTokens    = "fake:prompt_tokens_total"
	metricCachedTokens    = "fake:cached_prompt_tokens_total"
	metricGeneratedTokens = "fake:generated_tokens_total"
	metricPromptSeconds   = "fake:prompt_seconds_total"
	metricDecodeSeconds   = "fake:decode_seconds_total"
	metricKVCacheUse      = "fake:kv_cache_usage_ratio"
)

func (s *Server) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.Stats()
	label := `{model="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s.cfg.Model) + `"}`
	var b strings.Builder
	sample := func(name, kind, help string, value float64) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s%s %s\n",
			name, help, name, kind, name, label, strconv.FormatFloat(value, 'g', -1, 64))
	}
	sample(metricRunning, "gauge", "Requests in work.", float64(st.Running))
	sample(metricWaiting, "gauge", "Requests that wait for a slot.", float64(st.Waiting))
	sample(metricRequests, "counter", "Requests that wrote at least one token.", float64(st.Requests))
	sample(metricCancelled, "counter", "Requests that ended before their reply was complete.", float64(st.Cancelled))
	sample(metricPromptTokens, "counter", "Prompt tokens, the cached ones included.", float64(st.PromptTokens))
	sample(metricCachedTokens, "counter", "Prompt tokens that came from the cache.", float64(st.CachedPromptTokens))
	sample(metricGeneratedTokens, "counter", "Tokens written.", float64(st.GeneratedTokens))
	sample(metricPromptSeconds, "counter", "Time spent on prompts.", st.PromptSeconds)
	sample(metricDecodeSeconds, "counter", "Time from the first token of a request to its last.", st.DecodeSeconds)
	sample(metricKVCacheUse, "gauge", "The used part of the context.", float64(st.ContextUsed)/float64(s.cfg.ContextLength))
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// apiStyle is the form of the replies of a route.
type apiStyle int

const (
	styleOpenAI apiStyle = iota
	styleAnthropic
)

func styleOf(path string) apiStyle {
	if strings.HasPrefix(path, engine.APIAnthropicMessages.Path()) {
		return styleAnthropic
	}
	return styleOpenAI
}

// problem is one refusal of a request, with its name in each API style.
type problem struct {
	status    int
	openAI    string // the "type" of the OpenAI error
	code      string // the "code" of the OpenAI error, or empty
	anthropic string // the "type" of the Anthropic error
	message   string
}

func badRequest(message string) problem {
	return problem{http.StatusBadRequest, "invalid_request_error", "", "invalid_request_error", message}
}

func unauthorised() problem {
	return problem{http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", "authentication_error",
		"the request does not carry the key of this engine"}
}

func notFound() problem {
	return problem{http.StatusNotFound, "invalid_request_error", "not_found", "not_found_error",
		"the fake engine has no such route"}
}

func wrongMethod(method string) problem {
	return problem{http.StatusMethodNotAllowed, "invalid_request_error", "", "invalid_request_error",
		"this route takes " + method + " only"}
}

func notReady() problem {
	return problem{http.StatusServiceUnavailable, "unavailable_error", "", "api_error", "the model is still loading"}
}

func loadFailed() problem {
	return problem{http.StatusServiceUnavailable, "unavailable_error", "", "api_error", "the model could not be loaded"}
}

func stopping() problem {
	return problem{http.StatusServiceUnavailable, "unavailable_error", "", "api_error", "the engine is stopping"}
}

func tooLarge() problem {
	return problem{http.StatusRequestEntityTooLarge, "invalid_request_error", "", "request_too_large",
		"the request body is too large"}
}

func tooLong(tokens, limit int) problem {
	return problem{http.StatusBadRequest, "invalid_request_error", "context_length_exceeded", "invalid_request_error",
		fmt.Sprintf("the prompt has %d tokens and the context of this model holds %d", tokens, limit)}
}

// refuse writes a refusal in the style of the route.
func (s *Server) refuse(w http.ResponseWriter, style apiStyle, p problem) {
	if style == styleAnthropic {
		type detail struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		writeJSON(w, p.status, struct {
			Type      string `json:"type"`
			Error     detail `json:"error"`
			RequestID string `json:"request_id"`
		}{"error", detail{p.anthropic, p.message}, s.newID("req_fake_")})
		return
	}
	type detail struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    *string `json:"code"`
	}
	body := struct {
		Error detail `json:"error"`
	}{detail{Message: p.message, Type: p.openAI}}
	if p.code != "" {
		body.Error.Code = &p.code
	}
	writeJSON(w, p.status, body)
}

// decode reads the JSON body of a request into v. It writes the refusal and
// returns false when the body cannot be read. The refusal never repeats a
// part of the body.
//
// It reads the body to its end. Only then does the HTTP server watch the
// connection, and end the context of the request when the client goes away.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxBody))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			s.refuse(w, styleOf(r.URL.Path), tooLarge())
		} else {
			// The body broke off, or the client went away.
			s.refuse(w, styleOf(r.URL.Path), badRequest("the request body cannot be read"))
		}
		return false
	}
	if err := json.Unmarshal(data, v); err != nil {
		s.refuse(w, styleOf(r.URL.Path), badRequest("the request body is not the JSON that this route takes"))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		// Every reply is built from the types of this package, so this
		// cannot happen with a correct program.
		http.Error(w, "the fake engine cannot write its reply", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// newID returns the next ID with a prefix. The IDs count up, so a test
// knows them.
func (s *Server) newID(prefix string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids++
	return fmt.Sprintf("%s%06d", prefix, s.ids)
}
