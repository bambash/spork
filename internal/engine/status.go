package engine

import (
	"math"
	"net"
	"strconv"
	"strings"
)

// Endpoint is where a running engine listens, and the key it wants.
type Endpoint struct {
	// BaseURL is the scheme, the host and the port, with no path.
	BaseURL string `json:"base_url"`
	// Key is the engine's own key. The gateway adds it to every request in
	// place of the client's credentials.
	Key Secret `json:"-"`
}

// NewEndpoint returns the endpoint of an engine that listens on a host and a
// port over plain HTTP. Engines listen on loopback only, so there is no TLS.
func NewEndpoint(host string, port int, key Secret) Endpoint {
	return Endpoint{BaseURL: "http://" + net.JoinHostPort(host, strconv.Itoa(port)), Key: key}
}

// URL returns the address of a path on the engine. The path starts with a
// slash and may hold a query.
func (e Endpoint) URL(path string) string {
	return strings.TrimRight(e.BaseURL, "/") + path
}

// State is how far an engine is with its load.
type State string

// The states of a load.
const (
	// StateStarting means that the process runs and the load has not begun,
	// or that the engine does not answer yet.
	StateStarting State = "starting"
	// StateLoading means that the engine reads the model.
	StateLoading State = "loading"
	// StateReady means that the engine serves requests.
	StateReady State = "ready"
	// StateFailed means that the engine says the load failed. The process
	// may still run.
	StateFailed State = "failed"
)

// Readiness is one answer to "is it ready?".
type Readiness struct {
	State State `json:"state"`
	// Progress is the part of the load that is done, from 0 to 1. It is
	// unknown when the engine does not report it.
	Progress Opt[float64] `json:"progress,omitzero"`
	// Detail is a short text from the engine: the step of the load, or the
	// reason of a failure. It never holds a prompt or a reply.
	Detail string `json:"detail,omitempty"`
	// ContextLength is the context length the engine really uses, in
	// tokens, or 0 while it is not known. It can differ from the model's.
	ContextLength int `json:"context_length,omitempty"`
	// ThinkingOff is true when the loaded model thinks by default and a chat
	// request with the effort "none" turns that off. It is false while it is
	// not known.
	ThinkingOff bool `json:"thinking_off,omitempty"`
}

// Metrics is one snapshot of the counters of a running engine, in one schema
// for all engines. A number the engine does not report is unknown, never 0.
// The totals count from the start of the engine process.
type Metrics struct {
	// RequestsRunning and RequestsWaiting are the requests in work and in
	// the queue now.
	RequestsRunning Opt[int64] `json:"requests_running,omitzero"`
	RequestsWaiting Opt[int64] `json:"requests_waiting,omitzero"`
	// RequestsTotal is the number of finished requests that produced
	// tokens.
	RequestsTotal Opt[int64] `json:"requests_total,omitzero"`
	// PromptTokens is the total of prompt tokens, the cached ones included.
	PromptTokens Opt[int64] `json:"prompt_tokens,omitzero"`
	// CachedPromptTokens is the part of PromptTokens that the engine took
	// from its cache and did not compute again.
	CachedPromptTokens Opt[int64] `json:"cached_prompt_tokens,omitzero"`
	// GeneratedTokens is the total of tokens the engine produced.
	GeneratedTokens Opt[int64] `json:"generated_tokens,omitzero"`
	// PromptSeconds and DecodeSeconds are the engine's own timers for
	// prompt processing and for decoding, as totals.
	PromptSeconds Opt[float64] `json:"prompt_seconds,omitzero"`
	DecodeSeconds Opt[float64] `json:"decode_seconds,omitzero"`
	// PromptSpeed and DecodeSpeed are tokens per second by the engine's own
	// timers, over the requests finished so far. Use SpeedsSince for the
	// speed of the latest work.
	PromptSpeed Opt[float64] `json:"prompt_speed,omitzero"`
	DecodeSpeed Opt[float64] `json:"decode_speed,omitzero"`
	// KVCacheUse is the used part of the context cache, from 0 to 1.
	KVCacheUse Opt[float64] `json:"kv_cache_use,omitzero"`
	// SkippedLines is the number of lines of the engine's reply that the
	// adapter could not read and left out. Their numbers are unknown. It is
	// 0 when the adapter read the whole reply.
	SkippedLines int `json:"skipped_lines,omitempty"`
}

// TokensPerSecond returns a speed from a token count and the engine's own
// timer. It is unknown when the timer has not run.
//
// A decode timer runs from the first token of a request to its last, so it
// covers one token fewer per request (field note FN-76). Pass the number of
// requests that the tokens came from to correct for that. Pass 0 for a
// timer that covers every token, as a prompt timer does.
func TokensPerSecond(tokens, requests int64, seconds float64) Opt[float64] {
	n := tokens - requests
	if n <= 0 || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return Opt[float64]{}
	}
	return Known(float64(n) / seconds)
}

