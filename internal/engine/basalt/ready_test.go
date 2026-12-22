package basalt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func readyOf(t *testing.T, status int, body string) (engine.Readiness, error) {
	t.Helper()
	srv := httptest.NewServer(page(status, body))
	defer srv.Close()
	return New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
}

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
				if r.URL.RequestURI() != "/metrics?format=prometheus" {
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
			got, err := New(Options{}).ChecksKey(t.Context(), ep)
			if err != nil {
				t.Fatalf("ChecksKey: %v", err)
			}
			if got != tc.want {
				t.Errorf("ChecksKey = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadyRecordedBodies(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		want    engine.Readiness
		wantErr bool
	}{
		{"loaded", 200, healthBody(true, false, "null", ""),
			engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 262144}, false},
		{"loaded with a percent that the server forgot to clear", 200, healthBody(true, false, "100", ""),
			engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 262144}, false},
		{"the server answers before the load, status 200", 200, healthBody(false, false, "null", ""),
			engine.Readiness{State: engine.StateStarting}, false},
		{"loading with a percent, status 200", 200, healthBody(false, true, "37", ""),
			engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.37)}, false},
		{"loading with a percent, status 503", 503, healthBody(false, true, "37", `,"progress":0.37,"message":"loading the n-gram table","status2":1`),
			engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.37), Detail: "loading the n-gram table"}, false},
		{"loading before the engine announced its total", 503, healthBody(false, true, "null", `,"progress":null,"message":"waking the model"`),
			engine.Readiness{State: engine.StateLoading, Detail: "waking the model"}, false},
		{"loading at the start", 200, healthBody(false, true, "0", ""),
			engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.0)}, false},
		{"registering", 503, `{"status":"starting","service":"basalt","api_key":true,"startup":{"state":"checking","total":1,"checked":0,"failed":0}}`,
			engine.Readiness{State: engine.StateStarting}, false},
		{"loaded and loading at once is loading", 200, healthBody(true, true, "50", ""),
			engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.5)}, false},
		{"another program with JSON", 200, `{"status":"ok"}`, engine.Readiness{}, true},
		{"another service", 200, `{"service":"llama.cpp","status":"ok"}`, engine.Readiness{}, true},
		{"a page that is not JSON", 200, "<html><body>Welcome</body></html>", engine.Readiness{}, true},
		{"an empty body", 200, "", engine.Readiness{}, true},
		{"a JSON list", 200, "[]", engine.Readiness{}, true},
		{"a not found page", 404, "not found", engine.Readiness{}, true},
		{"a progress above 1", 503, healthBody(false, true, "10", `,"progress":1.5`), engine.Readiness{}, true},
		{"a negative percent", 200, healthBody(false, true, "-5", ""), engine.Readiness{}, true},
		{"a message with control characters", 503, healthBody(false, true, "5", `,"message":"loading\n\u0007 the weights"`),
			engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.05), Detail: "loading   the weights"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readyOf(t, tc.status, tc.body)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("no error, got %+v", got)
				}
				if got != (engine.Readiness{}) {
					t.Errorf("a readiness with an error: %+v", got)
				}
				if !engine.HasCode(err, engine.CodeEngineReply) && tc.status == 200 {
					t.Errorf("error %v has no code %q", err, engine.CodeEngineReply)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tc.want.State || got.Progress != tc.want.Progress || got.ContextLength != tc.want.ContextLength ||
				strings.Join(strings.Fields(got.Detail), " ") != strings.Join(strings.Fields(tc.want.Detail), " ") {
				t.Errorf("readiness = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReadyOfAnotherProgramSaysSo(t *testing.T) {
	_, err := readyOf(t, 200, `{"service":"something","status":"ok"}`)
	if err == nil || !strings.Contains(err.Error(), "another program holds the port") {
		t.Errorf("error = %v, want one that names another program", err)
	}
}

func TestReadyServerThatDoesNotAnswerYet(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // Nothing listens on the port now.
	got, err := New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: url})
	if err != nil || got.State != engine.StateStarting {
		t.Errorf("Ready = %+v, %v; want starting and no error", got, err)
	}
}

// The health route gets no key, so a program that is not Basalt and holds the
// port never gets the key of the engine. The key goes only to the template
// check of a loaded model, and only when the health answer names Basalt.
func TestReadySendsTheKeyOnlyAfterTheServiceIsKnown(t *testing.T) {
	type request struct{ path, auth string }
	tests := []struct {
		name     string
		health   string
		requests int // the requests after the health request, all to the template
	}{
		// The check asks plain and none, and stops there when they render alike.
		{"the service is Basalt", healthBody(true, false, "null", ""), 2},
		{"another service holds the port", `{"status":"ok","service":"other","loaded":true,"loading":false}`, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen []request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen = append(seen, request{r.URL.Path, r.Header.Get("Authorization")})
				mu.Unlock()
				if r.URL.Path == "/health" {
					_, _ = w.Write([]byte(tc.health))
					return
				}
				_, _ = w.Write([]byte(`{"prompt":"same"}`))
			}))
			defer srv.Close()
			_, _ = New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})

			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 1+tc.requests {
				t.Fatalf("%d requests, want %d", len(seen), 1+tc.requests)
			}
			if seen[0].path != "/health" || seen[0].auth != "" {
				t.Errorf("the health request = %+v, want /health with no credentials", seen[0])
			}
			for _, got := range seen[1:] {
				if got.path != "/apply-template" || got.auth != "Bearer "+testKey {
					t.Errorf("a template request = %+v, want /apply-template with the key", got)
				}
			}
		})
	}
}

// switchEngine is a Basalt server with a loaded model. Its template renders
// the prompt for each effort. An effort with no prompt gets a 404.
func switchEngine(prompts map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apply-template" {
			_, _ = w.Write([]byte(healthBody(true, false, "null", "")))
			return
		}
		var req struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		text, ok := prompts[req.ReasoningEffort]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"prompt":"` + text + `"}`))
	})
}

// The thinking switch is part of the readiness, and no answer of the check
// changes the state: a loaded model stays ready.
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
			srv := httptest.NewServer(switchEngine(tc.prompts))
			defer srv.Close()
			got, err := New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
			if err != nil || got.State != engine.StateReady || got.ThinkingOff != tc.want {
				t.Errorf("readiness = %+v, error = %v; want ready with ThinkingOff %v", got, err, tc.want)
			}
		})
	}
}

// A loading model is not checked. The switch is only known in the answer that
// says ready.
func TestReadyDoesNotCheckAModelThatLoads(t *testing.T) {
	var templates atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apply-template" {
			templates.Add(1)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(healthBody(false, true, "40", "")))
	}))
	defer srv.Close()
	got, err := New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
	if err != nil || got.State != engine.StateLoading || got.ThinkingOff {
		t.Errorf("readiness = %+v, error = %v; want loading with no switch", got, err)
	}
	if n := templates.Load(); n != 0 {
		t.Errorf("the check sent %d requests to the template route while the model loads, want none", n)
	}
}

func TestReadyRefusesAnAddressOffLoopback(t *testing.T) {
	if _, err := New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: "http://192.0.2.1:9"}); err == nil {
		t.Error("Ready asked an address that is not loopback")
	}
}

func TestReadyAfterTheCallerGaveUp(t *testing.T) {
	srv := httptest.NewServer(page(200, healthBody(true, false, "null", "")))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := New(Options{}).Ready(ctx, engine.Endpoint{BaseURL: srv.URL}); err == nil {
		t.Errorf("Ready after cancel = %+v, no error", got)
	}
}
