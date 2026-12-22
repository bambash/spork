package fleet

import (
	"context"
	"errors"
	"os"
	"testing"
)

// A damaged state file that another program holds can be read, but it cannot
// be renamed. The start is refused, as for a file that cannot be read, and the
// file stays. The store waits for a held file for about one second, and the
// test does not depend on that length.
func TestADamagedStateThatIsHeldStopsTheStart(t *testing.T) {
	const damaged = "this is not a state file\n"
	h, deps := damagedFleet(t, damaged)

	// os.Open shares reads and writes but not deletes, so the rename fails.
	holder, err := os.Open(h.statePath())
	if err != nil {
		t.Fatalf("hold the state file: %v", err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			holder.Close()
		}
	})

	m, err := New(deps)
	if m != nil {
		t.Error("New returned a fleet for a held damaged state file")
	}
	if !errors.Is(err, ErrStateNotRead) {
		t.Fatalf("New error = %v, want ErrStateNotRead", err)
	}
	released = true
	if err := holder.Close(); err != nil {
		t.Fatalf("release the state file: %v", err)
	}
	if after, err := os.ReadFile(h.statePath()); err != nil || string(after) != damaged {
		t.Errorf("the state file = %q, %v; want the damaged content", after, err)
	}

	// After the hold, the next start moves the file aside and starts.
	next, err := New(deps)
	if err != nil {
		t.Fatalf("New after the hold: %v", err)
	}
	if err := next.Close(context.Background()); err != nil {
		t.Errorf("close the fleet: %v", err)
	}
}
