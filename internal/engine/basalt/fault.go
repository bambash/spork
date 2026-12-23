package basalt

import (
	"context"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

var _ engine.FaultReader = (*Adapter)(nil)

// The lines of the server log of Basalt that tell of a failure inside a
// request. The server writes them before the reply ends.
const (
	faultReported = "[server] error: engine reported "
	faultWarning  = "[server] warning: "
	faultOver     = "[server] engine running again"
	faultEnded    = " (the next request restarts it"
	faultRestart  = ", restarting it"
	faultAfter    = "after it reported: "
	// faultServe starts the error line of the serve process, which has no
	// [server] mark. It may come after a time stamp.
	faultServe = "basalt serve: error: "
	// faultEngineWarning starts a warning that the engine itself writes.
	faultEngineWarning = "the engine "
)

// stampPrefix is the time stamp that the serve process puts before its lines.
var stampPrefix = regexp.MustCompile(`^\d{2}-\d{2} \d{2}:\d{2}:\d{2} `)

// requestErrors start the errors that a request caused. They are no fault of
// the engine, and they can quote the request.
func requestErrors() []string {
	return []string{
		"prompt (", "bad request:", "sampling ", "logit_bias:", "grammar:", "ppl:",
		"a token id is outside the vocabulary", "this engine was started without --vision",
		"the prompt cannot end in an image",
	}
}

// ReadFault reads one line of the server log of Basalt. An error that the
// request caused is no sign of a fault. A warning with the mark of a restart
// is the sign that counts.
func (a *Adapter) ReadFault(line string) engine.FaultSign {
	if strings.TrimSpace(line) == faultOver {
		return engine.FaultSign{Kind: engine.FaultOver}
	}
	if text, ok := strings.CutPrefix(line, faultReported); ok {
		return suspected(text)
	}
	if text, ok := strings.CutPrefix(stampPrefix.ReplaceAllString(line, ""), faultServe); ok {
		return suspected(text)
	}
	text, ok := strings.CutPrefix(line, faultWarning)
	// Basalt writes some warnings with text of the request in them, such as
	// the names of the tools that a request asks for. Only a warning of the
	// engine itself starts with "the engine", so a request cannot choose
	// what the reader sees.
	if !ok || !strings.HasPrefix(text, faultEngineWarning) {
		return engine.FaultSign{}
	}
	// The mark comes after the text of the engine, so the last one counts.
	kind, at := engine.FaultEnded, strings.LastIndex(text, faultEnded)
	if at < 0 {
		kind, at = engine.FaultRestarting, strings.LastIndex(text, faultRestart)
	}
	if at < 0 {
		return engine.FaultSign{}
	}
	note := text[:at]
	if _, said, found := strings.Cut(note, faultAfter); found {
		note = said
	}
	return engine.FaultSign{Kind: kind, Reason: engine.PlainReason(note)}
}

// suspected reads the text of an error that the engine reported. The engine
// may still run after it, so the sign is only a suspicion.
func suspected(text string) engine.FaultSign {
	for _, start := range requestErrors() {
		if strings.HasPrefix(text, start) {
			return engine.FaultSign{}
		}
	}
	return engine.FaultSign{Kind: engine.FaultSuspected, Reason: engine.PlainReason(text)}
}

// Health asks Basalt for its state with GET /health and no key. An engine that
// gives no answer is an error that wraps engine.ErrNoAnswer.
func (a *Adapter) Health(ctx context.Context, ep engine.Endpoint) (engine.State, error) {
	h, err := a.readHealth(ctx, ep)
	if err != nil {
		return "", err
	}
	return h.state(), nil
}
