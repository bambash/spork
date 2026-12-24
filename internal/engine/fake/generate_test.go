package fake

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// realServer returns a fake engine on the real clock that is ready at once,
// behind a real HTTP server. It writes slowly, so a reply takes seconds and
// a test has time to interrupt it. No test waits for a whole reply.
func realServer(t *testing.T, change func(c *Config)) (*Server, *httptest.Server) {
	t.Helper()
	cfg := Config{Model: testModel, Key: engine.NewSecret(testKey), Speed: 5}
	if change != nil {
		change(&cfg)
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(func() {
		// The HTTP server waits for its requests, so they must end first.
		srv.Close()
		ts.Close()
	})
	return srv, ts
}

// open starts a streamed chat and returns the answer after its first two
// events: the one that opens the message and the first token. The request
// then holds a slot of the engine and has written a token.
func open(ctx context.Context, t *testing.T, ts *httptest.Server, prompt string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/chat/completions",
		bodyReader(t, chat(prompt, map[string]any{"stream": true})))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testKey)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("start a stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("start a stream: status %d", resp.StatusCode)
	}
	// Read byte by byte, so nothing of the stream is taken from the caller.
	var line []byte
	one := make([]byte, 1)
	for events := 0; events < 2; {
		if _, err := io.ReadFull(resp.Body, one); err != nil {
			resp.Body.Close()
			t.Fatalf("read the start of the stream: %v", err)
		}
		if one[0] != '\n' {
			line = append(line, one[0])
			continue
		}
		if strings.HasPrefix(string(line), "data: ") {
			events++
		}
		line = line[:0]
	}
	return resp
}

func TestTheEngineStopsWritingWhenTheClientGoesAway(t *testing.T) {
	srv, ts := realServer(t, nil)
	const prompt = "a long story please"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	resp := open(ctx, t, ts, prompt)
	if st := srv.Stats(); st.Running != 1 {
		t.Errorf("a running stream: %+v, want one running request", st)
	}
	// The client goes away in the middle of the reply.
	cancel()
	resp.Body.Close()

	eventually(t, "the engine to stop the request", func() bool {
		st := srv.Stats()
		return st.Running == 0 && st.Cancelled == 1
	})
	st := srv.Stats()
	if whole := int64(len(NewReply(prompt, 0).Tokens)); st.GeneratedTokens >= whole {
		t.Errorf("the engine wrote %d tokens of %d for a client that went away", st.GeneratedTokens, whole)
	}
	if st.Requests != 1 || st.PromptTokens == 0 {
		t.Errorf("the part of the reply that was written is not counted: %+v", st)
	}
}

func TestCloseStopsARunningStream(t *testing.T) {
	srv, ts := realServer(t, nil)
	resp := open(t.Context(), t, ts, "another long story")
	defer resp.Body.Close()

	srv.Close()
	// The stream ends, and not with the mark of a complete reply.
	events, _ := readEvents(resp.Body)
	for _, ev := range events {
		if ev.data == "[DONE]" {
			t.Error("the stream of a stopped engine ended with [DONE]")
		}
	}
	eventually(t, "the engine to stop the request", func() bool {
		st := srv.Stats()
		return st.Running == 0 && st.Cancelled == 1
	})

	// A stopped engine starts no new reply.
	later := post(t, ts, "/v1/chat/completions", chat("too late", nil))
	defer later.Body.Close()
	if later.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a request after the stop: status %d, want 503", later.StatusCode)
	}
}

func TestCloseAnswersAWholeReplyWithARefusal(t *testing.T) {
	srv, ts := realServer(t, nil)
	status := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/v1/messages",
			strings.NewReader(`{"max_tokens":512,"messages":[{"role":"user","content":"a whole reply"}]}`))
		if err != nil {
			status <- -1
			return
		}
		req.Header.Set("x-api-key", testKey)
		resp, err := ts.Client().Do(req)
		if err != nil {
			status <- -1
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()

	eventually(t, "the request to start", func() bool { return srv.Stats().Running == 1 })
	srv.Close()
	if got := <-status; got != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 for a reply that the stop cut", got)
	}
}

