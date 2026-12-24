package client_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// streamHandler answers the event stream with body. The stream of the daemon
// ends after the body, as the stub does.
func streamHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}
}

// TestEvents checks the query, the accept header, the order of the events, and
// that the lines that are not data are skipped.
func TestEvents(t *testing.T) {
	const body = "event: hello\ndata: {\"topic\":\"hello\",\"time\":\"2026-12-24T11:42:10Z\",\"data\":{\"version\":\"x1\"}}\n\n" +
		": heartbeat\n\n" +
		"event: fleet.instance\ndata: {\"topic\":\"fleet.instance\",\"time\":\"2026-12-24T11:42:11Z\",\"data\":{\"id\":\"i-x1\"}}\n\n"
	s := startStub(t, streamHandler(body))
	c := newClient(t, stubLayout(t, s.addr))

	var got []client.Event
	err := c.Events(testContext(t), []string{apitypes.TopicFleetInstance, apitypes.TopicFleetPolicy},
		func(ev client.Event) { got = append(got, ev) })
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(got) != 2 || got[0].Topic != apitypes.TopicHello || got[1].Topic != "fleet.instance" {
		t.Fatalf("events = %+v, want hello then fleet.instance", got)
	}
	if string(got[1].Data) != `{"id":"i-x1"}` {
		t.Errorf("the data of the second event = %s", got[1].Data)
	}
	var req seen
	for _, r := range s.seen() {
		if r.path == "/api/v1/events" {
			req = r
		}
	}
	if got := req.query; got != "topics=fleet.instance%2Cfleet.policy" {
		t.Errorf("query = %q, want the two topics", got)
	}
	if got := req.header.Get("Accept"); got != "text/event-stream" {
		t.Errorf("Accept = %q", got)
	}
}

// TestEventsRefused checks that a refused stream is a coded error, and that
// no event is read.
func TestEventsRefused(t *testing.T) {
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"not_available","message":"The events are not available."}}`))
	})
	c := newClient(t, stubLayout(t, s.addr))

	calls := 0
	err := c.Events(testContext(t), nil, func(client.Event) { calls++ })
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Code != apitypes.CodeNotAvailable {
		t.Fatalf("Events = %v, want a *client.Error with %s", err, apitypes.CodeNotAvailable)
	}
	if calls != 0 {
		t.Errorf("each ran %d times for a refused stream", calls)
	}
}

// TestEventsEndWithTheContext checks that a stream that sends nothing more ends
// with the error of the context, once the caller cancels it.
func TestEventsEndWithTheContext(t *testing.T) {
	const hello = "event: hello\ndata: {\"topic\":\"hello\",\"time\":\"2026-12-24T11:42:10Z\",\"data\":{}}\n\n"
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(hello))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c := newClient(t, stubLayout(t, s.addr))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := c.Events(ctx, nil, func(ev client.Event) {
		if ev.Topic == apitypes.TopicHello {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Events = %v, want context.Canceled", err)
	}
}

// TestEventsRefuseADataLineThatIsNoJSON checks that a data line that is not
// JSON is an error, and that the events before it are kept.
func TestEventsRefuseADataLineThatIsNoJSON(t *testing.T) {
	const body = "data: {\"topic\":\"hello\",\"data\":{}}\n\ndata: not json\n\n" +
		"data: {\"topic\":\"fleet.instance\",\"data\":{}}\n\n"
	s := startStub(t, streamHandler(body))
	c := newClient(t, stubLayout(t, s.addr))

	var topics []string
	err := c.Events(testContext(t), nil, func(ev client.Event) { topics = append(topics, ev.Topic) })
	if err == nil || !strings.Contains(err.Error(), "event") {
		t.Fatalf("Events = %v, want an error about the event stream", err)
	}
	if !slices.Equal(topics, []string{"hello"}) {
		t.Errorf("topics before the bad line = %v, want [hello]", topics)
	}
}