// SpeedsSince returns the prompt speed and the decode speed of the work that
// finished between two snapshots of one engine process, prev first. The
// speed is tokens over the engine's own timers, never over wall time, which
// gives false spikes (field note FN-75). Prompt speed counts computed
// tokens only, not cached ones.
//
// A speed is unknown when nothing finished between the snapshots, when the
// engine does not report a total it needs, or when a total went back
// because the engine started again. Keep showing the last known speed then.
func (m Metrics) SpeedsSince(prev Metrics) (prompt, decode Opt[float64]) {
	promptTokens, ok1 := delta(prev.PromptTokens, m.PromptTokens)
	promptSeconds, ok2 := delta(prev.PromptSeconds, m.PromptSeconds)
	if ok1 && ok2 {
		// An engine that reports no cached count has computed every token.
		cached, _ := delta(prev.CachedPromptTokens, m.CachedPromptTokens)
		prompt = TokensPerSecond(promptTokens-cached, 0, promptSeconds)
	}
	generated, ok1 := delta(prev.GeneratedTokens, m.GeneratedTokens)
	decodeSeconds, ok2 := delta(prev.DecodeSeconds, m.DecodeSeconds)
	if ok1 && ok2 {
		// Without a request count the speed reads a little low.
		requests, _ := delta(prev.RequestsTotal, m.RequestsTotal)
		decode = TokensPerSecond(generated, requests, decodeSeconds)
	}
	return prompt, decode
}

// delta returns cur minus prev when both are known and the total did not go
// back.
func delta[T int64 | float64](prev, cur Opt[T]) (T, bool) {
	p, ok1 := prev.Get()
	c, ok2 := cur.Get()
	if !ok1 || !ok2 || c < p {
		return 0, false
	}
	return c - p, true
}

// ExitClass is why an engine process ended.
type ExitClass string

// The classes of an exit.
const (
	// ExitClean means that the engine stopped as asked.
	ExitClean ExitClass = "clean"
	// ExitRefusedSetting means that the engine refused a setting. The same
	// start fails again, so it is never retried.
	ExitRefusedSetting ExitClass = "refused_setting"
	// ExitOutOfMemory means that an allocation failed: GPU memory, RAM,
	// locked RAM or the commit limit.
	ExitOutOfMemory ExitClass = "out_of_memory"
	// ExitMissingLibrary means that the program could not load a library.
	ExitMissingLibrary ExitClass = "missing_library"
	// ExitPortInUse means that another process holds the port.
	ExitPortInUse ExitClass = "port_in_use"
	// ExitCrash means that the process died: an exception, an abort, a
	// signal.
	ExitCrash ExitClass = "crash"
	// ExitUnknown means that the process failed and nothing says why.
	ExitUnknown ExitClass = "unknown"
)

// Exit codes that Windows gives a process it ended itself.
const (
	statusControlCExit     = 0xC000013A // ended by a console break
	statusDLLNotFound      = 0xC0000135
	statusEntryNotFound    = 0xC0000139
	statusInvalidImage     = 0xC000007B // a library built for another processor
	statusErrorSeverityMin = 0xC0000000
)

// ClassifyExit applies the rules that hold for every engine. An adapter
// handles the codes and the log lines of its own engine first, then calls
// this for the rest.
//
// A cause that the log names wins over the exit code, because a process that
// ran out of memory often dies with a plain crash code. When the log names
// more than one cause, the last one wins.
func ClassifyExit(code int, logTail string) ExitClass {
	// Windows reports the exit code as an unsigned 32-bit status. A negative
	// code wraps to a large status, which is a crash as well.
	status := uint32(code)
	if code == 0 || status == statusControlCExit {
		return ExitClean
	}
	if class, ok := classifyLog(logTail); ok {
		return class
	}
	switch status {
	case statusDLLNotFound, statusEntryNotFound, statusInvalidImage:
		return ExitMissingLibrary
	}
	// A process that a signal ended reports a negative code, or 128 plus
	// the signal when a shell reports it.
	if code < 0 || status >= statusErrorSeverityMin || (code > 128 && code < 160) {
		return ExitCrash
	}
	return ExitUnknown
}

func classifyLog(logTail string) (ExitClass, bool) {
	text := strings.ToLower(logTail)
	causes := []struct {
		class    ExitClass
		patterns []string
	}{
		{ExitOutOfMemory, []string{
			"out of memory", "out_of_memory", "outofmemory", "bad_alloc",
			"failed to allocate", "cannot allocate memory", "not enough memory",
			"insufficient memory", "paging file is too small",
		}},
		{ExitPortInUse, []string{
			"address already in use", "only one usage of each socket address",
			"eaddrinuse", "port is already in use",
		}},
		{ExitMissingLibrary, []string{
			"cannot open shared object file", "error while loading shared libraries",
			"dll load failed", "the specified module could not be found",
			".dll was not found", "library not loaded",
		}},
	}
	best, at := ExitUnknown, -1
	for _, cause := range causes {
		for _, p := range cause.patterns {
			if i := strings.LastIndex(text, p); i > at {
				best, at = cause.class, i
			}
		}
	}
	return best, at >= 0
}
