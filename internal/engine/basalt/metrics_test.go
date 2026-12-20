package basalt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// metricsPage is a page of the Prometheus form with invented numbers. Every
// number of the contract's schema is on it. 6,000 of the 10,000 prompt tokens
// came from the prefix cache.
const metricsPage = `# HELP basalt_requests_running Requests that run now.
# TYPE basalt_requests_running gauge
basalt_requests_running{model_name="mirepoix-9b"} 1
basalt_requests_waiting{model_name="mirepoix-9b"} 2
# TYPE basalt_request_duration_seconds histogram
basalt_request_duration_seconds_bucket{model_name="mirepoix-9b",le="1"} 1
basalt_request_duration_seconds_bucket{model_name="mirepoix-9b",le="+Inf"} 4
basalt_request_duration_seconds_sum{model_name="mirepoix-9b"} 12.5
basalt_request_duration_seconds_count{model_name="mirepoix-9b"} 4
basalt_prompt_tokens_total{model_name="mirepoix-9b"} 10000
basalt_prefix_cache_hit_tokens_total{model_name="mirepoix-9b"} 6000
basalt_prefix_cache_query_tokens_total{model_name="mirepoix-9b"} 10000
basalt_generation_tokens_total{model_name="mirepoix-9b"} 404
basalt_prompt_seconds_total{model_name="mirepoix-9b"} 8
basalt_decode_seconds_total{model_name="mirepoix-9b"} 8
basalt_kv_cache_used_tokens{model_name="mirepoix-9b"} 1000
basalt_kv_cache_capacity_tokens{model_name="mirepoix-9b"} 4000
basalt_gpu_temperature_celsius 51
`

// metricsWant is what the adapter reads from metricsPage. The prompt speed
// is 4,000 computed tokens in 8 seconds, not 10,000 tokens in 8 seconds. The
// decode speed takes one token off for each of the 4 requests (FN-76).
func metricsWant() engine.Metrics {
	return engine.Metrics{
		RequestsRunning:    engine.Known(int64(1)),
		RequestsWaiting:    engine.Known(int64(2)),
		RequestsTotal:      engine.Known(int64(4)),
		PromptTokens:       engine.Known(int64(10000)),
		CachedPromptTokens: engine.Known(int64(6000)),
		GeneratedTokens:    engine.Known(int64(404)),
		PromptSeconds:      engine.Known(8.0),
		DecodeSeconds:      engine.Known(8.0),
		PromptSpeed:        engine.Known(500.0),
		DecodeSpeed:        engine.Known(50.0),
		KVCacheUse:         engine.Known(0.25),
	}
}

func metricsServer(t *testing.T, body string, key string) (*Adapter, engine.Endpoint, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RequestURI())
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "refused", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(Options{}), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)}, &seen
}

