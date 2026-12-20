package basalt

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// The metrics of the Prometheus page that the adapter reads. A page of a
// server with more than one model holds one sample for each model, and the
// reader adds them up.
const (
	metricRunning       = "basalt_requests_running"
	metricWaiting       = "basalt_requests_waiting"
	metricRequests      = "basalt_request_duration_seconds_count"
	metricFinished      = "basalt_requests_finished_total"
	metricPromptTokens  = "basalt_prompt_tokens_total"
	metricCachedTokens  = "basalt_prefix_cache_hit_tokens_total"
	metricGenerated     = "basalt_generation_tokens_total"
	metricPromptSeconds = "basalt_prompt_seconds_total"
	metricDecodeSeconds = "basalt_decode_seconds_total"
	metricKVUsed        = "basalt_kv_cache_used_tokens"
	metricKVCapacity    = "basalt_kv_cache_capacity_tokens"
)

// Metrics reads the counters of a running server in the Prometheus form,
// GET /metrics?format=prometheus. The route needs the key, which travels as
// a bearer token. The error of a refused key says so and never holds the key
// or a text of the reply.
//
// The prompt speed is the tokens that the engine computed over the seconds
// that it spent on them. The tokens that came from the prefix cache cost no
// time, so counting them would make a cached prompt look fast. The speed
// stays unknown when the page has no number for the cache.
func (a *Adapter) Metrics(ctx context.Context, ep engine.Endpoint) (engine.Metrics, error) {
	status, body, err := engine.Get(ctx, a.http, ep, "/metrics?format=prometheus", maxMetricsBytes)
	if err != nil {
		return engine.Metrics{}, fmt.Errorf("ask Basalt for its metrics: %w", err)
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"Basalt refused the key of the engine when asked for its metrics (status %d)", status)
	default:
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"Basalt answered the question for its metrics with the status %d", status)
	}
	samples, skipped, err := engine.ParsePrometheus(body)
	if err != nil {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"the metrics of Basalt cannot be read: %v", err)
	}

	m := engine.Metrics{
		SkippedLines:       skipped,
		RequestsRunning:    samples.Count(metricRunning),
		RequestsWaiting:    samples.Count(metricWaiting),
		RequestsTotal:      samples.Count(metricRequests),
		PromptTokens:       samples.Count(metricPromptTokens),
		CachedPromptTokens: samples.Count(metricCachedTokens),
		GeneratedTokens:    samples.Count(metricGenerated),
		PromptSeconds:      samples.Number(metricPromptSeconds),
		DecodeSeconds:      samples.Number(metricDecodeSeconds),
	}
	// A build without the histogram counts its finished requests by reason.
	if !m.RequestsTotal.IsKnown() {
		m.RequestsTotal = samples.Count(metricFinished)
	}
	if used, ok := samples.Number(metricKVUsed).Get(); ok {
		if capacity, ok := samples.Number(metricKVCapacity).Get(); ok && capacity > 0 {
			m.KVCacheUse = engine.Known(min(max(used/capacity, 0), 1))
		}
	}
	if tokens, ok := m.PromptTokens.Get(); ok && m.CachedPromptTokens.IsKnown() && m.PromptSeconds.IsKnown() {
		m.PromptSpeed = engine.TokensPerSecond(tokens-m.CachedPromptTokens.Or(0), 0, m.PromptSeconds.Or(0))
	}
	if tokens, ok := m.GeneratedTokens.Get(); ok && m.RequestsTotal.IsKnown() && m.DecodeSeconds.IsKnown() {
		m.DecodeSpeed = engine.TokensPerSecond(tokens, m.RequestsTotal.Or(0), m.DecodeSeconds.Or(0))
	}
	return m, nil
}
