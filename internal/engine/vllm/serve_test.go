package vllm

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
)

// endpointOf starts a server on loopback with the handler and returns its
// endpoint with the key of the contract test.
func endpointOf(t *testing.T, h http.Handler) engine.Endpoint {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(enginetest.Key)}
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestReady(t *testing.T) {
	const full = `{"object":"list","data":[{"id":"demo-model","max_model_len":131072}]}`
	routes := func(health, models int, body string) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(health) })
		mux.Handle("/v1/models", enginetest.RequireKey(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(models)
			_, _ = w.Write([]byte(body))
		})))
		return mux
	}
	tests := []struct {
		name    string
		handler http.Handler
		want    engine.Readiness
		wantErr string
	}{
		{"ready", routes(200, 200, full), engine.Readiness{State: engine.StateReady, ContextLength: 131072}, ""},
		{"ready, no length", routes(200, 200, `{"object":"list","data":[{"id":"x"}]}`), engine.Readiness{State: engine.StateReady}, ""},
		{"ready, empty list", routes(200, 200, `{"object":"list","data":[]}`), engine.Readiness{State: engine.StateReady}, ""},
		{"ready, a length that is no number", routes(200, 200, `{"object":"list","data":[{"max_model_len":"many"}]}`), engine.Readiness{State: engine.StateReady}, ""},
		{"ready, a length of zero", routes(200, 200, `{"object":"list","data":[{"max_model_len":0}]}`), engine.Readiness{State: engine.StateReady}, ""},
		{"models gives a server error", routes(200, 500, "oops"), engine.Readiness{State: engine.StateReady}, ""},
		{"the engine core died", routes(503, 200, full), engine.Readiness{State: engine.StateFailed}, ""},
		{"models refuses the key", routes(200, 401, `{"error":"Unauthorized"}`), engine.Readiness{}, "another program"},
		{"models does not exist", routes(200, 404, "no"), engine.Readiness{}, "another program"},
		{"models is html", routes(200, 200, "<html></html>"), engine.Readiness{}, "another program"},
		{"models is another json", routes(200, 200, `{"object":"error"}`), engine.Readiness{}, "another program"},
		{"health is a redirect", routes(302, 200, full), engine.Readiness{}, "another program"},
		{"health is not found", routes(404, 200, full), engine.Readiness{}, "another program"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(Options{})
			got, err := a.Ready(ctx5(t), endpointOf(t, tt.handler))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !engine.HasCode(err, engine.CodeEngineReply) {
					t.Fatalf("got %v", err)
				}
				if strings.Contains(err.Error(), enginetest.Key) {
					t.Fatal("the error shows the key")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tt.want.State || got.ContextLength != tt.want.ContextLength {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReadyStartingWhileNothingListens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	got, err := New(Options{}).Ready(ctx5(t), engine.Endpoint{BaseURL: "http://" + addr, Key: engine.NewSecret(enginetest.Key)})
	if err != nil || got.State != engine.StateStarting {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestReadyRefusesAnotherAddress(t *testing.T) {
	ep := engine.Endpoint{BaseURL: "http://192.0.2.7:8000", Key: engine.NewSecret(enginetest.Key)}
	if _, err := New(Options{}).Ready(ctx5(t), ep); err == nil || engine.HasCode(err, engine.CodeEngineReply) {
		t.Fatalf("got %v", err)
	}
}

func TestMetricsPages(t *testing.T) {
	a := New(Options{})
	get := func(body string) (engine.Metrics, error) {
		return a.Metrics(ctx5(t), endpointOf(t, text(body)))
	}

	t.Run("two label sets are summed", func(t *testing.T) {
		m, err := get(`vllm:num_requests_running{engine="0"} 1.0
vllm:num_requests_running{engine="1"} 2.0
vllm:kv_cache_usage_perc{engine="0"} 0.1
vllm:kv_cache_usage_perc{engine="1"} 0.2
`)
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := m.RequestsRunning.Get(); v != 3 {
			t.Errorf("running %v", m.RequestsRunning)
		}
		if v, _ := m.KVCacheUse.Get(); v < 0.299 || v > 0.301 {
			t.Errorf("kv %v", m.KVCacheUse)
		}
	})

	t.Run("an unknown line is skipped and counted", func(t *testing.T) {
		m, err := get(metricsText + "this line is not a sample\nvllm:broken{ 12\n")
		if err != nil {
			t.Fatal(err)
		}
		if m.SkippedLines != 2 {
			t.Errorf("skipped %d", m.SkippedLines)
		}
		if v, _ := m.GeneratedTokens.Get(); v != 500 {
			t.Errorf("generated %v", m.GeneratedTokens)
		}
	})

	t.Run("a missing metric stays unknown", func(t *testing.T) {
		m, err := get("vllm:num_requests_running 4\n")
		if err != nil {
			t.Fatal(err)
		}
		if m.RequestsWaiting.IsKnown() || m.PromptTokens.IsKnown() || m.DecodeSpeed.IsKnown() || m.PromptSpeed.IsKnown() || m.KVCacheUse.IsKnown() {
			t.Errorf("an unreported number is known: %+v", m)
		}
		if v, _ := m.RequestsRunning.Get(); v != 4 {
			t.Errorf("running %v", m.RequestsRunning)
		}
	})

	t.Run("not a number yet", func(t *testing.T) {
		m, err := get("vllm:kv_cache_usage_perc NaN\nvllm:prompt_tokens_total 10\n")
		if err != nil {
			t.Fatal(err)
		}
		if m.KVCacheUse.IsKnown() {
			t.Error("NaN is known")
		}
	})

	t.Run("no cached counter means every token was computed", func(t *testing.T) {
		m, err := get("vllm:prompt_tokens_total 100\nvllm:request_prefill_time_seconds_sum 4\n")
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := m.PromptSpeed.Get(); v != 25 {
			t.Errorf("prompt speed %v", m.PromptSpeed)
		}
	})

	t.Run("a metric with a prefix of another name is not summed", func(t *testing.T) {
		m, err := get("vllm:prompt_tokens_total 10\nvllm:prompt_tokens_total_extra 99\nvllm:prompt_tokens_by_source_total{source=\"local_compute\"} 5\n")
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := m.PromptTokens.Get(); v != 10 {
			t.Errorf("prompt tokens %v", m.PromptTokens)
		}
	})
}

func TestMetricsErrorsHoldNoKey(t *testing.T) {
	a := New(Options{})
	for name, h := range map[string]http.Handler{
		"status": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusUnauthorized) }),
		"html":   text("<html>\n<body>\n"),
	} {
		_, err := a.Metrics(ctx5(t), endpointOf(t, h))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if strings.Contains(err.Error(), enginetest.Key) {
			t.Errorf("%s: the error shows the key", name)
		}
	}
	// A masked key is refused before any request.
	ep := engine.Endpoint{BaseURL: "http://127.0.0.1:1", Key: engine.NewSecret(engine.Mask)}
	if _, err := a.Metrics(ctx5(t), ep); err == nil {
		t.Error("a masked key was used")
	}
}
