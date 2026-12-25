package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
	"github.com/bambash/spork/internal/usage"
)

// usageMarker is a text in the prompt of each request. It must not reach
// the request log, the history files or the API.
const usageMarker = "PROMPT-MARKER-QUINCE"

// usageCredential is a caller's credential. It must not reach them either.
const usageCredential = "Bearer CALLER-CREDENTIAL-USAGE"

// fixedClock is a clock that does not move.
type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

func (c fixedClock) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// usageTargets lists one ready instance.
type usageTargets struct{ list []gateway.Target }

func (u usageTargets) Targets() []gateway.Target { return u.list }

// usageInstances names the instance of each request.
type usageInstances struct{}

func (usageInstances) Get(id string) (apitypes.Instance, bool) {
	return apitypes.Instance{ID: id, ServedName: "mirepoix-9b", Engine: "fake"}, true
}

// quinceBody is a request with the marker prompt. The stream of a chat asks
// for its usage object.
func quinceBody(stream, includeUsage bool) string {
	body := map[string]any{
		"model":      "mirepoix-9b",
		"stream":     stream,
		"max_tokens": 20,
		"messages":   []map[string]string{{"role": "user", "content": "tell me a story " + usageMarker}},
	}
	if includeUsage {
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// TestUsageKeepsNoTextOfARequest is the privacy check end to end: a prompt
// and a credential go in, and a reply goes out. None of the three may be in
// the request log, the history files or the API.
func TestUsageKeepsNoTextOfARequest(t *testing.T) {
	now := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	clock := fixedClock{at: now}

	engineSrv := gatewaytest.NewEngine(t, "mirepoix-9b", gatewaytest.Key)
	engineSrv.Clock.Free()

	dir := t.TempDir()
	rec, err := usage.New(usage.Options{
		Dir:           dir,
		Enabled:       true,
		RetentionDays: 400,
		Now:           func() time.Time { return now },
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("build the recorder: %v", err)
	}

	targets := usageTargets{list: []gateway.Target{{
		InstanceID: "inst-1",
		ModelID:    "lib/mirepoix-9b",
		Names:      []string{"mirepoix-9b"},
		Endpoint:   engine.Endpoint{BaseURL: engineSrv.Server.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}}}
	logs := &bytes.Buffer{}
	gw, err := gateway.New(gateway.Options{
		Targets:  targets,
		Observer: usageObserver{rec: rec, instances: usageInstances{}},
		Clock:    clock,
		Logger:   slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("build the gateway: %v", err)
	}
	t.Cleanup(func() { _ = gw.Shutdown(context.Background()) })

	requests := []struct {
		path string
		body string
	}{
		{"/v1/chat/completions", quinceBody(false, false)},
		{"/v1/chat/completions", quinceBody(true, true)},
		{"/v1/messages", quinceBody(false, false)},
		{"/v1/messages", quinceBody(true, false)},
	}
	var content string
	for i, r := range requests {
		req := httptest.NewRequest(http.MethodPost, "http://workbench.invalid"+r.path, strings.NewReader(r.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", usageCredential)
		rw := httptest.NewRecorder()
		gw.Internal().ServeHTTP(rw, req)
		if rw.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d: %s", i, rw.Code, rw.Body)
		}
		if i == 0 {
			var reply struct {
				Choices []struct {
					Message struct {
						Content string `json:"content"`
					} `json:"message"`
				} `json:"choices"`
			}
			if err := json.Unmarshal(rw.Body.Bytes(), &reply); err != nil || len(reply.Choices) == 0 {
				t.Fatalf("decode the reply: %v", err)
			}
			content = reply.Choices[0].Message.Content
		}
	}
	if len(content) < 10 {
		t.Fatalf("the reply has %d characters, want at least 10 for the check", len(content))
	}
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var text strings.Builder
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no history file was written")
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text.Write(data)
	}
	logJSON, err := json.Marshal(rec.Requests())
	if err != nil {
		t.Fatal(err)
	}
	history, err := rec.History(now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	historyJSON, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	text.Write(logJSON)
	text.Write(historyJSON)
	text.WriteString(logs.String())

	all := text.String()
	for _, secret := range []string{usageMarker, "CALLER-CREDENTIAL-USAGE", gatewaytest.Key, content} {
		if strings.Contains(all, secret) {
			t.Errorf("the history, the log or the API holds %q", secret)
		}
	}
	if !strings.Contains(all, `"model":"mirepoix-9b"`) {
		t.Error("the scan did not read the model name, so the check proves nothing")
	}
	if n := len(rec.Requests().Requests); n != 4 {
		t.Errorf("requests in the log = %d, want 4", n)
	}
}

// TestUsageObserverKeepsTheFirstTokenOfAToolCall passes a finished request
// through the usage observer of the daemon. A stream whose first token is a
// tool call keeps its first-token time and has no speed in the request log. A
// stream without the mark has both (D1544).
func TestUsageObserverKeepsTheFirstTokenOfAToolCall(t *testing.T) {
	now := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		toolFirst bool
		wantSpeed bool
	}{
		{"a tool call first", true, false},
		{"a reply with text first", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := usage.New(usage.Options{
				Dir:           t.TempDir(),
				Enabled:       true,
				RetentionDays: 400,
				Requests:      10,
				Now:           func() time.Time { return now },
				Logger:        slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatalf("build the recorder: %v", err)
			}
			obs := usageObserver{rec: rec, instances: usageInstances{}}
			obs.Observe(gateway.Finished{
				Start:         now,
				InstanceID:    "inst-1",
				Route:         "/v1/chat/completions",
				Status:        http.StatusOK,
				Stream:        true,
				FirstByte:     3 * time.Second,
				Total:         5 * time.Second,
				Tokens:        gateway.TokenCounts{Known: true, Prompt: 40, Output: 11},
				ToolCallFirst: tc.toolFirst,
			})

			got := rec.Requests().Requests
			if len(got) != 1 {
				t.Fatalf("request log has %d entries, want 1", len(got))
			}
			row := got[0]
			if row.FirstTokenSeconds == nil || *row.FirstTokenSeconds != 3 {
				t.Errorf("first token = %v, want 3 seconds", row.FirstTokenSeconds)
			}
			switch {
			case tc.wantSpeed && (row.DecodeTokensPerSecond == nil || *row.DecodeTokensPerSecond != 5):
				t.Errorf("speed = %v, want 5 tokens a second", row.DecodeTokensPerSecond)
			case !tc.wantSpeed && row.DecodeTokensPerSecond != nil:
				t.Errorf("speed = %v, want none for a tool call first", *row.DecodeTokensPerSecond)
			}
		})
	}
}

// TestUsageKeepsTheKeyIDAndNotItsValue sends requests over a real listener,
// with two keys that have one name and with no key. The request log keeps the
// ID of each key, and no value of a key reaches the log, the files or the API.
func TestUsageKeepsTheKeyIDAndNotItsValue(t *testing.T) {
	now := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	clock := fixedClock{at: now}

	engineSrv := gatewaytest.NewEngine(t, "mirepoix-9b", gatewaytest.Key)
	engineSrv.Clock.Free()

	keys := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)})
	first, firstValue, err := keys.Create("team-key", gateway.ScopeInference)
	if err != nil {
		t.Fatalf("create the first key: %v", err)
	}
	second, secondValue, err := keys.Create("team-key", gateway.ScopeInference)
	if err != nil {
		t.Fatalf("create the second key: %v", err)
	}

	dir := t.TempDir()
	rec, err := usage.New(usage.Options{
		Dir:           dir,
		Enabled:       true,
		RetentionDays: 400,
		Now:           func() time.Time { return now },
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("build the recorder: %v", err)
	}

	targets := usageTargets{list: []gateway.Target{{
		InstanceID: "inst-1",
		ModelID:    "lib/mirepoix-9b",
		Names:      []string{"mirepoix-9b"},
		Endpoint:   engine.Endpoint{BaseURL: engineSrv.Server.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}}}
	var logs syncBuffer
	gw, err := gateway.New(gateway.Options{
		Targets:  targets,
		Keys:     keys,
		Observer: usageObserver{rec: rec, instances: usageInstances{}},
		Clock:    clock,
		Logger:   slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("build the gateway: %v", err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- gw.Serve([]net.Listener{l}) }()

	client := &http.Client{Timeout: 30 * time.Second}
	for _, value := range []string{firstValue, secondValue} {
		req, err := http.NewRequest(http.MethodPost, "http://"+l.Addr().String()+"/v1/chat/completions",
			strings.NewReader(quinceBody(false, false)))
		if err != nil {
			t.Fatalf("build the request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+value)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("send the request: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	}

	// A request without a key comes from the workbench, which is not a caller.
	rw := httptest.NewRecorder()
	gw.Internal().ServeHTTP(rw, httptest.NewRequest(http.MethodPost, "http://workbench.invalid/v1/chat/completions",
		strings.NewReader(quinceBody(false, false))))
	if rw.Code != http.StatusOK {
		t.Fatalf("request without a key: status = %d: %s", rw.Code, rw.Body)
	}

	// Shutdown waits for the handlers, so each record exists after it.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := gw.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("shut down the gateway: %v", err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("serve: %v", err)
	}
	if err := rec.Close(shutdownCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	logged := rec.Requests().Requests
	if len(logged) != 3 {
		t.Fatalf("requests in the log = %d, want 3", len(logged))
	}
	counts := map[string]int{}
	for _, r := range logged {
		counts[r.KeyID]++
	}
	if counts[first.ID] != 1 || counts[second.ID] != 1 || counts[""] != 1 {
		t.Errorf("key IDs in the log = %v, want one each of %q, %q and empty", counts, first.ID, second.ID)
	}
	if first.ID == second.ID {
		t.Errorf("two keys have the same ID %q", first.ID)
	}

	var text strings.Builder
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no history file was written, so the scan read no file")
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text.Write(data)
	}
	logJSON, err := json.Marshal(logged)
	if err != nil {
		t.Fatal(err)
	}
	history, err := rec.History(now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	historyJSON, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	text.Write(logJSON)
	text.Write(historyJSON)
	gatewayLog := logs.String()
	if gatewayLog == "" {
		t.Fatal("the gateway log is empty, so the scan read no gateway log")
	}
	text.WriteString(gatewayLog)

	all := text.String()
	for _, secret := range []string{
		firstValue, secondValue,
		strings.TrimPrefix(firstValue, gateway.KeyPrefix),
		strings.TrimPrefix(secondValue, gateway.KeyPrefix),
	} {
		if strings.Contains(all, secret) {
			t.Errorf("the history, the log or the API holds a value of a key")
		}
	}
	// The scan must see the IDs, or it proves nothing.
	if !strings.Contains(all, first.ID) || !strings.Contains(all, second.ID) {
		t.Error("the scan did not read the key IDs, so the check proves nothing")
	}
	// The history names each key by its ID, so the two keys with one name stay
	// apart, and the name is left out of the files.
	if len(history.Keys) != 3 {
		t.Errorf("keys in the history = %d rows, want 3: two keys and the requests without a key", len(history.Keys))
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "team-key") {
			t.Errorf("%s holds the key name", e.Name())
		}
	}
}
