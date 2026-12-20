package basalt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func readyOf(t *testing.T, status int, body string) (engine.Readiness, error) {
	t.Helper()
	srv := httptest.NewServer(page(status, body))
	defer srv.Close()
	return New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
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

// The route needs no key. Ready sends none, so a program that is not Basalt
// and holds the port never gets the key of the engine.
func TestReadySendsNoKey(t *testing.T) {
	var mu sync.Mutex
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		_, _ = w.Write([]byte(healthBody(true, false, "null", "")))
	}))
	defer srv.Close()
	if _, err := New(Options{}).Ready(context.Background(), engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(headers) != 1 {
		t.Fatalf("%d requests", len(headers))
	}
	for name, values := range headers[0] {
		if strings.Contains(strings.Join(values, ""), testKey) {
			t.Errorf("the header %s carries the key", name)
		}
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
