package apitypes

import "time"

// EventEnvelope is the JSON in the data line of every event of the stream
// GET /api/v1/events.
type EventEnvelope struct {
	// Topic is the kind of the event. It is also the name of the
	// server-sent event.
	Topic string `json:"topic"`
	// Time is the time of the event by the clock of the daemon.
	Time time.Time `json:"time"`
	// Data depends on the topic.
	Data any `json:"data"`
}

// The topics that the event stream itself sends. A service does not publish
// them.
const (
	// TopicHello is the topic of the first event of every stream. Its data
	// is an EventHello, and its time is the time of the daemon.
	TopicHello = "hello"
	// TopicLagged is the topic of the event that tells a slow reader that it
	// lost events. Its data is an EventLagged.
	TopicLagged = "lagged"
)

// EventHello is the data of the event with the topic TopicHello.
type EventHello struct {
	// Version is the release version of the daemon.
	Version string `json:"version"`
}

// EventLagged is the data of the event with the topic TopicLagged.
type EventLagged struct {
	// Dropped is the number of events that the reader lost since the last
	// event it got. The lost events are gone: read the state again from the
	// routes that hold it.
	Dropped uint64 `json:"dropped"`
}
