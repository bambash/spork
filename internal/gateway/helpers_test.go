package gateway_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// The strings that no log line and no answer may hold. The credentials are
// the caller's; the marker is in every prompt that a test sends.
const (
	credBearer = "Bearer CALLER-CREDENTIAL-ONE"
	credAPIKey = "CALLER-CREDENTIAL-TWO"
	credCookie = "sid=CALLER-CREDENTIAL-THREE"
	credProxy  = "Basic CALLER-CREDENTIAL-FOUR"
	// promptMarker is part of every prompt of the tests.
	promptMarker = "PROMPT-MARKER-ZEBRA"
	model        = "mirepoix-9b"
)

// logBuffer holds a log and is safe for concurrent writes.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// staticTargets is a list of targets that a test changes.
type staticTargets struct {
	mu   sync.Mutex
	list []gateway.Target
}

func (s *staticTargets) Targets() []gateway.Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]gateway.Target(nil), s.list...)
}

func (s *staticTargets) set(list ...gateway.Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = list
}

// targetOf makes the target of an engine. The served name is first.
func targetOf(id, name string, e *gatewaytest.Engine, key string) gateway.Target {
	return gateway.Target{
		InstanceID: id,
		ModelID:    "org/" + name,
		Names:      []string{name, "org/" + name},
		Endpoint:   engine.Endpoint{BaseURL: e.Server.URL, Key: engine.NewSecret(key)},
	}
}

// rig is a gateway on loopback with its targets and its log.
type rig struct {
	t       *testing.T
	gw      *gateway.Gateway
	targets *staticTargets
	logs    *logBuffer
	// base is the URL of the gateway on 127.0.0.1, and port is its port.
	base string
	port int
	// held says whether the gateway holds [::1] as well.
	held6 bool
	done  chan error
}

// newRig starts a gateway on the loopback addresses with a port that the
// system chooses. A change can adjust the options before it is built. When
// the test ends, the rig checks that no log line holds a secret, a prompt or
// a credential of the caller.
func newRig(t *testing.T, targets []gateway.Target, change ...func(*gateway.Options)) *rig {
	t.Helper()
	r := &rig{t: t, targets: &staticTargets{list: targets}, logs: &logBuffer{}}
	opts := gateway.Options{
		Targets: r.targets,
		Logger:  slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	for _, c := range change {
		c(&opts)
	}
	gw, err := gateway.New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	r.gw = gw
	listeners, err := gateway.Listen("127.0.0.1", 0)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	r.port = listeners[0].Addr().(*net.TCPAddr).Port
	r.held6 = len(listeners) == 2
	r.base = "http://127.0.0.1:" + strconv.Itoa(r.port)
	r.done = make(chan error, 1)
	go func() { r.done <- gw.Serve(listeners) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = gw.Shutdown(ctx)
		if err := <-r.done; err != nil {
			t.Errorf("Serve returned %v", err)
		}
		r.wantCleanLog()
	})
	waitServing(t, r)
	return r
}

// waitServing waits until the gateway answers, so that the allow-list of
// hosts is set.
func waitServing(t *testing.T, r *rig) {
	t.Helper()
	gatewaytest.Eventually(t, "the gateway serves", func() bool {
		resp, err := http.Get(r.base + "/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

// wantCleanLog checks the whole log of the test.
func (r *rig) wantCleanLog() {
	r.t.Helper()
	log := r.logs.String()
	for _, secret := range []string{
		gatewaytest.Key, "CALLER-CREDENTIAL", promptMarker, "Bearer ", "wrong-engine-key",
	} {
		if strings.Contains(log, secret) {
			r.t.Errorf("the log holds %q:\n%s", secret, log)
		}
	}
}

// client sends no request through a proxy and follows no redirect.
var client = &http.Client{
	Transport: &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// chatBody is a chat request with the marker in its prompt.
func chatBody(model string, stream bool, maxTokens int) string {
	b, _ := json.Marshal(map[string]any{
		"model":      model,
		"stream":     stream,
		"max_tokens": maxTokens,
		"messages":   []map[string]string{{"role": "user", "content": "tell me a story " + promptMarker}},
	})
	return string(b)
}

// messagesBody is a request of the Anthropic Messages API.
func messagesBody(model string, stream bool, maxTokens int) string {
	return chatBody(model, stream, maxTokens)
}

// send sends one request. The headers are pairs of a name and a value. A
// request with a body has the content type application/json unless the
// headers say another. The answer is read whole.
func (r *rig) send(method, path, body string, headers ...string) (*http.Response, string) {
	r.t.Helper()
	resp := r.open(context.Background(), method, path, body, headers...)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Fatalf("read the answer to %s %s: %v", method, path, err)
	}
	return resp, string(data)
}

// open sends a request and returns the answer with its body unread.
func (r *rig) open(ctx context.Context, method, path, body string, headers ...string) *http.Response {
	r.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, reader)
	if err != nil {
		r.t.Fatalf("build the request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
			continue
		}
		if headers[i+1] == "" {
			req.Header.Del(headers[i])
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := client.Do(req)
	if err != nil {
		r.t.Fatalf("send %s %s: %v", method, path, err)
	}
	wantNoCORS(r.t, resp.Header)
	return resp
}

func wantNoCORS(t *testing.T, h http.Header) {
	t.Helper()
	for name := range h {
		if strings.HasPrefix(strings.ToLower(name), "access-control-") {
			t.Errorf("the answer carries the CORS header %s", name)
		}
	}
}

// openAIError decodes an error in the shape of the OpenAI API and checks the
// whole shape: the field param is present and null.
func openAIError(t *testing.T, body string) (message, typ, code string) {
	t.Helper()
	var shape struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &shape); err != nil || shape.Error == nil {
		t.Fatalf("the body is not an error of the OpenAI shape: %q", body)
	}
	if string(shape.Error["param"]) != "null" {
		t.Errorf("param = %s, want null", shape.Error["param"])
	}
	get := func(key string) string {
		var s string
		if err := json.Unmarshal(shape.Error[key], &s); err != nil {
			t.Errorf("error.%s is not a text in %q", key, body)
		}
		return s
	}
	return get("message"), get("type"), get("code")
}

// anthropicError decodes an error in the shape of the Anthropic API.
func anthropicError(t *testing.T, body string) (message, typ string) {
	t.Helper()
	var shape struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &shape); err != nil || shape.Type != "error" || shape.Error.Type == "" {
		t.Fatalf("the body is not an error of the Anthropic shape: %q", body)
	}
	return shape.Error.Message, shape.Error.Type
}

// readEvent reads the lines of one server-sent event, up to its blank line.
func readEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	type result struct {
		text string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		var event strings.Builder
		for {
			line, err := r.ReadString('\n')
			event.WriteString(line)
			if err != nil {
				got <- result{event.String(), err}
				return
			}
			if line == "\n" {
				got <- result{event.String(), nil}
				return
			}
		}
	}()
	select {
	case res := <-got:
		if res.err != nil {
			t.Fatalf("read an event: %v (read so far: %q)", res.err, res.text)
		}
		return res.text
	case <-time.After(10 * time.Second):
		t.Fatal("no event arrived in 10 seconds")
		return ""
	}
}
