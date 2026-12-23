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

// TestReadFault reads the lines that Basalt writes for a failure inside a
// request, and the lines that look alike but tell of no failure.
func TestReadFault(t *testing.T) {
	const restarts = " (the next request restarts it, log logs/engine.log)"
	cases := []struct {
		name string
		line string
		want engine.FaultSign
	}{
		{"an engine error that the engine may survive",
			"[server] error: engine reported mistral5: mistral5 stream_step: an illegal memory access was encountered",
			engine.FaultSign{Kind: engine.FaultSuspected,
				Reason: "mistral5: mistral5 stream_step: an illegal memory access was encountered"}},
		{"the engine ended, and the next request starts it",
			"[server] warning: the engine exited (code 1) after it reported: mistral5: mistral5 prompt bf16: cuBLAS status 14" + restarts,
			engine.FaultSign{Kind: engine.FaultEnded, Reason: "mistral5: mistral5 prompt bf16: cuBLAS status 14"}},
		{"the engine ended, and a request restarts it now",
			"[server] warning: the engine exited (code 1) after it reported: mistral5: mistral5 prompt bf16: cuBLAS status 14, restarting it, log logs/engine.log",
			engine.FaultSign{Kind: engine.FaultRestarting, Reason: "mistral5: mistral5 prompt bf16: cuBLAS status 14"}},
		{"the engine runs again",
			"[server] engine running again",
			engine.FaultSign{Kind: engine.FaultOver}},
		{"an ended engine whose text holds a path keeps no text",
			"[server] warning: the engine exited (code 1) after it reported: model /srv/models/x: boom" + restarts,
			engine.FaultSign{Kind: engine.FaultEnded}},
		{"an error of a model that did not load says nothing",
			"[server] error: m did not load: x", engine.FaultSign{}},
		{"a line of another part of the server says nothing",
			"[server] restarting the vision encoder", engine.FaultSign{}},
		{"the marks in a line that is not a warning say nothing",
			"[server] info: the engine exited (code 1) after it reported: x" + restarts, engine.FaultSign{}},
		{"an empty line says nothing", "", engine.FaultSign{}},
	}
	// An error that the request caused is no sign of a fault, whatever the
	// text after it.
	for _, start := range requestErrors() {
		cases = append(cases, struct {
			name string
			line string
			want engine.FaultSign
		}{"a request error: " + start,
			"[server] error: engine reported " + start + "7 tokens are too many", engine.FaultSign{}})
	}

	a := New(Options{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := a.ReadFault(tc.line)
			if got != tc.want {
				t.Errorf("ReadFault(%q) = %+v, want %+v", tc.line, got, tc.want)
			}
			if strings.Contains(got.Reason, "log") {
				t.Errorf("the reason %q holds the log path", got.Reason)
			}
		})
	}
}

// TestHealth reads the state of Basalt with GET /health. The request carries
// no key, and an answer that is not Basalt, or none at all, is an error.
func TestHealth(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   engine.State
	}{
		{"loaded", 200, healthBody(true, false, "null", ""), engine.StateReady},
		{"loading", 503, healthBody(false, true, "37", ""), engine.StateLoading},
		{"the server has no model, after a failure", 200, healthBody(false, false, "null", ""), engine.StateStarting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var auth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth = r.Header.Get("Authorization")
				page(tc.status, tc.body).ServeHTTP(w, r)
			}))
			defer srv.Close()
			got, err := New(Options{}).Health(context.Background(),
				engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(testKey)})
			if err != nil {
				t.Fatalf("Health: %v", err)
			}
			if got != tc.want {
				t.Errorf("Health = %q, want %q", got, tc.want)
			}
			if auth != "" {
				t.Errorf("the request carried an Authorization header: the health route takes no key")
			}
		})
	}

	t.Run("another service on the port", func(t *testing.T) {
		srv := httptest.NewServer(page(200, `{"service":"other","loaded":true,"loading":false}`))
		defer srv.Close()
		if _, err := New(Options{}).Health(context.Background(), engine.Endpoint{BaseURL: srv.URL}); err == nil {
			t.Error("Health accepted an answer that is not from Basalt")
		}
	})

	t.Run("no answer", func(t *testing.T) {
		srv := httptest.NewServer(page(200, healthBody(true, false, "null", "")))
		url := srv.URL
		srv.Close()
		_, err := New(Options{}).Health(context.Background(), engine.Endpoint{BaseURL: url})
		if !errors.Is(err, engine.ErrNoAnswer) {
			t.Errorf("Health error = %v, want one that wraps engine.ErrNoAnswer", err)
		}
	})
}
