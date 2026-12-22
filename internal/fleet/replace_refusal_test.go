package fleet

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestARefusedPortOfAQueuedLoadUnloadsNothing: when no port is free for the new
// engine, the load fails after the wait, before the unload. The loaded model
// stays ready, and nothing is stopped.
func TestARefusedPortOfAQueuedLoadUnloadsNothing(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	for p := testPortMin; p <= testPortMax; p++ {
		h.busyPorts[p] = true
	}

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	if failed.Failure == nil || failed.Failure.Code != apitypes.CodeNoFreePort {
		t.Fatalf("failure = %+v, want the code %s", failed.Failure, apitypes.CodeNoFreePort)
	}
	if failed.Replaces == nil || failed.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started", failed.Replaces)
	}
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	wantHoldsReleased(h, rig)
}
