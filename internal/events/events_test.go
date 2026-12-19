package events

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// The hub is the Publisher that the services get.
var _ Publisher = (*Hub)(nil)

// drain returns the events that the subscription holds now, without waiting.
func drain(s *Subscription) []Event {
	var out []Event
	for {
		select {
		case ev, ok := <-s.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

// payloads returns the Data of each event as text.
func payloads(events []Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = fmt.Sprint(ev.Data)
	}
	return out
}

func wantPayloads(t *testing.T, got []Event, want ...string) {
	t.Helper()
	have := payloads(got)
	if len(have) != len(want) {
		t.Fatalf("events = %q, want %q", have, want)
	}
	for i := range want {
		if have[i] != want[i] {
			t.Fatalf("events = %q, want %q", have, want)
		}
	}
}

// isClosed reports whether the channel of the subscription is closed and
// empty.
func isClosed(s *Subscription) bool {
	select {
	case _, ok := <-s.Events():
		return !ok
	default:
		return false
	}
}

func TestPublishDeliversByTopic(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	fleet := hub.Subscribe([]string{"fleet"}, 8)
	two := hub.Subscribe([]string{"fleet", "jobs"}, 8)
	all := hub.Subscribe(nil, 8)
	none := hub.Subscribe([]string{"vitals"}, 8)

	hub.Publish("fleet", "f1")
	hub.Publish("jobs", "j1")
	hub.Publish("fleet", "f2")
	hub.Publish("doctor", "d1")

	wantPayloads(t, drain(fleet), "f1", "f2")
	wantPayloads(t, drain(two), "f1", "j1", "f2")
	wantPayloads(t, drain(all), "f1", "j1", "f2", "d1")
	wantPayloads(t, drain(none))
}

func TestTopicMatchesByItsWholeName(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	sub := hub.Subscribe([]string{"fleet"}, 8)

	hub.Publish("fleet.changed", "longer name")
	hub.Publish("flee", "shorter name")
	hub.Publish("Fleet", "other case")
	hub.Publish("fleet", "the topic")

	wantPayloads(t, drain(sub), "the topic")
}

func TestEventCarriesTopicDataAndTime(t *testing.T) {
	at := time.Date(2031, 4, 5, 6, 7, 8, 0, time.UTC)
	hub := NewHubWithClock(func() time.Time { return at })
	defer hub.Close()
	sub := hub.Subscribe(nil, 1)

	data := map[string]int{"loaded": 2}
	hub.Publish("fleet", data)

	got := drain(sub)
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	if got[0].Topic != "fleet" {
		t.Errorf("Topic = %q, want %q", got[0].Topic, "fleet")
	}
	if !got[0].Time.Equal(at) {
		t.Errorf("Time = %v, want %v", got[0].Time, at)
	}
	if m, ok := got[0].Data.(map[string]int); !ok || m["loaded"] != 2 {
		t.Errorf("Data = %#v, want the published value", got[0].Data)
	}
}

func TestNewHubUsesTheSystemClock(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	sub := hub.Subscribe(nil, 1)

	before := time.Now()
	hub.Publish("fleet", nil)
	after := time.Now()

	got := drain(sub)
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	if got[0].Time.Before(before) || got[0].Time.After(after) {
		t.Errorf("Time = %v, want a time from %v to %v", got[0].Time, before, after)
	}
}

func TestFullQueueDropsTheOldestEvent(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	slow := hub.Subscribe(nil, 3)
	fast := hub.Subscribe(nil, 16)

	for i := 1; i <= 8; i++ {
		hub.Publish("fleet", i)
	}

	if got := slow.Dropped(); got != 5 {
		t.Errorf("Dropped() = %d, want 5", got)
	}
	wantPayloads(t, drain(slow), "6", "7", "8")
	// A slow subscriber costs the other subscribers nothing.
	if got := fast.Dropped(); got != 0 {
		t.Errorf("Dropped() of the fast subscriber = %d, want 0", got)
	}
	wantPayloads(t, drain(fast), "1", "2", "3", "4", "5", "6", "7", "8")

	// The count is a total. It keeps its value while events arrive in time.
	hub.Publish("fleet", 9)
	if got := slow.Dropped(); got != 5 {
		t.Errorf("Dropped() after a delivery in time = %d, want 5", got)
	}
	wantPayloads(t, drain(slow), "9")
}

func TestBufferIsAtLeastOne(t *testing.T) {
	for _, buffer := range []int{0, -4} {
		hub := NewHub()
		sub := hub.Subscribe(nil, buffer)
		hub.Publish("fleet", "first")
		hub.Publish("fleet", "second")
		if got := sub.Dropped(); got != 1 {
			t.Errorf("buffer %d: Dropped() = %d, want 1", buffer, got)
		}
		wantPayloads(t, drain(sub), "second")
		hub.Close()
	}
}

// A publisher must return although nobody reads. The test fails by its
// timeout when Publish waits.
func TestPublishNeverWaitsForASubscriber(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	sub := hub.Subscribe(nil, 2)

	const count = 10000
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range count {
			hub.Publish("fleet", i)
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Publish waited for a subscriber that does not read")
	}
	if got := sub.Dropped(); got != count-2 {
		t.Errorf("Dropped() = %d, want %d", got, count-2)
	}
}

func TestSubscriptionClose(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	sub := hub.Subscribe(nil, 4)
	other := hub.Subscribe(nil, 4)
	if got := hub.Subscribers(); got != 2 {
		t.Fatalf("Subscribers() = %d, want 2", got)
	}

	hub.Publish("fleet", "before")
	sub.Close()
	sub.Close()
	if got := hub.Subscribers(); got != 1 {
		t.Errorf("Subscribers() after Close = %d, want 1", got)
	}
	hub.Publish("fleet", "after")

	// The reader still gets what was queued, and then the end.
	wantPayloads(t, drain(sub), "before")
	if !isClosed(sub) {
		t.Error("the channel of a closed subscription is still open")
	}
	wantPayloads(t, drain(other), "before", "after")
}

func TestHubCloseEndsEverySubscription(t *testing.T) {
	hub := NewHub()
	a := hub.Subscribe(nil, 4)
	b := hub.Subscribe([]string{"fleet"}, 4)
	hub.Publish("fleet", "last")

	hub.Close()
	hub.Close()

	for name, sub := range map[string]*Subscription{"a": a, "b": b} {
		wantPayloads(t, drain(sub), "last")
		if !isClosed(sub) {
			t.Errorf("subscription %s is still open after the hub closed", name)
		}
	}
	if got := hub.Subscribers(); got != 0 {
		t.Errorf("Subscribers() after Close = %d, want 0", got)
	}

	// Nothing panics and nothing is delivered after the close.
	hub.Publish("fleet", "too late")
	a.Close()
	late := hub.Subscribe(nil, 4)
	if !isClosed(late) {
		t.Error("a subscription to a closed hub is open")
	}
	if got := hub.Subscribers(); got != 0 {
		t.Errorf("Subscribers() after a late Subscribe = %d, want 0", got)
	}
	late.Close()
}

// The race detector checks this test: publishers, readers, new and closed
// subscriptions and the close of the hub all run at once.
func TestManyGoroutinesAtOnce(t *testing.T) {
	hub := NewHub()
	const publishers, readers, perPublisher = 4, 6, 500

	var wg sync.WaitGroup
	for p := range publishers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perPublisher {
				hub.Publish([]string{"fleet", "jobs"}[i%2], p*perPublisher+i)
			}
		}()
	}
	for r := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var topics []string
			if r%2 == 0 {
				topics = []string{"fleet"}
			}
			sub := hub.Subscribe(topics, 1+r)
			seen := 0
			for range sub.Events() {
				seen++
				_ = sub.Dropped()
				// Some readers leave early, the others stay to the end.
				if r%3 == 0 && seen == 10 {
					sub.Close()
				}
			}
		}()
	}
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub := hub.Subscribe(nil, 1)
			_ = hub.Subscribers()
			sub.Close()
		}()
	}

	// The readers that stay end only when the hub closes.
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		time.Sleep(20 * time.Millisecond)
		hub.Close()
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the goroutines did not end after the hub closed")
	}
	<-closed
	if got := hub.Subscribers(); got != 0 {
		t.Errorf("Subscribers() at the end = %d, want 0", got)
	}
}

// Every event is delivered or counted as dropped, and the delivered ones
// keep their order.
func TestSlowReaderLosesOnlyWhatDroppedCounts(t *testing.T) {
	hub := NewHub()
	sub := hub.Subscribe(nil, 4)

	const count = 2000
	var got []int
	read := make(chan struct{})
	go func() {
		defer close(read)
		for ev := range sub.Events() {
			got = append(got, ev.Data.(int))
		}
	}()
	for i := range count {
		hub.Publish("fleet", i)
	}
	hub.Close()
	<-read

	if total := uint64(len(got)) + sub.Dropped(); total != count {
		t.Errorf("delivered %d and dropped %d, which is %d of %d events", len(got), sub.Dropped(), total, count)
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("event %d came after event %d", got[i], got[i-1])
		}
	}
	// The newest event is never the one that is dropped.
	if len(got) == 0 || got[len(got)-1] != count-1 {
		t.Errorf("the last delivered event is not the last published one")
	}
}
