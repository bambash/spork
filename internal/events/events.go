// Package events is the publish and subscribe hub inside the daemon. A
// service publishes what happened. The admin API streams the events to the
// workbench, and another service can subscribe as well.
//
// The package imports nothing from Spork. A service takes a Publisher, so it
// does not depend on the hub or on the API.
package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Event is one message on the hub.
type Event struct {
	// Topic names the kind of the event, such as "fleet.changed". The admin
	// API streams a topic only when it is made of lower-case letters, digits,
	// dots, dashes and underscores.
	Topic string
	// Data is the payload. The admin API writes it as JSON. Every subscriber
	// gets the same value, so nobody may change it after Publish.
	Data any
	// Time is the time at which the hub took the event.
	Time time.Time
}

// Publisher is the part of the hub that a service needs.
type Publisher interface {
	// Publish sends an event to every subscriber of the topic. It never
	// waits for a subscriber.
	Publish(topic string, data any)
}

// Hub passes each published event to the subscriptions that want its topic.
// All its methods are safe for use by many goroutines at once.
type Hub struct {
	now func() time.Time

	mu     sync.RWMutex
	subs   map[*Subscription]struct{}
	closed bool
}

// NewHub returns a hub that stamps the events with the system clock.
func NewHub() *Hub {
	return NewHubWithClock(time.Now)
}

// NewHubWithClock returns a hub that stamps the events with now. A test
// passes its own clock.
func NewHubWithClock(now func() time.Time) *Hub {
	return &Hub{now: now, subs: make(map[*Subscription]struct{})}
}

// Publish sends an event to every subscription that wants the topic. It
// never waits for a subscriber: a subscription with a full queue loses its
// oldest event. After Close it does nothing.
func (h *Hub) Publish(topic string, data any) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	ev := Event{Topic: topic, Data: data, Time: h.now()}
	for s := range h.subs {
		if s.wants(topic) {
			s.deliver(ev)
		}
	}
}

// Subscribe returns a subscription to the given topics. No topics means
// every topic. A topic matches by its whole name.
//
// The subscription queues at most buffer events, and at least one. When the
// queue is full, a new event takes the place of the oldest one, and Dropped
// counts the loss. Close the subscription when it is no longer read.
//
// On a hub that is closed, the subscription is closed from the start.
func (h *Hub) Subscribe(topics []string, buffer int) *Subscription {
	if buffer < 1 {
		buffer = 1
	}
	s := &Subscription{hub: h, ch: make(chan Event, buffer)}
	if len(topics) > 0 {
		s.topics = make(map[string]struct{}, len(topics))
		for _, t := range topics {
			s.topics[t] = struct{}{}
		}
	}

	h.mu.Lock()
	closed := h.closed
	if !closed {
		h.subs[s] = struct{}{}
	}
	h.mu.Unlock()
	if closed {
		s.shut()
	}
	return s
}

// Subscribers returns the number of open subscriptions.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

// Close ends every subscription: the channel of each one is closed after the
// events that it still holds. Later calls of Publish do nothing. Close can be
// called more than once.
func (h *Hub) Close() {
	h.mu.Lock()
	subs := h.subs
	h.subs = make(map[*Subscription]struct{})
	h.closed = true
	h.mu.Unlock()
	for s := range subs {
		s.shut()
	}
}

// Subscription is one reader of the hub. One goroutine reads Events. Close
// can be called from any goroutine.
type Subscription struct {
	hub *Hub
	// topics is nil for a subscription to every topic.
	topics map[string]struct{}
	ch     chan Event
	// dropped is written with mu held and read without it.
	dropped atomic.Uint64

	// mu orders the sends to ch against its close.
	mu     sync.Mutex
	closed bool
}

// Events returns the channel of the events, oldest first. The channel is
// closed when the subscription or the hub is closed.
func (s *Subscription) Events() <-chan Event {
	return s.ch
}

// Dropped returns the number of events that this subscription has lost so
// far because its queue was full. The lost events are always older than the
// events that are still in the queue.
func (s *Subscription) Dropped() uint64 {
	return s.dropped.Load()
}

// Close ends the subscription and closes its channel. It can be called more
// than once, and at the same time as Publish.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
	s.shut()
}

// wants reports whether the subscription takes events of the topic.
func (s *Subscription) wants(topic string) bool {
	if s.topics == nil {
		return true
	}
	_, ok := s.topics[topic]
	return ok
}

// deliver puts the event in the queue without waiting.
func (s *Subscription) deliver(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	for {
		select {
		case s.ch <- ev:
			return
		default:
		}
		// The queue is full, so the oldest event makes room. Only this
		// function sends, and it holds the lock. So after the receive there
		// is room, and there is room as well when the reader took an event
		// in the meantime.
		select {
		case <-s.ch:
			s.dropped.Add(1)
		default:
		}
	}
}

// shut closes the channel once.
func (s *Subscription) shut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
}
