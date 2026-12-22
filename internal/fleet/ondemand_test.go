package fleet

import (
	"errors"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/fake"
)

// otherModel is a second demo model of the fake engine.
const otherModel = "demo-brioche-27b"

func TestSwapStartsTheModelWhenNothingRuns(t *testing.T) {
	h := newHarness(t)
	started, err := h.m.Swap(t.Context(), demoModel, "")
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if started.Model != demoModel || started.State != apitypes.InstanceStarting {
		t.Errorf("Swap = %+v, want the demo model in the state starting", started)
	}
	if ready, err := h.m.Ready(started.ID); ready || err != nil {
		t.Errorf("Ready while it starts = %v, %v; want false and no error", ready, err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
	if ready, err := h.m.Ready(started.ID); !ready || err != nil {
		t.Errorf("Ready = %v, %v; want true and no error", ready, err)
	}
}

func TestSwapGivesTheInstanceOfTheSameModel(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	got, err := h.m.Swap(t.Context(), demoModel, "")
	if err != nil || got.ID != started.ID {
		t.Fatalf("Swap = %s, %v; want the instance %s and no error", got.ID, err, started.ID)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d starts, want 1", n)
	}
}

func TestSwapStopsTheInstanceToReplace(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	got, err := h.m.Swap(t.Context(), otherModel, started.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if got.Model != otherModel || got.ID == started.ID {
		t.Errorf("Swap = %+v, want a new instance of %s", got, otherModel)
	}
	if old := h.get(started.ID); old.State != apitypes.InstanceStopped || old.Failure != nil || old.StopReason != apitypes.StopReasonSwap {
		t.Errorf("the old instance = %+v, want it stopped with no failure and the reason swap", old)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Errorf("%d stops, want 1", n)
	}
}

func TestSwapLeavesAnotherInstanceAlone(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	for _, replace := range []string{"", "i-someone2"} {
		_, err := h.m.Swap(t.Context(), otherModel, replace)
		busy := wantCode(t, err, apitypes.CodeBusy)
		if busy.Detail["instance"] != started.ID {
			t.Errorf("replace %q: detail = %v, want the instance %s", replace, busy.Detail, started.ID)
		}
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

func TestReadyFailsForAnInstanceThatEnded(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.Ready("i-nobody22")
	wantCode(t, err, apitypes.CodeInstanceNotFound)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if ready, err := h.m.Ready(started.ID); ready || err == nil {
		t.Errorf("Ready after the stop = %v, %v; want false and an error", ready, err)
	}
}

func TestServableGivesTheServedNames(t *testing.T) {
	h := newHarness(t)
	got, err := h.m.Servable(t.Context())
	if err != nil {
		t.Fatalf("Servable: %v", err)
	}
	if len(got) != len(fake.DemoModels()) || got[0].Ref.ID != demoModel || got[0].Ref.Name == "" {
		t.Errorf("Servable = %+v, want the demo models with their served names", got)
	}
}

func TestSwapNeverEvictsAPinnedModel(t *testing.T) {
	h := newHarness(t)
	h.setPolicy(0, demoModel)
	ready := h.readyDemo()
	_, err := h.m.Swap(t.Context(), otherModel, ready.ID)
	pinned := wantCode(t, err, apitypes.CodeModelPinned)
	if pinned.Detail["instance"] != ready.ID || pinned.Detail["model"] != demoModel {
		t.Errorf("detail = %v, want the instance %s and the model %s", pinned.Detail, ready.ID, demoModel)
	}
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the pinned instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

func TestPrepareLoadRefusesALoadThatThePinRefuses(t *testing.T) {
	calls := 0
	h := newHarness(t, withInstalls(false, false, &calls))
	h.setPolicy(0, demoModel)
	ready := h.readyDemo()
	searched := calls
	seq, reserved := h.reservation()

	err := h.m.PrepareLoad(t.Context(), otherModel)
	pinned := wantCode(t, err, apitypes.CodeModelPinned)
	if pinned.Detail["instance"] != ready.ID || pinned.Detail["model"] != demoModel {
		t.Errorf("detail = %v, want the instance %s and the model %s", pinned.Detail, ready.ID, demoModel)
	}
	if calls != searched {
		t.Errorf("the fleet read the copy %d more times, want none: the pin comes first", calls-searched)
	}
	if after, now := h.reservation(); after != seq || now != reserved {
		t.Errorf("start number %d to %d, reserved %v to %v; want no change", seq, after, reserved, now)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d engine processes started, want 1: the running model only", n)
	}
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the pinned instance is %s, want ready", got.State)
	}

	_, swapErr := h.m.Swap(t.Context(), otherModel, ready.ID)
	var swapped *Error
	if !errors.As(swapErr, &swapped) {
		t.Fatalf("Swap error = %v, want a *Error", swapErr)
	}
	if !reflect.DeepEqual(pinned, swapped) {
		t.Errorf("Swap error = %+v, want the same error as PrepareLoad: %+v", swapped, pinned)
	}

	h.setPolicy(0)
	if err := h.m.PrepareLoad(t.Context(), otherModel); err != nil {
		t.Errorf("PrepareLoad with the pin removed = %v, want nil", err)
	}
}

func TestPrepareLoadLetsALoadPassThatThePinDoesNotRefuse(t *testing.T) {
	t.Run("nothing runs", func(t *testing.T) {
		h := newHarness(t)
		h.setPolicy(0, demoModel)
		if err := h.m.PrepareLoad(t.Context(), otherModel); err != nil {
			t.Errorf("PrepareLoad = %v, want nil", err)
		}
	})
	t.Run("the wanted model is pinned", func(t *testing.T) {
		h := newHarness(t)
		h.setPolicy(0, otherModel)
		h.readyDemo()
		if err := h.m.PrepareLoad(t.Context(), otherModel); err != nil {
			t.Errorf("PrepareLoad = %v, want nil", err)
		}
	})
	t.Run("the pinned model is the wanted one", func(t *testing.T) {
		h := newHarness(t)
		h.setPolicy(0, demoModel)
		h.readyDemo()
		if err := h.m.PrepareLoad(t.Context(), demoModel); err != nil {
			t.Errorf("PrepareLoad = %v, want nil", err)
		}
	})
	t.Run("the pinned model still starts", func(t *testing.T) {
		h := newHarness(t)
		h.setPolicy(0, demoModel)
		h.start(nil)
		if err := h.m.PrepareLoad(t.Context(), otherModel); err != nil {
			t.Errorf("PrepareLoad = %v, want nil: the pin is read for a ready instance only", err)
		}
	})
	t.Run("a queued load has the place", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		h.setPolicy(0, demoModel)
		old := h.readyDemo()
		rig.inFlight.Store(1)
		queued, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Replace: old.ID, ReplacePinned: true})
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		if err := h.m.PrepareLoad(t.Context(), thirdModel); err != nil {
			t.Errorf("PrepareLoad during a queued load = %v, want nil: Swap answers busy", err)
		}
		if _, err := h.m.RequestStop(queued.ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		h.untilState(queued.ID, apitypes.InstanceStopped)
	})
}

func TestThePinRefusesBeforeTheArchitecture(t *testing.T) {
	h, _ := unsupportedHarness(t)
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("Start of the supported model: %v", err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
	h.setPolicy(0, otherModel)

	err = h.m.PrepareLoad(t.Context(), demoModel)
	wantCode(t, err, apitypes.CodeModelPinned)
	var loadErr *LoadError
	if errors.As(err, &loadErr) {
		t.Errorf("PrepareLoad error = %+v, want the pin error, not a *LoadError", loadErr)
	}
}

func TestSwapRefusesAPinSetAfterThePreparation(t *testing.T) {
	h := newHarness(t)
	ready := h.readyDemo()
	if err := h.m.PrepareLoad(t.Context(), otherModel); err != nil {
		t.Fatalf("PrepareLoad before the pin = %v, want nil", err)
	}
	h.setPolicy(0, demoModel)

	_, err := h.m.Swap(t.Context(), otherModel, ready.ID)
	wantCode(t, err, apitypes.CodeModelPinned)
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

func TestSwapNeverEvictsAnInstanceWithARequestInFlight(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.InFlight = func(string) int { return 1 } })
	ready := h.readyDemo()
	_, err := h.m.Swap(t.Context(), otherModel, ready.ID)
	wantCode(t, err, apitypes.CodeBusy)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the busy instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}
