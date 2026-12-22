package vllm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// Limits on the replies that the adapter reads from a running engine.
const (
	maxHealthBytes  = 64 << 10
	maxModelsBytes  = 1 << 20
	maxMetricsBytes = 8 << 20
)

// modelsReply is the part of the answer to /v1/models that the adapter reads.
type modelsReply struct {
	Object string `json:"object"`
	Data   []struct {
		ID string `json:"id"`
		// MaxModelLen is read as it comes: a field of another type is
		// unknown, and it does not make the whole answer unreadable.
		MaxModelLen any `json:"max_model_len"`
	} `json:"data"`
}

// Ready asks a running server how far its load is.
//
// The server does not listen until the load is done, which can take most of
// an hour. So no answer means "starting" for the whole load. /health with 200
// means ready. /health answers 503 when the engine core has died.
//
// A server that is ready gets one more question, /v1/models with the key, for
// the context length that it really uses. It also proves that the program on
// the port is this server: another program that answers /health with 200 does
// not give a model list for the key. That is an error that says so.
func (a *Adapter) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	status, _, err := engine.Get(ctx, a.http, ep, "/health", maxHealthBytes)
	switch {
	case errors.Is(err, engine.ErrNoAnswer):
		return engine.Readiness{State: engine.StateStarting}, nil
	case err != nil:
		return engine.Readiness{}, fmt.Errorf("ask vLLM for its health: %w", err)
	}
	switch status {
	case http.StatusOK:
	case http.StatusServiceUnavailable:
		return engine.Readiness{State: engine.StateFailed, Detail: "the engine core has stopped (the health check answers 503)"}, nil
	default:
		return engine.Readiness{}, notThisServer()
	}

	status, body, err := engine.Get(ctx, a.http, ep, "/v1/models", maxModelsBytes)
	switch {
	case errors.Is(err, engine.ErrNoAnswer):
		// The server said that it is ready a moment ago. Report that, and
		// leave the context length unknown.
		return engine.Readiness{State: engine.StateReady}, nil
	case err != nil:
		return engine.Readiness{}, fmt.Errorf("ask vLLM for its model list: %w", err)
	}
	switch {
	case status == http.StatusOK:
	case status >= 500:
		return engine.Readiness{State: engine.StateReady}, nil
	default:
		return engine.Readiness{}, notThisServer()
	}
	var reply modelsReply
	if err := json.Unmarshal(body, &reply); err != nil || reply.Object != "list" {
		return engine.Readiness{}, notThisServer()
	}
	out := engine.Readiness{State: engine.StateReady}
	if len(reply.Data) > 0 {
		if n, ok := reply.Data[0].MaxModelLen.(float64); ok && n >= 1 && n <= 1<<31 && n == math.Trunc(n) {
			out.ContextLength = int(n)
		}
	}
	return out, nil
}

var _ engine.KeyChecker = (*Adapter)(nil)

// ChecksKey asks vLLM for its model list, the route that refuses a request
// without the key. See engine.AsksForKey.
func (a *Adapter) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	return engine.AsksForKey(ctx, a.http, ep, "/v1/models", maxModelsBytes)
}

// notThisServer is the error for an answer that vLLM would not give.
func notThisServer() error {
	return engine.NewError(engine.CodeEngineReply, "",
		"the program on the port answers, and its answers are not those of vLLM with this key: another program may hold the port")
}
