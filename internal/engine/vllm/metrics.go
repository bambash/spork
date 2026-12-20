package vllm

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// The metrics of the engine that the adapter reads. Each counter has the
// suffix _total and each histogram has _count and _sum, as the Prometheus
// client writes them.
const (
	metricRunning      = "vllm:num_requests_running"
	metricWaiting      = "vllm:num_requests_waiting"
	metricRequests     = "vllm:e2e_request_latency_seconds_count"
	metricPromptTokens = "vllm:prompt_tokens_total"
	metricCachedTokens = "vllm:prompt_tokens_cached_total"
	metricGenerated    = "vllm:generation_tokens_total"
	metricPrefillSecs  = "vllm:request_prefill_time_seconds_sum"
	metricDecodeSecs   = "vllm:request_decode_time_seconds_sum"
	metricKVCacheUse   = "vllm:kv_cache_usage_perc"
)

// Metrics reads the counters of a running server from /metrics.
//
// A metric with several label sets, such as one for each engine, is summed.
// The prompt tokens include the cached ones. The engine adds the tokens of a
// request while it runs and its timers when the request ends, so the speeds
// are totals over the finished work, as the contract asks. The request count
// is the count of the end-to-end latency histogram, which covers every
// finished request.
//
// The route needs no key, and the adapter sends it anyway: the shared client
// adds it. No error holds the key.
func (a *Adapter) Metrics(ctx context.Context, ep engine.Endpoint) (engine.Metrics, error) {
	status, body, err := engine.Get(ctx, a.http, ep, "/metrics", maxMetricsBytes)
	if err != nil {
		return engine.Metrics{}, fmt.Errorf("ask vLLM for its metrics: %w", err)
	}
	if status != http.StatusOK {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"vLLM answered the question for its metrics with the status %d", status)
	}
	samples, skipped, err := engine.ParsePrometheus(body)
	if err != nil {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"the metrics of vLLM cannot be read: %v", err)
	}
	m := engine.Metrics{
		SkippedLines:       skipped,
		RequestsRunning:    samples.Count(metricRunning),
		RequestsWaiting:    samples.Count(metricWaiting),
		RequestsTotal:      samples.Count(metricRequests),
		PromptTokens:       samples.Count(metricPromptTokens),
		CachedPromptTokens: samples.Count(metricCachedTokens),
		GeneratedTokens:    samples.Count(metricGenerated),
		PromptSeconds:      samples.Number(metricPrefillSecs),
		DecodeSeconds:      samples.Number(metricDecodeSecs),
		KVCacheUse:         samples.Number(metricKVCacheUse),
	}
	if tokens, ok := m.PromptTokens.Get(); ok && m.PromptSeconds.IsKnown() {
		m.PromptSpeed = engine.TokensPerSecond(tokens-m.CachedPromptTokens.Or(0), 0, m.PromptSeconds.Or(0))
	}
	if tokens, ok := m.GeneratedTokens.Get(); ok && m.RequestsTotal.IsKnown() && m.DecodeSeconds.IsKnown() {
		m.DecodeSpeed = engine.TokensPerSecond(tokens, m.RequestsTotal.Or(0), m.DecodeSeconds.Or(0))
	}
	return m, nil
}
