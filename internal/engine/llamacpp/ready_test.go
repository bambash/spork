package llamacpp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
)

func ask[T any](t *testing.T, handler http.Handler, call func(ctx context.Context, a *Adapter, ep engine.Endpoint) (T, error)) (T, error) {
	t.Helper()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(enginetest.Key)}
	return call(t.Context(), New(Deps{}), ep)
}

func readyOf(t *testing.T, handler http.Handler) (engine.Readiness, error) {
	t.Helper()
	return ask(t, handler, func(ctx context.Context, a *Adapter, ep engine.Endpoint) (engine.Readiness, error) {
		return a.Ready(ctx, ep)
	})
}

func TestReady(t *testing.T) {
	health := func(code int, body string) map[string]reply {
		return map[string]reply{"/health": {code, body}, "/v1/models": ok(modelsWithContext)}
	}
	tests := []struct {
		name   string
		routes map[string]reply
		want   engine.Readiness
		err    bool
	}{
		{"loading", health(503, loadingBody), engine.Readiness{State: engine.StateLoading}, false},
		{"ready with the context length", health(200, `{"status":"ok"}`), engine.Readiness{State: engine.StateReady, ContextLength: 8192}, false},
		{"ready with a body that has more fields", health(200, `{"status":"ok","slots_idle":1,"slots_processing":0}`),
			engine.Readiness{State: engine.StateReady, ContextLength: 8192}, false},
		{"ready, models has no meta", map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(modelsWithoutMeta)},
			engine.Readiness{State: engine.StateReady}, false},
		{"ready, models has an empty list", map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(`{"data":[]}`)},
			engine.Readiness{State: engine.StateReady}, false},
		{"ready, models is not JSON", map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(`<html>`)},
			engine.Readiness{State: engine.StateReady}, false},
		{"ready, models refuses", map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": {401, `{}`}},
			engine.Readiness{State: engine.StateReady}, false},
		{"ready, models is missing", map[string]reply{"/health": ok(`{"status":"ok"}`)}, engine.Readiness{State: engine.StateReady}, false},
		{"ready, a context length that is not a count", map[string]reply{"/health": ok(`{"status":"ok"}`),
			"/v1/models": ok(`{"data":[{"meta":{"n_ctx":-4}}]}`)}, engine.Readiness{State: engine.StateReady}, false},
		{"ready, a context length with a fraction", map[string]reply{"/health": ok(`{"status":"ok"}`),
			"/v1/models": ok(`{"data":[{"meta":{"n_ctx":10.5}}]}`)}, engine.Readiness{State: engine.StateReady}, false},
		{"ready, a context length as text", map[string]reply{"/health": ok(`{"status":"ok"}`),
			"/v1/models": ok(`{"data":[{"meta":{"n_ctx":"8192"}}]}`)}, engine.Readiness{State: engine.StateReady}, false},
		{"the first entry counts", map[string]reply{"/health": ok(`{"status":"ok"}`),
			"/v1/models": ok(`{"data":[{"meta":{"n_ctx":4096}},{"meta":{"n_ctx":8192}}]}`)},
			engine.Readiness{State: engine.StateReady, ContextLength: 4096}, false},

		{"another program: empty answer", health(200, ""), engine.Readiness{}, true},
		{"another program: not JSON", health(200, "<html>It works</html>"), engine.Readiness{}, true},
		{"another program: another JSON", health(200, `{"status":"healthy"}`), engine.Readiness{}, true},
		{"another program: a JSON list", health(200, `[]`), engine.Readiness{}, true},
		{"unavailable for another reason", health(503, `{"error":"maintenance"}`), engine.Readiness{}, true},
		{"unavailable with no body", health(503, ""), engine.Readiness{}, true},
		{"not found", map[string]reply{}, engine.Readiness{}, true},
		{"the key is refused", health(401, `{"error":{"code":401,"message":"Invalid API Key","type":"authentication_error"}}`), engine.Readiness{}, true},
		{"server error", health(500, `{"status":"ok"}`), engine.Readiness{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readyOf(t, route(tt.routes))
			if tt.err {
				if !engine.HasCode(err, engine.CodeEngineReply) {
					t.Fatalf("error = %v, want the code %q", err, engine.CodeEngineReply)
				}
				if strings.Contains(err.Error(), enginetest.Key) || strings.Contains(err.Error(), "maintenance") || strings.Contains(err.Error(), "It works") {
					t.Errorf("the error holds a key or a part of the answer: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tt.want.State || got.ContextLength != tt.want.ContextLength || got.Progress.IsKnown() {
				t.Errorf("readiness = %+v, want %+v with no progress", got, tt.want)
			}
		})
	}
}

