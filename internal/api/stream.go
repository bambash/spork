package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// heartbeatInterval is the time between two heartbeat comments of an
	// event stream. A reader that sees nothing for much longer has lost the
	// connection.
	heartbeatInterval = 15 * time.Second
	// eventQueueSize is the number of events that wait for one reader of
	// the stream before the oldest one is dropped.
	eventQueueSize = 256
	// streamWriteTimeout is the longest time that one write to a reader may
	// take. A reader that stays connected and does not read is cut off
	// after it.
	streamWriteTimeout = 30 * time.Second
	// maxTopic is the longest name of a topic, in bytes.
	maxTopic = 64
	// eventsFeature is the name of the event stream in Meta.Features.
	eventsFeature = "events"
)

// handleEvents streams the events of the hub as server-sent events.
//
// The query parameter topics is a list of topics with commas between them.
// Without it the stream carries every topic. Each event has the topic as
// its event name and an apitypes.EventEnvelope as its data. The stream
// starts with the hello event. It sends the lagged event when the reader
// was too slow and lost events, and a comment line as a heartbeat.
//
// The stream ends when the client goes away, when the hub closes and when
// the server closes. The stream of a session ends with the session: the
// handler asks the session list before it writes an event, so no event that
// is published after the end of the session reaches the reader. A stream
// that gets no event ends at its next heartbeat. The stream holds no event
// that the reader missed: a reader that connects again reads the state from
// the other routes.
//
// A workbench reads the stream with fetch and sends its session credential in
// the Authorization header. The EventSource of a browser cannot send a
// header, so it cannot open the stream.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	// The pattern of the route also takes HEAD. A stream has no end, so a
	// HEAD request would hold its connection and a place in the hub for
	// nothing.
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteError(w, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed, "The event stream takes GET only.")
		return
	}
	if s.hub == nil {
		writeNotAvailable(w, eventsFeature)
		return
	}
	topics, bad := parseTopics(r.URL.Query()["topics"])
	if bad != "" {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The topics parameter holds a name that no topic has. A topic is made of lower-case letters, digits, dots, dashes and underscores.",
			map[string]any{"topic": bad})
		return
	}
	select {
	case <-s.closed:
		WriteError(w, http.StatusServiceUnavailable, apitypes.CodeNotAvailable, "Spork is shutting down, so it starts no event stream.")
		return
	default:
	}

	// The count goes down after the stream has left the hub and stopped its
	// ticker: a deferred call that is set up first runs last.
	s.streams.Add(1)
	defer s.streams.Add(-1)
	who := callerOf(r)

	rc := http.NewResponseController(w)
	// The stream outlives a read timeout of the http.Server. A request with a
	// body keeps the body limit of the API. The stream reads no such body.
	if r.ContentLength == 0 {
		_ = rc.SetReadDeadline(time.Time{})
	}
	// The deadline of the last write stays on the connection, and the
	// client can use the connection again. Take the deadline away.
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()

	// Subscribe before the first write, so the reader misses no event that
	// follows the hello event.
	sub := s.hub.Subscribe(topics, s.eventBuffer)
	defer sub.Close()
	ticks, stopTicker := s.newTicker(s.heartbeat)
	defer stopTicker()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	// A proxy must pass each event on at once, and must not change or keep
	// the stream. The X-Accel-Buffering header turns off the buffer of
	// nginx.
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	out := eventWriter{w: w, rc: rc, log: s.log}
	if !out.event(r, apitypes.TopicHello, s.now(), apitypes.EventHello{Version: s.meta.Version}) {
		return
	}
	// reported is the part of the dropped events that the reader knows
	// about.
	var reported uint64
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.closed:
			return
		case <-ticks:
			// A stream that gets no event still ends with its session.
			if !s.auth.stillSignedIn(who) {
				return
			}
			if !out.write([]byte(": heartbeat\n\n")) {
				return
			}
		case ev, ok := <-sub.Events():
			if !ok {
				return
			}
			// The sign-in was checked when the stream started. A session
			// that has ended since then gets no further event, also not one
			// that waited in the queue. The session list owns the answer,
			// so the stream asks it before each event.
			if !s.auth.stillSignedIn(who) {
				return
			}
			// Tell the reader about the loss before the next event.
			if dropped := sub.Dropped(); dropped > reported {
				if !out.event(r, apitypes.TopicLagged, s.now(), apitypes.EventLagged{Dropped: dropped - reported}) {
					return
				}
				reported = dropped
			}
			if !streamable(ev.Topic) {
				s.log.LogAttrs(r.Context(), slog.LevelWarn, "an event has a topic that the event stream cannot carry, so the stream skips it",
					slog.String("topic", ev.Topic))
				continue
			}
			if !out.event(r, ev.Topic, ev.Time, ev.Data) {
				return
			}
		}
	}
}

// eventWriter writes the frames of one event stream.
type eventWriter struct {
	w   http.ResponseWriter
	rc  *http.ResponseController
	log *slog.Logger
}

// event writes one event. It returns false when the stream is broken and
// must end. An event that cannot be written as JSON is skipped: one bad
// event of one service must not end the stream.
func (e eventWriter) event(r *http.Request, topic string, at time.Time, data any) bool {
	body, err := json.Marshal(apitypes.EventEnvelope{Topic: topic, Time: at.UTC(), Data: data})
	if err != nil {
		e.log.LogAttrs(r.Context(), slog.LevelWarn, "an event cannot be written as JSON, so the event stream skips it",
			slog.String("topic", topic), slog.String("error", err.Error()))
		return true
	}
	// json.Marshal writes no line break, so the data is one line.
	frame := make([]byte, 0, len(topic)+len(body)+len("event: \ndata: \n\n"))
	frame = append(frame, "event: "...)
	frame = append(frame, topic...)
	frame = append(frame, "\ndata: "...)
	frame = append(frame, body...)
	frame = append(frame, "\n\n"...)
	return e.write(frame)
}

// write sends one frame to the reader at once. It returns false when the
// stream is broken.
func (e eventWriter) write(frame []byte) bool {
	// The deadline belongs to the connection, so it uses the real clock.
	// Some writers have no deadline; the stream works without one.
	_ = e.rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	if _, err := e.w.Write(frame); err != nil {
		return false
	}
	return e.rc.Flush() == nil
}

// parseTopics reads the values of the topics parameter. It returns the
// topics without repeats, or the first name that is not a topic.
func parseTopics(values []string) (topics []string, bad string) {
	seen := make(map[string]bool)
	for _, value := range values {
		for name := range strings.SplitSeq(value, ",") {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			if !validTopic(name) {
				// The name goes back to the caller. Keep the answer small.
				if len(name) > maxTopic {
					name = name[:maxTopic]
				}
				return nil, name
			}
			seen[name] = true
			topics = append(topics, name)
		}
	}
	return topics, ""
}

// validTopic reports whether name can be the event name of a server-sent
// event without any escape: lower-case letters, digits, dots, dashes and
// underscores. A line break in an event name would start a new field of the
// stream.
func validTopic(name string) bool {
	if name == "" || len(name) > maxTopic {
		return false
	}
	for i := range len(name) {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// streamable reports whether the stream carries an event of the hub with
// this topic. The topics that the stream itself sends are not for a
// service.
func streamable(topic string) bool {
	return validTopic(topic) && topic != apitypes.TopicHello && topic != apitypes.TopicLagged
}
