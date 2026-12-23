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

// measuredPath is an invented log path. The lines of a real engine hold the
// full path of its log, and the reader must keep none of it.
const measuredPath = "/home/pat/spork/logs/engine.log"

// The lines that a failure inside a request wrote on a measured machine.
const (
	measuredError   = "[server] error: engine reported mistral5: mistral5 stream_step: an illegal memory access was encountered"
	measuredStopped = "[server] warning: the engine stopped unexpectedly (exit code 1): the engine exited (code 1) after it reported: mistral5: mistral5 stream_step: an illegal memory access was encountered (the next request restarts it, log " + measuredPath + ")"
	measuredRestart = "[server] warning: the engine exited (code 1) after it reported: mistral5: mistral5 stream_step: an illegal memory access was encountered, restarting it, log " + measuredPath
	measuredServe   = "12-23 10:04:59 basalt serve: error: mistral5: mistral5 stream_step: an illegal memory access was encountered"
	measuredDone    = "[server] s1 done  pp=291342/0c  tg=0  end=error"
	measuredLoaded  = "[server] loaded   43.3GiB 17.8s  cuda0=4.3GiB ram=39.0GiB"
	measuredPlaced  = "[server] placed   ram 39.1GiB 13.0s"
	measuredWeights = "[server] weights  loaded, ctx=1048576 images=off"
)

// measuredReason is the text that the reader keeps of a measured failure.
const measuredReason = "mistral5: mistral5 stream_step: an illegal memory access was encountered"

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
		{"a request that puts a restart mark in its own tool type says nothing",
			"[server] warning: /v1/responses ignores hosted tools x after it reported: any words, restarting it",
			engine.FaultSign{}},
		{"a request that puts a stop mark in its own tool type says nothing",
			"[server] warning: /v1/responses ignores hosted tools x after it reported: any words (the next request restarts it",
			engine.FaultSign{}},
		{"a warning with a prefix in its middle says nothing",
			"[server] info: [server] warning: the engine exited (code 1) after it reported: mistral5: x, restarting it, log " + measuredPath,
			engine.FaultSign{}},
		{"a stamped warning with the marks says nothing",
			"12-23 10:04:59 [server] warning: the engine exited (code 1) after it reported: mistral5: x, restarting it, log " + measuredPath,
			engine.FaultSign{}},
		{"a serve error with a prefix in its middle says nothing",
			"12-23 10:04:59 info: basalt serve: error: mistral5: x",
			engine.FaultSign{}},
		{"an engine error with a prefix in its middle says nothing",
			"x [server] error: engine reported mistral5: x",
			engine.FaultSign{}},
		{"a serve error with a stamp and a request error says nothing",
			"12-23 10:04:59 basalt serve: error: prompt (7 tokens) is too long",
			engine.FaultSign{}},
		{"a measured error line, alone", measuredError,
			engine.FaultSign{Kind: engine.FaultSuspected, Reason: measuredReason}},
		{"a measured stop line", measuredStopped,
			engine.FaultSign{Kind: engine.FaultEnded, Reason: measuredReason}},
		{"a measured restart line", measuredRestart,
			engine.FaultSign{Kind: engine.FaultRestarting, Reason: measuredReason}},
		{"a measured error line of the serve process", measuredServe,
			engine.FaultSign{Kind: engine.FaultSuspected, Reason: measuredReason}},
		{"a measured request end with an error says nothing alone", measuredDone, engine.FaultSign{}},
		// The reader cannot tell an engine error that quotes plain words of a
		// request from one that quotes none. Such a text is kept as the reason
		// of a suspicion, which never counts as a fault alone.
		{"an engine error that quotes plain words of a request is a suspicion with them",
			"[server] error: engine reported mistral5: quoted any words",
			engine.FaultSign{Kind: engine.FaultSuspected, Reason: "mistral5: quoted any words"}},
		{"a measured load line does not start a fault", measuredLoaded, engine.FaultSign{}},
		{"a measured placement line does not start a fault", measuredPlaced, engine.FaultSign{}},
		{"a measured weights line does not start a fault", measuredWeights, engine.FaultSign{}},
	}
	// An error that the request caused is no sign of a fault, whatever the
	// text after it.
	for _, start := range engine.RefusalStarts() {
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
			if strings.Contains(got.Reason, "log") || strings.ContainsAny(got.Reason, "/\\") || strings.Contains(got.Reason, "pat") {
				t.Errorf("the reason %q holds a part of the log path", got.Reason)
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

// TestAFailureGroupReadsInOrder reads the lines that one failure wrote, in
// the order of the log. The error line is a suspicion, and the two warnings
// are the signs that the engine ended. The reader gives one sign per line.
// The fleet counts the group as one failure, because the second sign comes
// while the first one holds.
func TestAFailureGroupReadsInOrder(t *testing.T) {
	a := New(Options{})
	group := []string{measuredError, measuredDone, measuredStopped, measuredRestart, measuredLoaded, measuredPlaced, measuredWeights}
	want := []engine.FaultKind{
		engine.FaultSuspected, engine.FaultNone, engine.FaultEnded, engine.FaultRestarting,
		engine.FaultNone, engine.FaultNone, engine.FaultNone,
	}
	for i, line := range group {
		if got := a.ReadFault(line).Kind; got != want[i] {
			t.Errorf("line %d: kind = %d, want %d", i, got, want[i])
		}
	}
}

// TestTheErrorLineAloneIsOnlyASuspicion reads the error line when no warning
// follows it. Such an error can be one that the engine survives, so the
// sign never says that the engine ended.
func TestTheErrorLineAloneIsOnlyASuspicion(t *testing.T) {
	got := New(Options{}).ReadFault(measuredError)
	if got.Kind != engine.FaultSuspected {
		t.Errorf("kind = %d, want FaultSuspected", got.Kind)
	}
	if got.Kind == engine.FaultEnded || got.Kind == engine.FaultRestarting {
		t.Error("the error line alone reads as an ended engine")
	}
}