func TestRequestsWaitForASlot(t *testing.T) {
	srv, ts := realServer(t, func(c *Config) { c.Slots = 1 })
	first := open(t.Context(), t, ts, "the first request")
	defer first.Body.Close()

	// The second request waits, because the engine has one slot.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/chat/completions",
			strings.NewReader(`{"messages":[{"role":"user","content":"the second request"}]}`))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+testKey)
		if resp, err := ts.Client().Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	eventually(t, "the second request to wait", func() bool {
		st := srv.Stats()
		return st.Running == 1 && st.Waiting == 1
	})

	// The adapter reads both numbers from the metrics page.
	adapter := New(AdapterOptions{Executable: t.TempDir(), HTTP: ts.Client()})
	m, err := adapter.Metrics(t.Context(), engine.Endpoint{BaseURL: ts.URL, Key: engine.NewSecret(testKey)})
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if m.RequestsRunning != engine.Known(int64(1)) || m.RequestsWaiting != engine.Known(int64(1)) {
		t.Errorf("metrics = %+v, want one running request and one waiting", m)
	}

	// A client that goes away while it waits leaves the queue.
	cancel()
	<-done
	eventually(t, "the second request to leave the queue", func() bool {
		st := srv.Stats()
		return st.Waiting == 0 && st.Cancelled == 1
	})
	if st := srv.Stats(); st.Running != 1 {
		t.Errorf("the first request did not keep its slot: %+v", st)
	}
}

// TestCloseDuringThePromptEndsAReportedStream checks that a server that
// closes while it reads the prompt ends a stream with reports without the
// end marker and without an error object: the stream has already begun.
func TestCloseDuringThePromptEndsAReportedStream(t *testing.T) {
	srv, ts := realServer(t, func(c *Config) {
		c.PromptProgress = true
		c.PromptSpeed = 20
	})
	prompt := strings.Repeat("alpha beta gamma ", 430)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/v1/chat/completions",
		bodyReader(t, chat(prompt, map[string]any{"stream": true, "return_progress": true})))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testKey)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("start a stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start a stream: status %d", resp.StatusCode)
	}

	// Read until the first report, which the engine sends while it reads.
	lines := bufio.NewScanner(resp.Body)
	var seen []string
	for lines.Scan() {
		seen = append(seen, lines.Text())
		if strings.Contains(lines.Text(), "prompt_progress") {
			break
		}
	}
	if len(seen) == 0 || !strings.Contains(seen[len(seen)-1], "prompt_progress") {
		t.Fatalf("no report before the end of the stream: %q", seen)
	}

	srv.Close()
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the rest of the stream: %v", err)
	}
	if strings.Contains(string(rest), "[DONE]") || strings.Contains(string(rest), `"error"`) {
		t.Errorf("the rest of the stream = %q, want neither the end marker nor an error", rest)
	}
}

// readOneEvent reads the lines of the first event of a stream, up to its blank
// line.
func readOneEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var event strings.Builder
	for {
		line, err := r.ReadString('\n')
		event.WriteString(line)
		if err != nil {
			t.Fatalf("read the first event: %v (read so far: %q)", err, event.String())
		}
		if line == "\n" && strings.Contains(event.String(), "data:") {
			return event.String()
		}
	}
}

