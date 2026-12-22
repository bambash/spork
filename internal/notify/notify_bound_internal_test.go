package notify

import (
	"fmt"
	"testing"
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
	if len(h.heldKeys) != 1 || len(h.heldPrefixes) != 1 || h.heldFull {
		t.Fatalf("held = %d keys, %d prefixes, full %v; want 1, 1, false", len(h.heldKeys), len(h.heldPrefixes), h.heldFull)
	}
	for i := range maxHeldNames + 50 {
		h.Resolve(t.Context(), fmt.Sprintf("other|%05d", i))
	}
	if len(h.heldKeys)+len(h.heldPrefixes) != maxHeldNames || !h.heldFull {
		t.Errorf("held names = %d, full %v; want %d and full", len(h.heldKeys)+len(h.heldPrefixes), h.heldFull, maxHeldNames)
	}
}
