package llamacpp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// notThisServer is the text of an error for an answer that llama-server does
// not give. It holds no part of the answer.
const notThisServer = "the answer does not look like llama-server: another program may hold the port"

// healthReply is the body of /health. The server answers 200 and
// {"status":"ok"} when it is ready, and 503 and an error object while it
// loads the model.
type healthReply struct {
	Status string `json:"status"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Ready asks a running server how far its load is. A server that does not
// answer yet is starting. An answer that llama-server does not give is an
// error: another program holds the port.
func (a *Adapter) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	status, body, err := engine.Get(ctx, a.http, ep, pathHealth, maxHealthBytes)
	switch {
	case errors.Is(err, engine.ErrNoAnswer):
		return engine.Readiness{State: engine.StateStarting}, nil
	case err != nil:
		return engine.Readiness{}, fmt.Errorf("ask llama-server for its health: %w", err)
	}
	var reply healthReply
	if json.Unmarshal(body, &reply) != nil {
		return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "", notThisServer)
	}
	switch {
	case status == http.StatusServiceUnavailable && reply.Error != nil && reply.Error.Code == http.StatusServiceUnavailable &&
		reply.Error.Type == "unavailable_error":
		return engine.Readiness{State: engine.StateLoading, Detail: "the server is loading the model"}, nil
	case status == http.StatusOK && reply.Status == "ok":
		return engine.Readiness{
			State:         engine.StateReady,
			ContextLength: a.contextLength(ctx, ep),
			ThinkingOff:   engine.TakesThinkingOff(ctx, a.http, ep),
		}, nil
	default:
		return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "", notThisServer)
	}
}

var _ engine.KeyChecker = (*Adapter)(nil)

// ChecksKey asks llama-server for its metrics, the route that refuses a
// request without the key. See engine.AsksForKey.
func (a *Adapter) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	return engine.AsksForKey(ctx, a.http, ep, pathMetrics, maxMetricsBytes)
}

// modelsReply is the body of /v1/models. The context length that the server
// really uses is in meta.n_ctx of an entry.
type modelsReply struct {
	Data []struct {
		Meta *struct {
			NCtx *float64 `json:"n_ctx"`
		} `json:"meta"`
	} `json:"data"`
}

// contextLength returns the context length that the server uses, or 0 when it
// does not say. The question needs the key. A server that does not answer it
// is still ready, so no failure here is an error.
func (a *Adapter) contextLength(ctx context.Context, ep engine.Endpoint) int {
	status, body, err := engine.Get(ctx, a.http, ep, pathModels, maxModelsBytes)
	if err != nil || status != http.StatusOK {
		return 0
	}
	var reply modelsReply
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&reply); err != nil || len(reply.Data) == 0 {
		return 0
	}
	meta := reply.Data[0].Meta
	if meta == nil || meta.NCtx == nil {
		return 0
	}
	n := *meta.NCtx
	if n < 1 || n > math.MaxInt32 || n != math.Trunc(n) {
		return 0
	}
	return int(n)
}
