package notify

import (
	"fmt"
	"testing"
	"time"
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
