package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// maxHeldEvent is the most that the gateway holds of one event of a stream
// while it waits for the blank line that ends the event. A longer event
// passes on as it arrives, and a cut then ends that stream with no last
// event.
const maxHeldEvent = 1 << 20

// The answers of a gateway that stops.
var (
	gatewayStopping = problem{http.StatusServiceUnavailable, codeGatewayStopping,
		"Spork is stopping, so the gateway takes no new request. Send the request again when Spork runs again."}
	cutReply = problem{http.StatusServiceUnavailable, codeGatewayStopping,
		"Spork stopped while the model was answering, so the reply ends here. Send the request again when Spork runs again."}
)

// errStopping is the end of a load that the stop of the gateway prevented.
var errStopping = errors.New("the gateway is stopping")

// BeginStop makes every gateway of the Demand refuse each new request for a
// model with 503 and the code gateway_stopping. A request that waits for a
// load gets that answer at once, and no load starts. The requests in flight
// go on, and the model list and the health route still answer. It is safe
// to call more than once.
func (d *Demand) BeginStop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.stopped {
		d.stopped = true
		close(d.stopping)
	}
}

// CutAll calls BeginStop and then ends every request in flight. A stream
// gets an error event with the code gateway_stopping as its last event, and
// a reply of which no byte was sent gets 503 with that code. It returns the
// number of requests that were in flight.
func (d *Demand) CutAll() int {
	d.BeginStop()
	n := d.Total()
	d.cutAll()
	return n
}

// Total returns the number of gateway requests in flight, of all instances.
func (d *Demand) Total() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, count := range d.inFlight {
		n += count
	}
	return n
}

// isStopping reports whether BeginStop has run.
func (d *Demand) isStopping() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stopped
}

// flowKey holds the *flow of a request in the context of its request to
// the engine.
type flowKey struct{}

// flow is what forward learns of the reply of the engine while the proxy
// copies it.
type flow struct {
	// ended is set when the body of the reply was read to its end.
	ended atomic.Bool
	// call is the record of the request.
	call *call
	// started says that the head of the stream was sent before the engine
	// answered.
	started bool
}

// endBody marks its flow when the body of the reply reaches its end.
type endBody struct {
	io.ReadCloser
	f *flow
}

// Read reads the body and notes its end.
func (b *endBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.f.ended.Store(true)
	}
	return n, err
}

// watchEnd is the ModifyResponse of the proxy. It refuses a switch of
// protocols, removes the CORS headers of the engine, and marks the end of
// the body of the reply, so forward can tell a whole reply from a cut one.
func watchEnd(res *http.Response) error {
	if err := refuseUpgrade(res); err != nil {
		return err
	}
	// An engine may allow every origin. A browser must never read a reply of
	// the gateway, so no CORS header of an engine passes.
	maps.DeleteFunc(res.Header, func(name string, _ []string) bool {
		return strings.HasPrefix(name, "Access-Control-")
	})
	failed := codeEngineReply(res, res.Request.URL.Path)
	if f, ok := res.Request.Context().Value(flowKey{}).(*flow); ok {
		if failed {
			f.call.code = codeEngineError
		}
		if f.started && res.StatusCode >= http.StatusBadRequest {
			// The status is noted before the body is read: a client that
			// leaves during that read still had an error of the engine.
			f.call.failed = res.StatusCode
			coded, err := frameEngineError(res)
			if err != nil {
				return err
			}
			if coded {
				f.call.code = codeEngineError
			}
		}
		res.Body = &endBody{ReadCloser: res.Body, f: f}
	}
	return nil
}

// maxEngineError is the largest error body of an engine that becomes an event.
const maxEngineError = 64 << 10

