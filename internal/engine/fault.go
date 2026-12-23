package engine

import (
	"context"
	"strings"
)

// FaultKind is what a log line says about a failure inside a request.
type FaultKind int

const (
	// FaultNone means that the line says nothing about a failure.
	FaultNone FaultKind = iota
	// FaultSuspected means that the engine reported an error. It may still run.
	FaultSuspected
	// FaultEnded means that the engine ended inside a request. The next request starts it again.
	FaultEnded
	// FaultRestarting means that the engine had ended, and a request starts it again now.
	FaultRestarting
	// FaultOver means that the engine runs again.
	FaultOver
)

// FaultSign is the reading of one log line. Reason is the text of the engine,
// safe to store and to show, or empty.
type FaultSign struct {
	Kind   FaultKind
	Reason string
}

// FaultReader is an engine whose server outlives a failure of the engine
// inside a request. An adapter of an engine that ends with its process does
// not implement it: the fleet sees that end itself.
type FaultReader interface {
	// ReadFault reads one whole line of the engine log. The caller has masked
	// the key in it.
	ReadFault(line string) FaultSign
	// Health asks a running engine for its state and nothing else. It sends
	// no key. An engine that does not answer is an error, not a state.
	Health(ctx context.Context, ep Endpoint) (State, error)
}

// maxFaultReason is the longest text of an engine that is kept.
const maxFaultReason = 160

// PlainReason returns text when it is safe to show, and "" when it may hold a
// path, a name of a file, or a part of a request. A part of such a text can
// mislead, so nothing of it is kept.
func PlainReason(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > maxFaultReason {
		return ""
	}
	for _, r := range text {
		if r < ' ' || r > '~' || strings.ContainsRune("/\\\"'`", r) {
			return ""
		}
	}
	return text
}
