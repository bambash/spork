package gateway_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// seenChanges records the calls of DemandOptions.Changed.
type seenChanges struct {
	mu  sync.Mutex
	ids []string
}

func (s *seenChanges) note(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = append(s.ids, id)
}

func (s *seenChanges) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ids)
}

// openStream starts a streamed request for alpha-7b on path, reads its first
// event, and returns the body.
func openStream(t *testing.T, r *rig, path, body string) (*http.Response, *bufio.Reader) {
	t.Helper()
	resp := r.open(context.Background(), http.MethodPost, path, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)
	readEvent(t, br)
	return resp, br
}

// fleetOf returns a fleet whose one ready target is the engine at url.
func fleetOf(t *testing.T, url string) *fakeFleet {
	t.Helper()
	f := newFakeFleet(t)
	f.change(func(f *fakeFleet) {
		target := gateway.Target{InstanceID: "inst-other", ModelID: modelAlpha.ID, Names: []string{modelAlpha.Name, modelAlpha.ID},
			Endpoint: engine.Endpoint{BaseURL: url, Key: engine.NewSecret(gatewaytest.Key)}}
		f.running = &target
	})
	return f
}

func TestTheGatewayCountsTheRequestsInFlight(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.run(modelAlpha.ID, "inst-alpha")
	e := f.engines[modelAlpha.ID]
	e.Clock.Allow(1)
	seen := &seenChanges{}
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.Changed = seen.note })

	_, br := openStream(t, r, "/v1/chat/completions", chatBody("alpha-7b", true, 50))
	if d.Total() != 1 || d.InFlight("inst-alpha") != 1 {
		t.Fatalf("in flight: total %d, alpha %d; want 1 and 1", d.Total(), d.InFlight("inst-alpha"))
	}
	if seen.count() != 1 {
		t.Fatalf("changes = %d, want 1 at the start of the request", seen.count())
	}
	e.Clock.Free()
	if _, err := io.ReadAll(br); err != nil {
		t.Fatalf("read the rest of the stream: %v", err)
	}
	gatewaytest.Eventually(t, "the request ends", func() bool { return d.Total() == 0 && seen.count() == 2 })
}

func TestAStoppingGatewayTakesNoNewRequest(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)
	d.BeginStop()

	tests := []struct {
		path, model string
		anthropic   bool
	}{
		{"/v1/chat/completions", "alpha-7b", false},
		{"/v1/chat/completions", "beta-3b", false},
		{"/v1/messages", "alpha-7b", true},
	}
	for _, tt := range tests {
		resp, body := r.send(http.MethodPost, tt.path, chatBody(tt.model, false, 4))
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s %s: status %d, want 503", tt.path, tt.model, resp.StatusCode)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "10" {
			t.Errorf("%s %s: Retry-After = %q, want 10", tt.path, tt.model, ra)
		}
		if tt.anthropic {
			if _, typ := anthropicError(t, body); typ != "overloaded_error" {
				t.Errorf("type = %q, want overloaded_error", typ)
			}
			if !strings.Contains(body, `"code":"gateway_stopping"`) {
				t.Errorf("body %q has no code gateway_stopping", body)
			}
		} else if _, _, code := openAIError(t, body); code != "gateway_stopping" {
			t.Errorf("code = %q, want gateway_stopping", code)
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("swaps %d, stopped %v; want none", swaps, stopped)
	}
	if n := len(f.engines[modelAlpha.ID].Requests()); n != 0 {
		t.Errorf("the alpha engine saw %d requests, want none", n)
	}
	for _, path := range []string{"/v1/models", "/health"} {
		if resp, _ := r.send(http.MethodGet, path, ""); resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", path, resp.StatusCode)
		}
	}
}

func TestARequestInFlightEndsWholeAfterBeginStop(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	f.run(modelAlpha.ID, "inst-alpha")
	e := f.engines[modelAlpha.ID]
	e.Clock.Allow(1)
	r, d := demandRig(t, f)

	_, br := openStream(t, r, "/v1/chat/completions", chatBody("alpha-7b", true, 50))
	d.BeginStop()
	e.Clock.Free()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest of the stream: %v", err)
	}
	if !strings.Contains(string(rest), "data: [DONE]") || strings.Contains(string(rest), "gateway_stopping") {
		t.Errorf("the rest = %q, want the whole reply and no error", rest)
	}
	gatewaytest.Eventually(t, "the request ends", func() bool { return d.Total() == 0 })
}

