package fleet

import (
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestTheSnapshotCarriesTheRequestsInFlight(t *testing.T) {
	var n atomic.Int64
	h := newHarness(t, func(d *Deps) { d.InFlight = func(string) int { return int(n.Load()) } })
	ready := h.readyDemo()
	// The event of the ready state leaves after the state file is saved, so
	// wait until it is out before the count of the events starts.
	h.eventually("the event of the ready state", func() bool {
		events := h.events.all(ready.ID)
		return len(events) > 0 && events[len(events)-1].State == apitypes.InstanceReady
	})
	// A change after the interval goes out at once.
	h.clock.moveTo(h.clock.Now().Add(inFlightEventInterval), false)
	before := len(h.events.all(ready.ID))
	n.Store(1)
	h.m.InFlightChanged(ready.ID)
	h.eventually("one event with the count 1", func() bool {
		events := h.events.all(ready.ID)
		return len(events) == before+1 && events[len(events)-1].InFlight == 1
	})
	// Changes inside the interval change the snapshot at once, and their
	// event waits for the end of the interval.
	changes, _ := h.clock.state()
	n.Store(3)
	h.m.InFlightChanged(ready.ID)
	n.Store(0)
	h.m.InFlightChanged(ready.ID)
	if got := h.get(ready.ID).InFlight; got != 0 {
		t.Fatalf("in flight = %d, want 0 at once", got)
	}
	h.untilAsleep(changes + 1)
	if got := len(h.events.all(ready.ID)); got != before+1 {
		t.Fatalf("%d events inside the interval, want none", got-before-1)
	}
	h.clock.moveTo(h.clock.Now().Add(inFlightEventInterval), true)
	h.eventually("the later event with the last count", func() bool {
		events := h.events.all(ready.ID)
		return len(events) == before+2 && events[len(events)-1].InFlight == 0
	})
}

func TestTheStateFileKeepsNoRequestInFlight(t *testing.T) {
	var n atomic.Int64
	h := newHarness(t, func(d *Deps) { d.InFlight = func(string) int { return int(n.Load()) } })
	ready := h.readyDemo()
	n.Store(2)
	h.m.InFlightChanged(ready.ID)
	if got := h.get(ready.ID).InFlight; got != 2 {
		t.Fatalf("in flight = %d, want 2", got)
	}
	if err := h.m.save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	for _, saved := range h.savedState().Instances {
		if saved.Instance.InFlight != 0 {
			t.Errorf("the state file holds %d requests in flight of %s, want 0", saved.Instance.InFlight, saved.Instance.ID)
		}
	}
}

func TestInFlightChangedOfAnUnknownInstanceDoesNothing(t *testing.T) {
	h := newHarness(t)
	h.m.InFlightChanged("i-nothing2")
	if got := h.events.all("i-nothing2"); len(got) != 0 {
		t.Errorf("%d events for an unknown instance, want none", len(got))
	}
}