// frameEngineError turns the JSON error of an engine into one event. The head
// of the stream is sent, so the client reads events and skips plain JSON.
// coded reports that the error is a failure of the engine that has no code. It
// is set on the Responses API only: on the other routes eventWriter finds that
// failure.
func frameEngineError(res *http.Response) (coded bool, err error) {
	data, err := io.ReadAll(io.LimitReader(res.Body, maxEngineError+1))
	_ = res.Body.Close()
	if err != nil {
		return false, errors.New("read the error of the engine")
	}
	if len(data) > maxEngineError {
		return false, errors.New("the error of the engine is too large")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return false, errors.New("the error of the engine is not JSON")
	}
	path := res.Request.URL.Path
	end := eventPrefix(path) + compact.String() + "\n\n"
	if path == responsesRoute {
		// The rule of an error event in a stream decides the record, and its
		// message: an error of the engine that is not plain gets the text of
		// Spork, as on the other routes. The events below have another form,
		// so the rule is applied here, and the body they hold is the filtered one.
		body := compact.Bytes()
		if res.StatusCode >= http.StatusInternalServerError {
			var out []byte
			out, coded = codeEngineEvents([]byte(end))
			body = bytes.TrimSpace(bytes.TrimPrefix(out, []byte("data: ")))
		}
		// The engine sent no event before, so the first number is 0.
		end = responsesEngineError(res.StatusCode, body).events(0)
	}
	res.Body = io.NopCloser(strings.NewReader(end))
	res.ContentLength = -1
	res.Header.Del("Content-Length")
	res.Header.Set("Content-Type", "text/event-stream")
	return coded, nil
}

// eventWriter passes a reply on to the client. For an event stream it holds
// the bytes of an event until the blank line that ends it, so a cut can add
// an event without breaking one in two. An event stream client acts on an
// event only at its blank line, so the hold changes nothing that a client
// sees. Any other reply passes as it arrives.
type eventWriter struct {
	http.ResponseWriter
	// wrote says that the head of the reply was sent.
	wrote bool
	// status is the status of the engine, as the proxy passed it on. A stream
	// that was opened before the engine answered keeps the status 200 of its
	// head, so the status of the engine is recorded here, not in the writer.
	status int
	// decided says that stream is set: at the first write of a body.
	decided, stream bool
	// held is the start of an event whose blank line has not come.
	held []byte
	// split says that an event passed on before its end, because it was
	// longer than maxHeldEvent. The stream then passes as it arrives.
	split bool
	// isEnd tells whether a whole event is the end marker of the stream of
	// its API. It is nil for a reply that is no stream.
	isEnd func(event []byte) bool
	// complete says that the last whole event that passed on is the end
	// marker. A cut then ends nothing: the reply was whole.
	complete bool
	// failed says that an event of the stream is a failure of the engine.
	failed bool
	// responses says that the stream is one of the Responses API. Its events
	// are also read for a failure of the engine (D1585-2).
	responses bool
	// sequence is the sequence number of the next event of a stream of the
	// Responses API.
	sequence int64
}

// WriteHeader notes the head and sends it.
func (e *eventWriter) WriteHeader(status int) {
	e.wrote = true
	e.status = status
	e.ResponseWriter.WriteHeader(status)
}