func TestACutStreamEndsWithAnErrorEventInTheShapeOfItsAPI(t *testing.T) {
	tests := []struct {
		name, path, body string
		// errorStart begins the error event, and complete is the end that a
		// whole reply has.
		errorStart, complete string
	}{
		{"chat", "/v1/chat/completions", chatBody("alpha-7b", true, 50), `data: {"error":`, "[DONE]"},
		{"messages", "/v1/messages", messagesBody("alpha-7b", true, 50), "event: error\ndata: {\"type\":\"error\"", "message_stop"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha)
			f.run(modelAlpha.ID, "inst-alpha")
			e := f.engines[modelAlpha.ID]
			e.Clock.Allow(1)
			r, d := demandRig(t, f)

			_, br := openStream(t, r, tt.path, tt.body)
			if n := d.CutAll(); n != 1 {
				t.Fatalf("CutAll = %d, want 1", n)
			}
			rest, err := io.ReadAll(br)
			if err != nil {
				t.Fatalf("a cut stream must end cleanly: %v", err)
			}
			text := string(rest)
			i := strings.LastIndex(text, tt.errorStart)
			if i < 0 {
				t.Fatalf("the rest %q has no error event", text)
			}
			if event := text[i:]; !strings.Contains(event, `"code":"gateway_stopping"`) || !strings.HasSuffix(event, "\n\n") {
				t.Errorf("the error event %q: want the code gateway_stopping and a blank line at its end", event)
			}
			if strings.Contains(text, tt.complete) {
				t.Errorf("the cut stream holds %q, which only a whole reply has", tt.complete)
			}
			gatewaytest.Eventually(t, "the engine sees its request cancelled", func() bool { return e.Fake.Stats().Cancelled == 1 })
			gatewaytest.Eventually(t, "the request ends", func() bool { return d.Total() == 0 })
			logs := r.logs.String()
			for _, want := range []string{
				"the gateway ended a request because Spork is stopping",
				"instance=inst-alpha",
				"route=" + tt.path,
				"age=",
			} {
				if !strings.Contains(logs, want) {
					t.Errorf("the log does not hold %q:\n%s", want, logs)
				}
			}
		})
	}
}

func TestACutDoesNotSplitAnEventOfTheEngine(t *testing.T) {
	wrote := make(chan struct{})
	split := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"n\":1}\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: {\"n\":")
		w.(http.Flusher).Flush()
		close(wrote)
		<-r.Context().Done()
	}))
	t.Cleanup(split.Close)
	f := fleetOf(t, split.URL)
	r, d := demandRig(t, f)

	resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", true, 4))
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	if ev := readEvent(t, br); ev != "data: {\"n\":1}\n\n" {
		t.Fatalf("first event = %q", ev)
	}
	select {
	case <-wrote:
	case <-time.After(10 * time.Second):
		t.Fatal("the engine did not write its partial event")
	}
	d.CutAll()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest: %v", err)
	}
	if strings.Contains(string(rest), `"n":`) {
		t.Errorf("the rest %q holds a part of the engine's event", rest)
	}
	if !strings.HasPrefix(string(rest), `data: {"error":`) {
		t.Errorf("the rest %q does not start with the error event", rest)
	}
}

func TestACutPlainRequestWithNoAnswerYetGets503(t *testing.T) {
	got := make(chan struct{})
	engineDone := make(chan struct{})
	waiting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server notices a closed connection only after the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		close(got)
		<-r.Context().Done()
		close(engineDone)
	}))
	t.Cleanup(waiting.Close)
	f := fleetOf(t, waiting.URL)
	r, d := demandRig(t, f)

	type result struct {
		status int
		header http.Header
		body   string
		err    error
	}
	results := make(chan result, 1)
	go func() {
		status, header, body, err := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", false, 4))
		results <- result{status, header, body, err}
	}()
	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("the engine did not get the request")
	}
	d.CutAll()
	res := <-results
	if res.err != nil {
		t.Fatalf("the request: %v", res.err)
	}
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", res.status, res.body)
	}
	if ra := res.header.Get("Retry-After"); ra != "10" {
		t.Errorf("Retry-After = %q, want 10", ra)
	}
	if _, _, code := openAIError(t, res.body); code != "gateway_stopping" {
		t.Errorf("code = %q, want gateway_stopping", code)
	}
}

func TestAWaitForALoadEndsWhenTheGatewayStops(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.KeepAlive = 10 * time.Millisecond })

	resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	readEvent(t, br)
	d.BeginStop()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest: %v", err)
	}
	if !strings.Contains(string(rest), `"code":"gateway_stopping"`) {
		t.Errorf("the rest %q has no error with the code gateway_stopping", rest)
	}
}

