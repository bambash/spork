package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// eventsRoute is the path of the event stream.
const eventsRoute = "/api/v1/events"

// maxEventBytes is more than one event of the daemon holds.
const maxEventBytes = 4 << 20

// Event is one event of the stream of the daemon.
type Event struct {
	// Topic is the kind of the event, such as "fleet.instance".
	Topic string `json:"topic"`
	// Data is the JSON of the event. Its form depends on the topic.
	Data json.RawMessage `json:"data"`
}

// Events reads the event stream of the daemon and calls each for every event,
// one after the other. Without topics it reads every topic. The first event is
// always "hello", so a state that is read after it misses no change.
//
// It returns nil when the daemon ended the stream, the error of ctx when ctx
// ended, and a *Error when the daemon refused it. The stream has no timeout of
// its own: only ctx ends a stream that sends nothing.
func (c *Client) Events(ctx context.Context, topics []string, each func(Event)) error {
	path := eventsRoute
	if len(topics) > 0 {
		path += "?" + url.Values{"topics": {strings.Join(topics, ",")}}.Encode()
	}
	resp, err := c.send(ctx, http.MethodGet, path, nil, "text/event-stream", true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return readError(resp)
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 0, 64<<10), maxEventBytes)
	for lines.Scan() {
		// The daemon writes the data of an event as one line. The topic is in
		// the data too, so the other lines are not needed.
		data, ok := bytes.CutPrefix(lines.Bytes(), []byte("data: "))
		if !ok {
			continue
		}
		var ev Event
		if err := json.Unmarshal(data, &ev); err != nil {
			return fmt.Errorf("GET %s: %w: %w", eventsRoute, errNotAPI, err)
		}
		each(ev)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("read the event stream: %w", err)
	}
	return nil
}
