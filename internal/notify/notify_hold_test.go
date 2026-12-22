package notify

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestARepeatedResolveDuringTheHoldKeepsTheFile proves that repeated resolves
// of one key and one prefix during the hold do not cost the file's content: a
// download's progress resolves the same key many times. The file holds a notice
// of fact A and a dismissal of fact D. The read keeps both.
func TestARepeatedResolveDuringTheHoldKeepsTheFile(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	a, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := c.Raise(t.Context(), failed(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	for range 5000 {
		h.Resolve(t.Context(), failed(3).Key)
	}
	for range 5000 {
		h.ResolvePrefix(t.Context(), "download_failed|d-0003")
	}

	held = false
	f.clock.add(2 * time.Second)
	list := h.List(t.Context())
	if !hasID(list, a.ID) {
		t.Errorf("the notice of fact A is gone after the read: %+v", list)
	}
	if _, raised, _ := h.Raise(t.Context(), failed(2)); raised {
		t.Error("the dismissal of fact D was forgotten after the read")
	}
}

// TestTheHoldBoundKeepsTheFileContent proves that more different resolves than
// the bound do not drop the file's content: a notice that no resolve named stays,
// and nothing panics.
func TestTheHoldBoundKeepsTheFileContent(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	a, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	for i := range maxDismissed + 50 {
		h.Resolve(t.Context(), fmt.Sprintf("other|%05d", i))
	}
	held = false
	f.clock.add(2 * time.Second)
	if list := h.List(t.Context()); !hasID(list, a.ID) {
		t.Errorf("the notice that no resolve named is gone after the read: %+v", list)
	}
}

// TestAJoinSendsOneReloadedEvent proves that the first call after a hold that
// joins the file sends one reloaded event, before the event of the call, and
// that a later call sends none.
func TestAJoinSendsOneReloadedEvent(t *testing.T) {
	cases := []struct {
		name  string
		call  func(h *Center)
		after string
	}{
		{"List", func(h *Center) { h.List(t.Context()) }, ""},
		{"Raise", func(h *Center) { _, _, _ = h.Raise(t.Context(), failed(2)) }, apitypes.NotifyChangeRaised + ":"},
		{"Resolve", func(h *Center) { h.Resolve(t.Context(), failed(1).Key) }, apitypes.NotifyChangeResolved + ":"},
		{"MarkAllRead", func(h *Center) { _, _ = h.MarkAllRead(t.Context()) }, apitypes.NotifyChangeRead + ":"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.open()
			if _, _, err := c.Raise(t.Context(), failed(1)); err != nil {
				t.Fatal(err)
			}
			held := true
			h := f.openHeld(&held)
			held = false
			f.clock.add(2 * time.Second)
			before := len(f.events.changes())

			tc.call(h)
			got := f.events.changes()[before:]
			if len(got) == 0 || got[0] != apitypes.NotifyChangeReloaded+":" {
				t.Fatalf("events of the first call = %v, want a reloaded event first", got)
			}
			if tc.after == "" && len(got) != 1 {
				t.Errorf("events of the first call = %v, want only the reloaded event", got)
			}
			if tc.after != "" && (len(got) != 2 || !strings.HasPrefix(got[1], tc.after)) {
				t.Errorf("events of the first call = %v, want the reloaded event, then one with the prefix %q", got, tc.after)
			}

			later := len(f.events.changes())
			h.List(t.Context())
			for _, ch := range f.events.changes()[later:] {
				if strings.HasPrefix(ch, apitypes.NotifyChangeReloaded+":") {
					t.Errorf("a second call sent %q", ch)
				}
			}
		})
	}
}

// TestAJoinWithoutContentSendsNoEvent proves that a read that settles on a
// missing or a damaged file sends no reloaded event: the list gets nothing from
// the file.
func TestAJoinWithoutContentSendsNoEvent(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		t.Run(fmt.Sprintf("damaged=%v", damaged), func(t *testing.T) {
			f := newFixture(t)
			if damaged {
				if err := os.WriteFile(f.path, []byte("not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			held := true
			h := f.openHeld(&held)
			held = false
			f.clock.add(2 * time.Second)
			h.List(t.Context())
			for _, ch := range f.events.changes() {
				if strings.HasPrefix(ch, apitypes.NotifyChangeReloaded+":") {
					t.Errorf("events = %v, want no reloaded event for a file without content", f.events.changes())
				}
			}
		})
	}
}

// TestADismissalAfterNowStillRemovesAHeldNotice proves that a notice raised
// during a hold leaves when the file dismissed its key, even when the clock
// moved back after the dismissal. The dismissal still stops a new raise.
func TestADismissalAfterNowStillRemovesAHeldNotice(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.add(-time.Hour)

	held := true
	h := f.openHeld(&held)
	if _, raised, err := h.Raise(t.Context(), failed(1)); err != nil || !raised {
		t.Fatalf("raise during the hold = %v, %v; want a notice in memory", raised, err)
	}
	held = false
	f.clock.add(2 * time.Second)
	if n := len(h.List(t.Context()).Notifications); n != 0 {
		t.Errorf("after the join the list has %d notices, want 0: the file dismissed the key", n)
	}
	if _, raised, _ := h.Raise(t.Context(), failed(1)); raised {
		t.Error("a new raise is accepted after the dismissal")
	}
}
