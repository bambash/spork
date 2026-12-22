package fleet

import (
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// TestAReplacementAfterCancelQueuedIsRefusedAndUnloadsNothing: once a stop has
// begun, a replacement is refused with the closed error. The loaded model stays
// ready, and nothing is stopped or held.
func TestAReplacementAfterCancelQueuedIsRefusedAndUnloadsNothing(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()

	h.m.CancelQueued()
	_, err := h.replaceWith(otherModel, old.ID)
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("replace after the stop began: %v, want the closed error", err)
	}
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	if len(rig.holds) != 0 {
		t.Fatalf("holds = %v, want none", rig.holds)
	}
	h.wantNoQueued(rig)
}

// TestASecondLoadDuringTheUnloadNamesTheQueuedLoad: while the queued load
// unloads the old model, a second load is busy, and the answer names the
// queued instance.
func TestASecondLoadDuringTheUnloadNamesTheQueuedLoad(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	t.Cleanup(func() { releaseStopGate(h) })

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.eventually("the stop of the old model", func() bool { return len(h.procs.stops()) == 1 })

	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeBusy)
	if coded.Detail["instance"] != queued.ID {
		t.Fatalf("busy names %v, want the queued instance %s", coded.Detail["instance"], queued.ID)
	}
	releaseStopGate(h)
	h.untilState(queued.ID, apitypes.InstanceReady)
	wantHoldsReleased(h, rig)
}

// TestAFailedQueuedLoadLogsItsCauseMasked: a failed queued load writes its
// cause to the log, and the engine key in the cause is masked there.
func TestAFailedQueuedLoadLogsItsCauseMasked(t *testing.T) {
	h, _ := newReplaceRig(t)
	const secret = "k3y-s3cret-value-7f2a"
	w := &instance{id: "i-logtest", snap: apitypes.Instance{
		ID: "i-logtest", Model: otherModel,
		Replaces: &apitypes.InstanceReplaces{Instance: "i-old", Model: demoModel, Unload: apitypes.ReplaceUnloadDone},
	}}
	cause := maskedError{doing: "start the engine process", err: errors.New("the engine printed " + secret), key: engine.NewSecret(secret)}

	h.m.endQueued(w, cause)

	logged := h.logs.String()
	if strings.Contains(logged, secret) {
		t.Fatalf("the log holds the engine key:\n%s", logged)
	}
	if !strings.Contains(logged, "a queued load failed") || !strings.Contains(logged, "i-logtest") {
		t.Fatalf("the log lacks the failure of the queued load:\n%s", logged)
	}
	if !strings.Contains(logged, engine.Mask) {
		t.Fatalf("the log has no mask where the key was:\n%s", logged)
	}
}