// Write passes on every whole event and holds the rest.
func (e *eventWriter) Write(b []byte) (int, error) {
	if !e.decided {
		e.decided = true
		e.stream = strings.HasPrefix(e.Header().Get("Content-Type"), "text/event-stream")
	}
	e.wrote = true
	if !e.stream || e.split {
		return e.ResponseWriter.Write(b)
	}
	e.held = append(e.held, b...)
	end := eventsEnd(e.held)
	if end < 0 {
		if len(e.held) > maxHeldEvent {
			e.split = true
			_, err := e.ResponseWriter.Write(e.held)
			e.held = nil
			if err != nil {
				return 0, err
			}
		}
		return len(b), nil
	}
	whole := e.held[:end]
	if e.isEnd != nil {
		e.complete = e.isEnd(lastEventOf(whole))
	}
	// The test of e.complete skips the last event, which holds the whole
	// response and can be large. No event follows it.
	if e.responses && !e.complete {
		e.sequence = nextSequence(whole, e.sequence)
	}
	// An error event of a status from 400 to 499 is a wrong request, not a
	// failure of the engine, so it gets no code.
	if e.status < http.StatusBadRequest || e.status >= http.StatusInternalServerError {
		coded, failed := codeEngineEvents(whole)
		whole = coded
		e.failed = e.failed || failed || (e.responses && failedResponse(whole))
	}
	_, err := e.ResponseWriter.Write(whole)
	e.held = append(e.held[:0], e.held[end:]...)
	if err != nil {
		return 0, err
	}
	// The held part of the next event is capped as well, so one write that
	// ends an event and starts a long one cannot hold more than the cap.
	if len(e.held) > maxHeldEvent {
		e.split = true
		_, err := e.ResponseWriter.Write(e.held)
		e.held = nil
		if err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// lastEventOf returns the last event of whole, which ends with a blank line.
// The blank line is not part of the event, and neither are the events before
// it.
func lastEventOf(whole []byte) []byte {
	rest := whole
	switch {
	case bytes.HasSuffix(rest, []byte("\r\n\r\n")):
		rest = rest[:len(rest)-4]
	case bytes.HasSuffix(rest, []byte("\n\n")):
		rest = rest[:len(rest)-2]
	}
	if start := eventsEnd(rest); start >= 0 {
		return rest[start:]
	}
	return rest
}

// endMarkerOf returns the test for the end marker of the stream of a route:
// the line that a whole reply ends with. A route that is not known to end
// with a marker gets the marker of the OpenAI API.
func endMarkerOf(route string) func(event []byte) bool {
	switch route {
	case "/v1/messages":
		return hasLine("event: message_stop")
	case "/v1/responses":
		return hasLine("event: response.completed", "event: response.failed", "event: response.incomplete")
	default:
		return hasLine("data: [DONE]")
	}
}

// hasLine returns a test that an event holds one of the lines. A line ends
// with a line feed, with or without a carriage return before it.
func hasLine(want ...string) func(event []byte) bool {
	return func(event []byte) bool {
		for _, line := range strings.Split(string(event), "\n") {
			if slices.Contains(want, strings.TrimSuffix(line, "\r")) {
				return true
			}
		}
		return false
	}
}

// Unwrap gives the real writer to http.ResponseController, which flushes
// the stream. A flush sends no held byte.
func (e *eventWriter) Unwrap() http.ResponseWriter { return e.ResponseWriter }

// flushHeld passes on the bytes of a reply that ended without a blank line
// after its last event.
func (e *eventWriter) flushHeld() {
	if len(e.held) == 0 {
		return
	}
	_, _ = e.ResponseWriter.Write(e.held)
	e.held = nil
	_ = http.NewResponseController(e.ResponseWriter).Flush()
}

// eventsEnd returns the index after the last blank line in b, which ends an
// event of a stream, or -1 when b has none.
func eventsEnd(b []byte) int {
	end := -1
	if i := bytes.LastIndex(b, []byte("\n\n")); i >= 0 {
		end = i + 2
	}
	if i := bytes.LastIndex(b, []byte("\r\n\r\n")); i >= 0 && i+4 > end {
		end = i + 4
	}
	return end
}

// serveUpstream runs the proxy. It returns true when the proxy aborted the
// reply: the proxy does so when the copy of a reply fails after the head
// was sent.
func (g *Gateway) serveUpstream(w http.ResponseWriter, out *http.Request) (aborted bool) {
	defer func() {
		if v := recover(); v != nil {
			err, ok := v.(error)
			if !ok || !errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			aborted = true
		}
	}()
	g.proxy.ServeHTTP(w, out)
	return false
}

// endCut ends a reply that CutAll cut before the engine had sent all of it.
// A reply of which no byte was sent gets 503. A stream gets the error as its
// last event, after its last whole event. Any other reply loses its
// connection: a part of a JSON body cannot end with an error, and a broken
// connection tells the client that the reply is not whole.
func (g *Gateway) endCut(ew *eventWriter, r *http.Request, c *call, route string, started bool) {
	g.logCut(c, route)
	c.code = codeGatewayStopping
	stream := started || strings.HasPrefix(ew.Header().Get("Content-Type"), "text/event-stream")
	switch {
	case !ew.wrote && !started:
		writeProblem(ew.ResponseWriter, r, cutReply)
	case stream && !ew.split:
		writeStreamProblemAt(ew.ResponseWriter, r, cutReply, nil, ew.sequence)
	default:
		panic(http.ErrAbortHandler)
	}
}

// logCut writes the log line of a request that the stop of the gateway
// ended. It names the instance, the route and the age of the request, and
// nothing of its text.
func (g *Gateway) logCut(c *call, route string) {
	g.log.Warn("the gateway ended a request because Spork is stopping",
		"instance", c.instance, "route", route, "age", g.clock.Now().Sub(c.start).Round(time.Millisecond))
}
