package fake

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// testKey is the engine key of the tests. It is not a real key.
const testKey = "fake-test-key-not-a-real-one-0123456789"

// testModel is the served name of the tests.
const testModel = "mirepoix-9b"

// testLifetime is the maximum lifetime of every engine that a test starts. A
// test takes far less time. When the test program is killed, an engine
// process that it left behind ends by itself after this time.
const testLifetime = 2 * time.Minute

// testLoad is the load time of the servers of the tests. The clock of a
// test moves only when the test or the server moves it, so the load takes
// no real time.
const testLoad = 10 * time.Second

func testStart() time.Time { return time.Date(2026, time.March, 4, 5, 6, 7, 0, time.UTC) }

// newServer returns a fake engine that has just started, on a manual clock.
func newServer(t *testing.T, change func(c *Config)) (*Server, *ManualClock) {
	t.Helper()
	clock := NewManualClock(testStart())
	cfg := Config{
		Model:         testModel,
		ContextLength: 4096,
		Key:           engine.NewSecret(testKey),
		LoadTime:      testLoad,
		Speed:         50,
		Clock:         clock,
	}
	if change != nil {
		change(&cfg)
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(srv.Close)
	return srv, clock
}

// readyServer returns a fake engine whose load is done.
func readyServer(t *testing.T, change func(c *Config)) (*Server, *ManualClock) {
	t.Helper()
	srv, clock := newServer(t, change)
	clock.Advance(srv.load)
	return srv, clock
}

// listen puts a fake engine behind a real HTTP server on loopback, on a
// port that the system chooses.
func listen(t *testing.T, srv *Server) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts
}

// call sends one request to a handler with no network, and returns the
// whole answer. A body that is not a string is sent as JSON. The headers
// are pairs of a name and a value.
func call(t *testing.T, h http.Handler, method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bodyReader(t, body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// ask is call with the key of the tests as a bearer token.
func ask(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, h, method, path, body, "Authorization", "Bearer "+testKey)
}

func bodyReader(t *testing.T, body any) io.Reader {
	t.Helper()
	switch b := body.(type) {
	case nil:
		return http.NoBody
	case string:
		return strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("write a request body: %v", err)
		}
		return bytes.NewReader(data)
	}
}

// post sends a JSON request over the network with the key of the tests. The
// caller closes the body of the answer.
func post(t *testing.T, ts *httptest.Server, path string, body any) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+path, bodyReader(t, body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testKey)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// into reads JSON into a new value of the type T.
func into[T any](t *testing.T, data []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("the answer is not the JSON that the test expects: %v\n%s", err, data)
	}
	return v
}

// sseEvent is one server-sent event.
type sseEvent struct{ name, data string }

// readEvents reads server-sent events until the stream ends.
func readEvents(r io.Reader) ([]sseEvent, error) {
	var out []sseEvent
	var cur sseEvent
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		line := lines.Text()
		switch {
		case line == "":
			if cur != (sseEvent{}) {
				out = append(out, cur)
				cur = sseEvent{}
			}
		case strings.HasPrefix(line, "event: "):
			cur.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		}
	}
	return out, lines.Err()
}

// stream posts a request over the network and returns the events of the
// answer. It fails the test when the answer is not a complete event stream.
func stream(t *testing.T, ts *httptest.Server, path string, body any) []sseEvent {
	t.Helper()
	resp := post(t, ts, path, body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s: status %d: %s", path, resp.StatusCode, data)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("POST %s: content type = %q, want an event stream", path, got)
	}
	events, err := readEvents(resp.Body)
	if err != nil {
		t.Fatalf("POST %s: read the stream: %v", path, err)
	}
	return events
}

// The shapes of the answers, as a client reads them. The tests have their
// own types, so a wrong name of a field in the server fails a test.

type wireUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

type wireChoice struct {
	Index   int `json:"index"`
	Message *struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"message"`
	Delta *struct {
		Role    string  `json:"role"`
		Content *string `json:"content"`
	} `json:"delta"`
	Text         *string `json:"text"`
	FinishReason *string `json:"finish_reason"`
}

type wireOpenAI struct {
	ID             string          `json:"id"`
	Object         string          `json:"object"`
	Created        int64           `json:"created"`
	Model          string          `json:"model"`
	Choices        []wireChoice    `json:"choices"`
	Usage          json.RawMessage `json:"usage"`
	PromptProgress *wireProgress   `json:"prompt_progress"`
}

// wireProgress is the "prompt_progress" of a report of the prompt.
type wireProgress struct {
	Total     int `json:"total"`
	Cache     int `json:"cache"`
	Processed int `json:"processed"`
	TimeMS    int `json:"time_ms"`
}

// usage returns the usage of an answer, or nil when it has none or null.
func (w wireOpenAI) usage(t *testing.T) *wireUsage {
	t.Helper()
	if len(w.Usage) == 0 || string(w.Usage) == "null" {
		return nil
	}
	u := into[wireUsage](t, w.Usage)
	return &u
}

type wireOpenAIError struct {
	Error struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Code    *string `json:"code"`
	} `json:"error"`
}

type wireAnthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type wireMessage struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Role    string `json:"role"`
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason   *string            `json:"stop_reason"`
	StopSequence *string            `json:"stop_sequence"`
	Usage        wireAnthropicUsage `json:"usage"`
}

type wireAnthropicError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"request_id"`
}

// logSink collects the log of a fake engine process. Several goroutines can
// use it.
type logSink struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logSink) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// eventually waits until ok returns true. It fails the test after thirty
// seconds, which is far longer than any step of a test takes.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out while waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// chat is a chat request with one user message.
func chat(prompt string, more map[string]any) map[string]any {
	req := map[string]any{
		"model":    "any-name",
		"messages": []map[string]any{{"role": "user", "content": prompt}},
	}
	for k, v := range more {
		req[k] = v
	}
	return req
}

// message is a request of the Messages API with one user message.
func message(prompt string, more map[string]any) map[string]any {
	req := chat(prompt, more)
	if _, ok := req["max_tokens"]; !ok {
		req["max_tokens"] = 1024
	}
	return req
}
