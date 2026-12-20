package llamacpp

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// The metrics of llama-server. Its counters move when a request ends, and
// none of them counts requests.
const (
	metricRunning         = "llamacpp:requests_processing"
	metricWaiting         = "llamacpp:requests_deferred"
	metricGeneratedTokens = "llamacpp:tokens_predicted_total"
	metricDecodeSeconds   = "llamacpp:tokens_predicted_seconds_total"
	metricPromptTokens    = "llamacpp:prompt_tokens_total"
	metricPromptSeconds   = "llamacpp:prompt_seconds_total"
	metricKVCacheUse      = "llamacpp:kv_cache_usage_ratio"
)

// Metrics reads the counters of a running server.
//
// The request count stays unknown, because the server has none and the
// adapter keeps no state. A caller that holds two snapshots derives it: when
// GeneratedTokens grew between two reads, at least one request ended, and
// requests that end between two reads count as one. The caller starts again
// when a total goes back, because the server started again.
//
// The server counts only the prompt tokens that it computed, so
// CachedPromptTokens stays unknown and PromptTokens holds the computed ones.
// The decode speed stays unknown too: the timer of the server covers one
// token fewer per request, and only a caller with a request count can correct
// that (engine.Metrics.SpeedsSince).
func (a *Adapter) Metrics(ctx context.Context, ep engine.Endpoint) (engine.Metrics, error) {
	status, body, err := engine.Get(ctx, a.http, ep, pathMetrics, maxMetricsBytes)
	if err != nil {
		return engine.Metrics{}, fmt.Errorf("ask llama-server for its metrics: %w", err)
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"llama-server refused the question for its metrics: its key is not the key that Spork sent")
	case http.StatusNotImplemented, http.StatusNotFound:
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"llama-server has its metrics off, or this is not llama-server (status %d)", status)
	default:
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"llama-server answered the question for its metrics with the status %d", status)
	}
	samples, skipped, err := engine.ParsePrometheus(body)
	if err != nil {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "", "the metrics of llama-server cannot be read: %v", err)
	}
	m := engine.Metrics{
		SkippedLines:    skipped,
		RequestsRunning: samples.Count(metricRunning),
		RequestsWaiting: samples.Count(metricWaiting),
		PromptTokens:    samples.Count(metricPromptTokens),
		GeneratedTokens: samples.Count(metricGeneratedTokens),
		PromptSeconds:   samples.Number(metricPromptSeconds),
		DecodeSeconds:   samples.Number(metricDecodeSeconds),
		KVCacheUse:      samples.Number(metricKVCacheUse),
	}
	if tokens, ok := m.PromptTokens.Get(); ok {
		if seconds, ok := m.PromptSeconds.Get(); ok {
			m.PromptSpeed = engine.TokensPerSecond(tokens, 0, seconds)
		}
	}
	return m, nil
}