// TestAStreamOpensBeforeThePrompt checks that with Config.OpenFirst a stream
// sends its first event before the engine reads the prompt. The prompt here
// takes about a minute, so the first event must arrive long before the end,
// and the rest of the stream, after the close, holds no text and no end.
func TestAStreamOpensBeforeThePrompt(t *testing.T) {
	prompt := strings.Repeat("alpha beta gamma ", 430)
	cases := []struct {
		name, path, opening string
		body                map[string]any
	}{
		{"chat", "/v1/chat/completions", `"role":"assistant"`, chat(prompt, map[string]any{"stream": true})},
		{"messages", "/v1/messages", "message_start", message(prompt, map[string]any{"stream": true})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, ts := realServer(t, func(c *Config) {
				c.OpenFirst = true
				c.PromptSpeed = 20
			})
			// A guard, not a wait: the first event is written before the prompt
			// is read, so it comes at once. A fault cancels the request instead of
			// hanging the test.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			guard := time.AfterFunc(10*time.Second, cancel)
			defer guard.Stop()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+tc.path, bodyReader(t, tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+testKey)
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("start a stream: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("start a stream: status %d", resp.StatusCode)
			}

			r := bufio.NewReader(resp.Body)
			if first := readOneEvent(t, r); !strings.Contains(first, tc.opening) {
				t.Fatalf("the first event = %q, want the opening event %s", first, tc.opening)
			}
			srv.Close()
			rest, err := io.ReadAll(r)
			if err != nil {
				t.Fatalf("read the rest of the stream: %v", err)
			}
			// The opening events of the Messages API also hold the start of its
			// text block, so the check is for text, the end and an error.
			for _, marker := range []string{"choices", "content_block_delta", "message_delta", "message_stop", "[DONE]", "error"} {
				if strings.Contains(string(rest), marker) {
					t.Errorf("the rest of the stream = %q, want no %s after the close", rest, marker)
				}
			}
		})
	}
}

// TestOpenFirstChangesNoTime checks that an opening event before the prompt
// adds no time and no second opening event: the reply takes the prompt time
// and the tokens, as without the option.
func TestOpenFirstChangesNoTime(t *testing.T) {
	prompt := strings.Repeat("alpha beta gamma ", 430)
	wantPrompt := messageOverhead + CountTokens(prompt)
	want := NewReply(prompt, 0)
	cases := []struct {
		name, path, opening string
		body                map[string]any
	}{
		{"chat", "/v1/chat/completions", `"role":"assistant"`, chat(prompt, map[string]any{"stream": true})},
		{"messages", "/v1/messages", "message_start", message(prompt, map[string]any{"stream": true})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, clock := readyServer(t, func(c *Config) { c.OpenFirst = true })
			ts := listen(t, srv)
			before := clock.Now()

			events := stream(t, ts, tc.path, tc.body)
			opened := 0
			for _, ev := range events {
				if strings.Contains(ev.data, tc.opening) || strings.Contains(ev.name, tc.opening) {
					opened++
				}
			}
			if opened != 1 {
				t.Errorf("the stream has %d opening events, want 1", opened)
			}
			wantTime := seconds(float64(wantPrompt)/DefaultPromptSpeed) + seconds(float64(len(want.Tokens)-1)/50)
			if got := clock.Now().Sub(before); absDuration(got-wantTime) > time.Microsecond {
				t.Errorf("the reply took %v on the clock, want %v", got, wantTime)
			}
		})
	}
}

// TestAFailedStreamOpensBeforeTheError checks that a stream which fails on
// its first request is open already: 200, the opening event, the error and
// the end marker.
func TestAFailedStreamOpensBeforeTheError(t *testing.T) {
	srv, _ := readyServer(t, func(c *Config) {
		c.OpenFirst = true
		c.Fail = FailRequest
	})
	ts := listen(t, srv)
	events := stream(t, ts, "/v1/chat/completions", chat("hello", map[string]any{"stream": true}))
	if len(events) != 3 {
		t.Fatalf("the stream has %d events, want 3: %+v", len(events), events)
	}
	if !strings.Contains(events[0].data, `"role":"assistant"`) {
		t.Errorf("the first event = %q, want the opening event", events[0].data)
	}
	if !strings.Contains(events[1].data, "server_error") {
		t.Errorf("the second event = %q, want the error", events[1].data)
	}
	if events[2].data != "[DONE]" {
		t.Errorf("the last event = %q, want the end marker", events[2].data)
	}
}