func TestCutAllWithNothingInFlight(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	r, d := demandRig(t, f)
	if n := d.CutAll(); n != 0 {
		t.Errorf("CutAll = %d, want 0", n)
	}
	if resp, _ := r.send(http.MethodGet, "/health", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("GET /health: status %d, want 200", resp.StatusCode)
	}
}

// slowReply starts an engine that writes reply and then keeps the reply open,
// as an engine does while it still writes. wrote closes when reply is out.
func slowReply(t *testing.T, reply string) (url string, wrote chan struct{}) {
	t.Helper()
	wrote = make(chan struct{})
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, reply)
		w.(http.Flusher).Flush()
		close(wrote)
		<-r.Context().Done()
	}))
	t.Cleanup(engine.Close)
	return engine.URL, wrote
}

// TestAReplyCutAfterItsEndMarkerGetsNothingMore: a stream that sent its end
// marker and is then cut gets no extra byte, and no cut is logged.
func TestAReplyCutAfterItsEndMarkerGetsNothingMore(t *testing.T) {
	tests := []struct {
		name, path, reply, marker string
	}{
		{"chat", "/v1/chat/completions", "data: {\"n\":1}\n\ndata: [DONE]\n\n", "data: [DONE]"},
		{"messages", "/v1/messages", "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", "event: message_stop"},
		{"responses", "/v1/responses", "event: response.completed\r\ndata: {\"type\":\"response.completed\"}\r\n\r\n", "event: response.completed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, wrote := slowReply(t, tt.reply)
			f := fleetOf(t, url)
			r, d := demandRig(t, f)
			resp := r.open(context.Background(), http.MethodPost, tt.path, chatBody("alpha-7b", true, 4))
			defer resp.Body.Close()
			br := bufio.NewReader(resp.Body)
			// Read by lines, because readEvent ends an event at a bare line
			// feed, and the responses reply ends its lines with a carriage return.
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					t.Fatalf("read until the end marker: %v", err)
				}
				if strings.HasPrefix(line, tt.marker) {
					break
				}
			}
			// The rest of the marker event, up to its blank line, is the reply.
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					t.Fatalf("read the end of the marker event: %v", err)
				}
				if line == "\n" || line == "\r\n" {
					break
				}
			}
			select {
			case <-wrote:
			case <-time.After(10 * time.Second):
				t.Fatal("the engine did not write its reply")
			}
			d.CutAll()
			rest, err := io.ReadAll(br)
			if err != nil {
				t.Fatalf("read the rest: %v", err)
			}
			if len(rest) != 0 {
				t.Errorf("a cut after the end marker wrote %q, want nothing", rest)
			}
			gatewaytest.Eventually(t, "the request ends", func() bool { return d.Total() == 0 })
			if logs := r.logs.String(); strings.Contains(logs, "the gateway ended a request because Spork is stopping") {
				t.Errorf("a whole reply was logged as cut:\n%s", logs)
			}
		})
	}
}

// TestACutBeforeTheEndMarkerGetsTheErrorInEachShape: a stream cut before its
// end marker gets the error event as its last event.
func TestACutBeforeTheEndMarkerGetsTheErrorInEachShape(t *testing.T) {
	tests := []struct {
		name, path, reply, errorStart string
	}{
		{"chat", "/v1/chat/completions", "data: {\"n\":1}\n\n", `data: {"error":`},
		{"messages", "/v1/messages", "event: message_start\ndata: {\"type\":\"message_start\"}\n\n", "event: error\ndata: {\"type\":\"error\""},
		{"responses", "/v1/responses", "event: response.created\ndata: {\"type\":\"response.created\"}\n\n", `data: {"error":`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, wrote := slowReply(t, tt.reply)
			f := fleetOf(t, url)
			r, d := demandRig(t, f)
			resp := r.open(context.Background(), http.MethodPost, tt.path, chatBody("alpha-7b", true, 4))
			defer resp.Body.Close()
			br := bufio.NewReader(resp.Body)
			readEvent(t, br)
			select {
			case <-wrote:
			case <-time.After(10 * time.Second):
				t.Fatal("the engine did not write its reply")
			}
			d.CutAll()
			rest, err := io.ReadAll(br)
			if err != nil {
				t.Fatalf("read the rest: %v", err)
			}
			text := string(rest)
			i := strings.LastIndex(text, tt.errorStart)
			if i < 0 || !strings.Contains(text[i:], `"code":"gateway_stopping"`) {
				t.Errorf("the rest %q has no error event with the code gateway_stopping", text)
			}
		})
	}
}
