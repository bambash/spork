package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/bambash/spork/internal/engine"
)

// Limits on the replies that the adapter reads from a running engine.
const (
	maxHealthBytes  = 64 << 10
	maxMetricsBytes = 8 << 20
	maxDetailRunes  = 200
)

// health is the body of GET /health. A field that the server leaves out or
// sends as null stays nil.
type health struct {
	Status     string   `json:"status"`
	Service    string   `json:"service"`
	Loaded     *bool    `json:"loaded"`
	Loading    *bool    `json:"loading"`
	Percent    *float64 `json:"percent"`
	Progress   *float64 `json:"progress"`
	Message    string   `json:"message"`
	MaxContext *int     `json:"max_context"`
}

// Ready asks a running server how far its load is, with GET /health. The
// route needs no key, and Ready sends none: when another program holds the
// port, it must not get the key of the engine. The key goes only to the
// template check of a loaded model, and only after the body of the health
// answer says that the service is Basalt.
//
// The server answers 200 before the load starts, so the status code alone
// says nothing. Ready is "loaded" with "loading" off. With the health rule of
// the plan a loading server answers 503 with the same body, and Ready reads
// the body in both cases. A server that does not answer yet is starting.
// Something that answers and is not Basalt is an error: another program holds
// the port.
func (a *Adapter) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	keyed := ep
	h, err := a.readHealth(ctx, ep)
	switch {
	case errors.Is(err, engine.ErrNoAnswer):
		return engine.Readiness{State: engine.StateStarting}, nil
	case err != nil:
		return engine.Readiness{}, err
	}

	switch h.state() {
	case engine.StateReady:
		out := engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0)}
		if h.MaxContext != nil && *h.MaxContext > 0 {
			out.ContextLength = *h.MaxContext
		}
		// The check cannot change the state: it answers false on every failure.
		out.ThinkingOff = engine.TakesThinkingOff(ctx, a.http, keyed)
		return out, nil
	case engine.StateLoading:
		progress, err := h.progress()
		if err != nil {
			return engine.Readiness{}, err
		}
		return engine.Readiness{State: engine.StateLoading, Progress: progress, Detail: plainText(h.Message)}, nil
	default:
		// The server listens and the load has not begun: it registers its
		// models, or the checks of the engine flags run.
		return engine.Readiness{State: engine.StateStarting}, nil
	}
}

// readHealth asks for GET /health with no key and checks that Basalt answers.
// An engine that gives no answer is an error that wraps engine.ErrNoAnswer.
func (a *Adapter) readHealth(ctx context.Context, ep engine.Endpoint) (health, error) {
	ep.Key = engine.Secret{}
	_, body, err := engine.Get(ctx, a.http, ep, "/health", maxHealthBytes)
	if err != nil {
		return health{}, fmt.Errorf("ask Basalt for its health: %w", err)
	}
	var h health
	if err := json.Unmarshal(body, &h); err != nil {
		return health{}, engine.NewError(engine.CodeEngineReply, "",
			"the answer on the port of the engine is not the JSON of Basalt: another program may hold the port")
	}
	if h.Service != "basalt" {
		return health{}, engine.NewError(engine.CodeEngineReply, "",
			"the answer on the port of the engine is not from Basalt: another program holds the port")
	}
	return h, nil
}

// state is StateReady when the model is loaded and no load runs, StateLoading
// while a load runs, and StateStarting otherwise: the server has no model yet.
func (h health) state() engine.State {
	loaded, loading := h.Loaded != nil && *h.Loaded, h.Loading != nil && *h.Loading
	switch {
	case loaded && !loading:
		return engine.StateReady
	case loading:
		return engine.StateLoading
	default:
		return engine.StateStarting
	}
}

var _ engine.KeyChecker = (*Adapter)(nil)

// ChecksKey asks Basalt for its metrics, the route that refuses a request
// without the key. See engine.AsksForKey.
func (a *Adapter) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	return engine.AsksForKey(ctx, a.http, ep, "/metrics?format=prometheus", maxMetricsBytes)
}

// progress returns the part of the load that is done, from 0 to 1. The body
// of a loading server holds it twice: "progress" from 0 to 1 and "percent"
// from 0 to 100. Either may be null while the engine has not announced its
// total.
func (h health) progress() (engine.Opt[float64], error) {
	var p float64
	switch {
	case h.Progress != nil:
		p = *h.Progress
	case h.Percent != nil:
		p = *h.Percent / 100
	default:
		return engine.Opt[float64]{}, nil
	}
	if math.IsNaN(p) || p < 0 || p > 1 {
		return engine.Opt[float64]{}, engine.NewError(engine.CodeEngineReply, "",
			"Basalt reports a load progress that is not between 0 and 100 percent")
	}
	return engine.Known(p), nil
}

// plainText makes a text from an engine safe to show: one line of limited
// length with no control character.
func plainText(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > maxDetailRunes {
		runes = runes[:maxDetailRunes]
	}
	for i, r := range runes {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			runes[i] = ' '
		}
	}
	return string(runes)
}
