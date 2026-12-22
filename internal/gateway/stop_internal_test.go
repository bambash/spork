package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEventsEnd(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", -1},
		{"data: a", -1},
		{"data: a\n", -1},
		{"data: a\n\n", 9},
		{"data: a\n\ndata: b", 9},
		{"data: a\r\n\r\ndata: b", 11},
		{"data: a\n\ndata: b\n\n", 18},
	}
	for _, tt := range tests {
		if got := eventsEnd([]byte(tt.in)); got != tt.want {
			t.Errorf("eventsEnd(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestAnEventWriterHoldsAnEventUntilItsEnd(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec}
	ew.WriteHeader(http.StatusOK)

	write := func(s string) {
		t.Helper()
		n, err := ew.Write([]byte(s))
		if err != nil || n != len(s) {
			t.Fatalf("Write(%q) = %d, %v; want %d and no error", s, n, err, len(s))
		}
	}
	body := func() string { return rec.Body.String() }

	write("data: 1\n\ndata: ")
	if got := body(); got != "data: 1\n\n" {
		t.Fatalf("body = %q, want the whole event only", got)
	}
	write("2\n")
	if got := body(); got != "data: 1\n\n" {
		t.Fatalf("body = %q, want no change inside an event", got)
	}
	write("\n")
	if got := body(); got != "data: 1\n\ndata: 2\n\n" {
		t.Fatalf("body = %q, want two whole events", got)
	}
	write("data: 3")
	ew.flushHeld()
	if got := body(); !strings.HasSuffix(got, "data: 3") {
		t.Fatalf("body = %q, want the held bytes after flushHeld", got)
	}
}

func TestAnEventWriterPassesAReplyThatIsNoStream(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	ew := &eventWriter{ResponseWriter: rec}
	ew.WriteHeader(http.StatusOK)
	if _, err := ew.Write([]byte(`{"a":`)); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != `{"a":` {
		t.Errorf("body = %q, want the bytes at once", got)
	}
}

func TestAnEventLongerThanTheLimitPassesAsItArrives(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec}
	ew.WriteHeader(http.StatusOK)
	data := []byte("data: " + strings.Repeat("x", maxHeldEvent))
	if _, err := ew.Write(data); err != nil {
		t.Fatal(err)
	}
	if rec.Body.Len() != len(data) {
		t.Errorf("body has %d bytes, want all %d", rec.Body.Len(), len(data))
	}
	if !ew.split {
		t.Error("split = false, want true for an event over the limit")
	}
}

func TestWatchEndMarksTheEndOfTheBody(t *testing.T) {
	f := &flow{}
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(context.Background(), flowKey{}, f))
	res := &http.Response{StatusCode: http.StatusOK, Request: req, Body: io.NopCloser(strings.NewReader("abc"))}
	if err := watchEnd(res); err != nil {
		t.Fatalf("watchEnd: %v", err)
	}
	if _, err := io.ReadAll(res.Body); err != nil {
		t.Fatal(err)
	}
	if !f.ended.Load() {
		t.Error("ended = false after the body was read to its end")
	}

	switching := &http.Response{StatusCode: http.StatusSwitchingProtocols, Request: req, Body: io.NopCloser(strings.NewReader(""))}
	if err := watchEnd(switching); err == nil {
		t.Error("a switch of protocols passed")
	}
}

// watchEnd removes the CORS headers of the engine, with or without a flow in
// the context of the request, and keeps the other headers.
func TestWatchEndRemovesCORSHeaders(t *testing.T) {
	withFlow := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(context.Background(), flowKey{}, &flow{}))
	withoutFlow := httptest.NewRequest(http.MethodPost, "/", nil)
	for name, req := range map[string]*http.Request{"with a flow": withFlow, "without a flow": withoutFlow} {
		h := http.Header{}
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Set("Access-Control-Expose-Headers", "X-Engine-Header")
		h.Set("X-Engine-Header", "stays")
		res := &http.Response{StatusCode: http.StatusOK, Request: req, Header: h, Body: io.NopCloser(strings.NewReader(""))}
		if err := watchEnd(res); err != nil {
			t.Fatalf("%s: watchEnd: %v", name, err)
		}
		for key := range res.Header {
			if strings.HasPrefix(key, "Access-Control-") {
				t.Errorf("%s: the header %s stayed", name, key)
			}
		}
		if got := res.Header.Get("X-Engine-Header"); got != "stays" {
			t.Errorf("%s: X-Engine-Header = %q, want it to stay", name, got)
		}
	}
}

func TestTheEndMarkerOfEachAPI(t *testing.T) {
	tests := []struct {
		route, event string
		want         bool
	}{
		{"/v1/chat/completions", "data: [DONE]", true},
		{"/v1/chat/completions", "data: [DONE]\r", true},
		{"/v1/chat/completions", "data: {\"a\":1}", false},
		{"/v1/messages", "event: message_stop\ndata: {}", true},
		{"/v1/messages", "event: content_block_stop\ndata: {}", false},
		{"/v1/responses", "event: response.completed\r\ndata: {}", true},
		{"/v1/responses", "event: response.incomplete\ndata: {}", true},
		{"/v1/responses", "event: response.output_text.delta\ndata: {}", false},
	}
	for _, tt := range tests {
		if got := endMarkerOf(tt.route)([]byte(tt.event)); got != tt.want {
			t.Errorf("endMarkerOf(%s)(%q) = %v, want %v", tt.route, tt.event, got, tt.want)
		}
	}
}

func TestAnEventWriterKnowsWhenTheEndMarkerPassed(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec, isEnd: endMarkerOf("/v1/chat/completions")}
	ew.WriteHeader(http.StatusOK)
	if _, err := ew.Write([]byte("data: 1\n\ndata: [DONE]\n\n")); err != nil {
		t.Fatal(err)
	}
	if !ew.complete {
		t.Error("complete = false after the end marker passed")
	}
	if _, err := ew.Write([]byte("data: 2\n\n")); err != nil {
		t.Fatal(err)
	}
	if ew.complete {
		t.Error("complete = true after an event that came after the marker")
	}
}

// TestAnEventWriterCapsTheHeldPartAfterAnEnd: one write that ends an event
// and starts one longer than the cap passes every byte on, in order, and
// holds nothing over the cap.
func TestAnEventWriterCapsTheHeldPartAfterAnEnd(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	ew := &eventWriter{ResponseWriter: rec}
	ew.WriteHeader(http.StatusOK)
	data := "data: 1\n\n" + "data: " + strings.Repeat("x", maxHeldEvent)
	n, err := ew.Write([]byte(data))
	if err != nil || n != len(data) {
		t.Fatalf("Write = %d, %v; want %d and no error", n, err, len(data))
	}
	if got := rec.Body.String(); got != data {
		t.Errorf("the body has %d bytes, want the %d bytes in order", len(got), len(data))
	}
	if len(ew.held) != 0 || !ew.split {
		t.Errorf("held = %d bytes, split = %v; want nothing held and the stream split", len(ew.held), ew.split)
	}
}

func TestLastEventOf(t *testing.T) {
	tests := []struct{ in, want string }{
		{"data: 1\n\n", "data: 1"},
		{"data: 1\n\ndata: 2\n\n", "data: 2"},
		{"data: 1\r\n\r\ndata: 2\r\n\r\n", "data: 2"},
		{"data: 1", "data: 1"},
	}
	for _, tt := range tests {
		if got := string(lastEventOf([]byte(tt.in))); got != tt.want {
			t.Errorf("lastEventOf(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