func TestMetricsFullPage(t *testing.T) {
	a, ep, seen := metricsServer(t, metricsPage, testKey)
	got, err := a.Metrics(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if got != metricsWant() {
		t.Errorf("metrics = %+v\nwant     %+v", got, metricsWant())
	}
	if len(*seen) != 1 || (*seen)[0] != "/metrics?format=prometheus" {
		t.Errorf("asked for %v, want the Prometheus form", *seen)
	}
}

func TestMetricsPromptSpeedLeavesOutCachedTokens(t *testing.T) {
	cases := []struct {
		name    string
		prompt  string
		cached  string
		seconds string
		want    engine.Opt[float64]
	}{
		{"a part is cached", "5000", "4900", "0.2", engine.Known(500.0)},
		{"nothing is cached", "1000", "0", "2", engine.Known(500.0)},
		{"all is cached, so nothing was computed", "8000", "8000", "0.01", engine.Opt[float64]{}},
		{"more cached than prompt", "100", "200", "1", engine.Opt[float64]{}},
		{"no time has passed", "1000", "0", "0", engine.Opt[float64]{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := "basalt_prompt_tokens_total " + tc.prompt + "\nbasalt_prefix_cache_hit_tokens_total " + tc.cached +
				"\nbasalt_prompt_seconds_total " + tc.seconds + "\n"
			a, ep, _ := metricsServer(t, page, testKey)
			got, err := a.Metrics(context.Background(), ep)
			if err != nil {
				t.Fatal(err)
			}
			if got.PromptSpeed != tc.want {
				t.Errorf("prompt speed = %v, want %v", got.PromptSpeed, tc.want)
			}
		})
	}
}

func TestMetricsSpeedStaysUnknownWithoutTheCacheNumber(t *testing.T) {
	// A page with no number for the cache cannot say how many tokens were
	// computed, so a prompt that was cached must not look fast.
	a, ep, _ := metricsServer(t, "basalt_prompt_tokens_total 9000\nbasalt_prompt_seconds_total 1\n", testKey)
	got, err := a.Metrics(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if got.PromptSpeed.IsKnown() || got.CachedPromptTokens.IsKnown() {
		t.Errorf("prompt speed %v, cached %v: want both unknown", got.PromptSpeed, got.CachedPromptTokens)
	}
	if !got.PromptTokens.IsKnown() {
		t.Error("the prompt tokens are read")
	}
}

func TestMetricsPagesAndLines(t *testing.T) {
	cases := []struct {
		name        string
		page        string
		wantSkipped int
		check       func(t *testing.T, m engine.Metrics)
	}{
		{"a page with a missing metric", "basalt_requests_running 1\n", 0, func(t *testing.T, m engine.Metrics) {
			if m.RequestsWaiting.IsKnown() || m.GeneratedTokens.IsKnown() || m.KVCacheUse.IsKnown() {
				t.Errorf("a number that the page lacks is known: %+v", m)
			}
		}},
		{"an unknown line", "basalt_requests_running 1\nthis line is nothing\nbasalt_new_metric{a=} 3\n", 2, func(t *testing.T, m engine.Metrics) {
			if v, _ := m.RequestsRunning.Get(); v != 1 {
				t.Errorf("running = %v", m.RequestsRunning)
			}
		}},
		{"a number that is not a number", "basalt_requests_running NaN\nbasalt_requests_waiting 4\n", 0, func(t *testing.T, m engine.Metrics) {
			if m.RequestsRunning.IsKnown() {
				t.Error("NaN is a known number")
			}
			if v, _ := m.RequestsWaiting.Get(); v != 4 {
				t.Errorf("waiting = %v", m.RequestsWaiting)
			}
		}},
		{"two models add up", "basalt_requests_running{model_name=\"a\"} 1\nbasalt_requests_running{model_name=\"b\"} 2\n", 0, func(t *testing.T, m engine.Metrics) {
			if v, _ := m.RequestsRunning.Get(); v != 3 {
				t.Errorf("running = %v, want 3", m.RequestsRunning)
			}
		}},
		{"finished requests stand for the count when the histogram is missing",
			"basalt_requests_finished_total{finished_reason=\"stop\"} 3\nbasalt_requests_finished_total{finished_reason=\"length\"} 1\n", 0,
			func(t *testing.T, m engine.Metrics) {
				if v, _ := m.RequestsTotal.Get(); v != 4 {
					t.Errorf("requests = %v, want 4", m.RequestsTotal)
				}
			}},
		{"the cache use stays in range", "basalt_kv_cache_used_tokens 9000\nbasalt_kv_cache_capacity_tokens 4000\n", 0, func(t *testing.T, m engine.Metrics) {
			if v, _ := m.KVCacheUse.Get(); v != 1 {
				t.Errorf("cache use = %v, want 1", m.KVCacheUse)
			}
		}},
		{"a capacity of zero", "basalt_kv_cache_used_tokens 1\nbasalt_kv_cache_capacity_tokens 0\n", 0, func(t *testing.T, m engine.Metrics) {
			if m.KVCacheUse.IsKnown() {
				t.Error("the cache use is known with no capacity")
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, ep, _ := metricsServer(t, tc.page, testKey)
			got, err := a.Metrics(context.Background(), ep)
			if err != nil {
				t.Fatal(err)
			}
			if got.SkippedLines != tc.wantSkipped {
				t.Errorf("skipped = %d, want %d", got.SkippedLines, tc.wantSkipped)
			}
			tc.check(t, got)
		})
	}
}

func TestMetricsErrorsHoldNoKeyAndNoText(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		key    string
	}{
		{"a wrong key", http.StatusOK, "x", "another-key-that-is-not-real-0123"},
		{"a server error", http.StatusInternalServerError, "secret text of the server: " + testKey, testKey},
		{"a page that is not a metrics page", http.StatusOK, "<html>" + testKey + "</html>", testKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+tc.key {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte("the key was " + r.Header.Get("Authorization")))
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			a := New(Options{})
			got, err := a.Metrics(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
			if err == nil {
				t.Fatal("no error")
			}
			if got != (engine.Metrics{}) {
				t.Errorf("numbers with an error: %+v", got)
			}
			if !engine.HasCode(err, engine.CodeEngineReply) {
				t.Errorf("error %v has no code %q", err, engine.CodeEngineReply)
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "secret text") || strings.Contains(err.Error(), "html") {
				t.Errorf("the error holds a key or a text of the reply: %v", err)
			}
		})
	}
}

func TestMetricsNeedsAUsableEndpoint(t *testing.T) {
	a := New(Options{})
	for _, ep := range []engine.Endpoint{
		{BaseURL: "http://192.0.2.1:9", Key: engine.NewSecret(testKey)},
		{BaseURL: "http://127.0.0.1:9", Key: engine.NewSecret(engine.Mask)},
	} {
		if _, err := a.Metrics(context.Background(), ep); err == nil {
			t.Errorf("Metrics for %q did not fail", ep.BaseURL)
		} else if strings.Contains(err.Error(), testKey) {
			t.Error("the error holds the key")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	if _, err := a.Metrics(ctx, engine.Endpoint{BaseURL: srv.URL}); err == nil || errors.Is(err, engine.ErrNoAnswer) {
		t.Errorf("a context that ended gives %v", err)
	}
}