// The context length needs the key: a server that wants it gives nothing to a
// request without it.
// TestChecksKey asks the route of the key question. An engine that refuses a
// request without the key answers true. One that takes every request does not.
func TestChecksKey(t *testing.T) {
	const key = "test-key-checks"
	cases := map[string]struct {
		needsKey bool
		want     bool
	}{
		"refuses a request without the key": {needsKey: true, want: true},
		"ignores the key":                   {needsKey: false, want: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != "/metrics" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if tc.needsKey && r.Header.Get("Authorization") != "Bearer "+key {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(key)}
			got, err := New(Deps{}).ChecksKey(t.Context(), ep)
			if err != nil {
				t.Fatalf("ChecksKey: %v", err)
			}
			if got != tc.want {
				t.Errorf("ChecksKey = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadySendsTheKey(t *testing.T) {
	var sawKey int
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer "+enginetest.Key {
			sawKey++
		}
		route(map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(modelsWithContext)}).ServeHTTP(w, r)
	})
	got, err := readyOf(t, handler)
	if err != nil || got.ContextLength != 8192 || sawKey != 1 {
		t.Errorf("readiness = %+v, error = %v, requests with the key = %d", got, err, sawKey)
	}
}

func TestReadyRefusesAMaskedKey(t *testing.T) {
	srv := httptest.NewServer(route(map[string]reply{"/health": ok(`{"status":"ok"}`)}))
	defer srv.Close()
	ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(engine.Mask)}
	if _, err := New(Deps{}).Ready(t.Context(), ep); err == nil {
		t.Error("Ready gave no error for a masked key")
	}
}

func TestReadyStopsWhenTheCallerStops(t *testing.T) {
	srv := httptest.NewServer(route(map[string]reply{"/health": ok(`{"status":"ok"}`)}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(enginetest.Key)}
	if _, err := New(Deps{}).Ready(ctx, ep); err == nil {
		t.Error("Ready gave no error after its context ended")
	}
}

func metricsOf(t *testing.T, handler http.Handler) (engine.Metrics, error) {
	t.Helper()
	return ask(t, handler, func(ctx context.Context, a *Adapter, ep engine.Endpoint) (engine.Metrics, error) {
		return a.Metrics(ctx, ep)
	})
}

func TestMetrics(t *testing.T) {
	i, f := engine.Known[int64], engine.Known[float64]
	tests := []struct {
		name string
		page string
		want engine.Metrics
	}{
		{"every number of the schema that llama-server reports", fullMetrics, engine.Metrics{
			RequestsRunning: i(1), RequestsWaiting: i(2), PromptTokens: i(1200), GeneratedTokens: i(300),
			PromptSeconds: f(4.8), DecodeSeconds: f(20.5), PromptSpeed: f(250), KVCacheUse: f(0.25)}},
		{"an unknown line is skipped and counted", metricsText("llamacpp:requests_processing 3", "what is this", "llamacpp:requests_deferred x", "llamacpp:tokens_predicted_total 9"),
			engine.Metrics{RequestsRunning: i(3), GeneratedTokens: i(9), SkippedLines: 2}},
		{"a missing metric stays unknown", metricsText("llamacpp:tokens_predicted_total 9"), engine.Metrics{GeneratedTokens: i(9)}},
		{"a metric that holds no number yet", metricsText("llamacpp:prompt_tokens_total NaN", "llamacpp:prompt_seconds_total +Inf", "llamacpp:tokens_predicted_total 5"),
			engine.Metrics{GeneratedTokens: i(5)}},
		{"a counter that is zero is zero", metricsText("llamacpp:tokens_predicted_total 0", "llamacpp:prompt_tokens_total 0", "llamacpp:prompt_seconds_total 0"),
			engine.Metrics{GeneratedTokens: i(0), PromptTokens: i(0), PromptSeconds: f(0)}},
		{"labels are summed", metricsText(`llamacpp:requests_processing{slot="0"} 1`, `llamacpp:requests_processing{slot="1"} 2`),
			engine.Metrics{RequestsRunning: i(3)}},
		{"numbers in the exponent form", metricsText("llamacpp:prompt_tokens_total 1.2e+03", "llamacpp:prompt_seconds_total 6e0"),
			engine.Metrics{PromptTokens: i(1200), PromptSeconds: f(6), PromptSpeed: f(200)}},
		{"comments only give nothing", metricsText("# HELP a b", "# TYPE a counter"), engine.Metrics{}},
		{"a metric of another program is no number of this one", metricsText("vllm:num_requests_running 4", "llamacpp:requests_deferred 1"),
			engine.Metrics{RequestsWaiting: i(1), SkippedLines: 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := metricsOf(t, route(map[string]reply{"/metrics": ok(tt.page)}))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("metrics =\n %+v\nwant\n %+v", got, tt.want)
			}
			if got.RequestsTotal.IsKnown() || got.CachedPromptTokens.IsKnown() || got.DecodeSpeed.IsKnown() {
				t.Errorf("a number that llama-server does not report is known: %+v", got)
			}
		})
	}
}

func TestMetricsErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.Handler
	}{
		{"the key is wrong", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The server asks for another key, and shows the key that it got.
			http.Error(w, `{"error":{"code":401,"message":"Invalid API Key `+r.Header.Get("Authorization")+`","type":"authentication_error"}}`, http.StatusUnauthorized)
		})},
		{"metrics are off", route(map[string]reply{"/metrics": {501, `{"error":{"code":501,"message":"This server does not support metrics endpoint. Start it with --metrics"}}`}})},
		{"not found", route(map[string]reply{})},
		{"server error", route(map[string]reply{"/metrics": {500, "boom " + enginetest.Key}})},
		{"an html page", route(map[string]reply{"/metrics": ok("<html><body>hello " + enginetest.Key + "</body></html>")})},
		{"an empty page is no error and no number", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.handler == nil {
				got, err := metricsOf(t, route(map[string]reply{"/metrics": ok("")}))
				if err != nil || got != (engine.Metrics{}) {
					t.Errorf("metrics = %+v, error = %v", got, err)
				}
				return
			}
			got, err := metricsOf(t, tt.handler)
			if err == nil {
				t.Fatal("Metrics gave no error")
			}
			if got != (engine.Metrics{}) {
				t.Errorf("numbers together with an error: %+v", got)
			}
			if !engine.HasCode(err, engine.CodeEngineReply) {
				t.Errorf("error = %v, want the code %q", err, engine.CodeEngineReply)
			}
			if strings.Contains(err.Error(), enginetest.Key) || strings.Contains(err.Error(), "Bearer") || strings.Contains(err.Error(), "boom") || strings.Contains(err.Error(), "hello") {
				t.Errorf("the error holds the key or a part of the answer: %v", err)
			}
		})
	}
}

func TestMetricsNeverLogOrShowTheKey(t *testing.T) {
	var logged strings.Builder
	adapter := New(Deps{Logger: newCapturingLogger(&logged)})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusUnauthorized) }))
	defer srv.Close()
	ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(enginetest.Key)}
	_, _ = adapter.Metrics(t.Context(), ep)
	_, _ = adapter.Ready(t.Context(), ep)
	if strings.Contains(logged.String(), enginetest.Key) {
		t.Errorf("the log holds the key: %s", logged.String())
	}
}

// switchServer is a ready llama-server. Its template renders the prompt for
// each effort, and an effort with no prompt gets a 404.
func switchServer(prompts map[string]string) http.Handler {
	ready := route(map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(modelsWithContext)})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apply-template" {
			ready.ServeHTTP(w, r)
			return
		}
		var req struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		text, found := prompts[req.ReasoningEffort]
		if !found {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"prompt":"` + text + `"}`))
	})
}

// The thinking switch is part of the readiness, and no answer of the check
// changes the state: a ready server stays ready.
func TestReadyReportsTheThinkingSwitch(t *testing.T) {
	tests := []struct {
		name    string
		prompts map[string]string
		want    bool
	}{
		{"the field acts", map[string]string{"": "think", "none": "off", "low": "think"}, true},
		{"the field does not act", map[string]string{"": "same", "none": "same", "low": "same"}, false},
		{"the route is missing", map[string]string{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readyOf(t, switchServer(tc.prompts))
			if err != nil || got.State != engine.StateReady || got.ContextLength != 8192 || got.ThinkingOff != tc.want {
				t.Errorf("readiness = %+v, error = %v; want ready with ThinkingOff %v", got, err, tc.want)
			}
		})
	}
}
