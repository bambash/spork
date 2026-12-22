package notify

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestTheHeldNamesStayBounded proves the sizes of the sets of a hold: a repeat
// adds nothing, and distinct names stop at the bound.
func TestTheHeldNamesStayBounded(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	if _, _, err := c.Raise(t.Context(), failed(1)); err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	for range 5000 {
		h.Resolve(t.Context(), "same|key")
		h.ResolvePrefix(t.Context(), "same|")
	}
	if len(h.heldKeys) != 1 || len(h.heldPrefixes) != 1 || h.heldNamesFull {
		t.Fatalf("held = %d keys, %d prefixes, full %v; want 1, 1, false", len(h.heldKeys), len(h.heldPrefixes), h.heldNamesFull)
	}
	for i := range maxHeldNames + 50 {
		h.Resolve(t.Context(), fmt.Sprintf("other|%05d", i))
	}
	if len(h.heldKeys)+len(h.heldPrefixes) != maxHeldNames || !h.heldNamesFull {
		t.Errorf("held names = %d, full %v; want %d and full", len(h.heldKeys)+len(h.heldPrefixes), h.heldNamesFull, maxHeldNames)
	}
}

// TestAFullPredicateBoundStillKeepsKeys proves that a full bound of the
// predicates does not stop the keys: a key resolved after that bound is kept,
// so its notice goes when the file is read, and the warning names the bound.
func TestAFullPredicateBoundStillKeepsKeys(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	a, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	none := func(string) bool { return false }
	for range maxHeldPredicates + 50 {
		h.resolve(t.Context(), none)
	}
	h.Resolve(t.Context(), failed(1).Key)
	if len(h.heldPreds) != maxHeldPredicates || !h.heldPredsFull || h.heldNamesFull {
		t.Fatalf("held predicates = %d, predicates full %v, names full %v; want %d, true, false",
			len(h.heldPreds), h.heldPredsFull, h.heldNamesFull, maxHeldPredicates)
	}

	held = false
	f.clock.add(2 * time.Second)
	if hasID(h.List(t.Context()), a.ID) {
		t.Error("the notice of a key that was resolved during the hold shows after the read")
	}
	if n := strings.Count(f.logs.String(), "bound=predicates"); n != 1 {
		t.Errorf("the warnings of the predicate bound = %d, want 1", n)
	}
}

// TestAFullNameBoundStillKeepsPredicates proves that a full bound of the keys
// does not stop the predicates: a predicate that matches the notice after that
// bound is kept, so the notice goes when the file is read.
func TestAFullNameBoundStillKeepsPredicates(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	a, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	for i := range maxHeldNames + 50 {
		h.Resolve(t.Context(), fmt.Sprintf("other|%05d", i))
	}
	h.resolve(t.Context(), func(k string) bool { return k == failed(1).Key })
	if len(h.heldPreds) != 1 || !h.heldNamesFull || h.heldPredsFull {
		t.Fatalf("held predicates = %d, names full %v, predicates full %v; want 1, true, false",
			len(h.heldPreds), h.heldNamesFull, h.heldPredsFull)
	}

	held = false
	f.clock.add(2 * time.Second)
	if hasID(h.List(t.Context()), a.ID) {
		t.Error("the notice that a predicate matched during the hold shows after the read")
	}
	if n := strings.Count(f.logs.String(), "bound=names"); n != 1 {
		t.Errorf("the warnings of the name bound = %d, want 1", n)
	}
}
