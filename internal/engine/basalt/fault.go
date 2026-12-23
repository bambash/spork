package basalt

import (
	"context"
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
)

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
		for _, start := range requestErrors() {
			if strings.HasPrefix(text, start) {
				return engine.FaultSign{}
			}
		}
		return engine.FaultSign{Kind: engine.FaultSuspected, Reason: engine.PlainReason(text)}
	}
	text, ok := strings.CutPrefix(line, faultWarning)
	if !ok {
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

// Health asks Basalt for its state with GET /health and no key. An engine that
// gives no answer is an error that wraps engine.ErrNoAnswer.
func (a *Adapter) Health(ctx context.Context, ep engine.Endpoint) (engine.State, error) {
	h, err := a.readHealth(ctx, ep)
	if err != nil {
		return "", err
	}
	return h.state(), nil
}
