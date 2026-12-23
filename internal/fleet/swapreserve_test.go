package fleet

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// TestSwapReservesBeforeItStopsTheOldModel: the prep check runs while the
// old model still runs, and before the stop. Every check sees no stop yet,
// so no job can start after the stop and before the reservation.
func TestSwapReservesBeforeItStopsTheOldModel(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	// The check runs under the lock of the fleet, so this append needs no
	// lock of its own. The test reads the slice after Swap returns.
	var stopsAtCheck []int
	h.m.SetPrepCheck(func() (bool, string) {
		stopsAtCheck = append(stopsAtCheck, len(h.procs.stops()))
		return false, ""
	})
	if _, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID); err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if len(stopsAtCheck) < 2 {
		t.Fatalf("the prep check ran %d times, want at least 2: the check of Swap and the reservation", len(stopsAtCheck))
	}
	for i, stops := range stopsAtCheck {
		if stops != 0 {
			t.Errorf("check %d ran after %d stops, want none before the reservation", i, stops)
		}
	}
	if old := h.get(started.ID); old.StopReason != apitypes.StopReasonSwap {
		t.Errorf("the old instance has the stop reason %q, want %q", old.StopReason, apitypes.StopReasonSwap)
	}
}

// TestSwapRefusedForAConversionLeavesTheOldModelServing: the check of Swap
// sees no job, and the reservation sees one. The swap then fails before the
// old model stops, and the old model keeps serving.
func TestSwapRefusedForAConversionLeavesTheOldModelServing(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	var calls atomic.Int32
	h.m.SetPrepCheck(func() (bool, string) {
		if calls.Add(1) == 1 {
			return false, ""
		}
		return true, testPrepJob
	})
	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID)
	var failed *LoadError
	if !errors.As(err, &failed) {
		t.Fatalf("Swap error = %v, want a *LoadError", err)
	}
	if failed.Class != prepLoadClass || failed.Code != apitypes.CodePrepJobRunning || failed.Marked {
		t.Errorf("LoadError = %+v, want the class %s, the code %s and no mark", failed, prepLoadClass, apitypes.CodePrepJobRunning)
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the old instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d engine processes started, want 1", n)
	}
	if n := h.m.Occupied(); n != 1 {
		t.Errorf("Occupied = %d, want 1: the old instance and no reservation", n)
	}
	h.m.mu.Lock()
	reserved := h.m.reserved
	h.m.mu.Unlock()
	if reserved {
		t.Error("the place is still reserved after the refused swap")
	}
}

// TestSwapGivesBackItsPlaceWhenTheStopFails: the stop of the old model fails
// after the reservation. No new engine starts, and the place is free again.
func TestSwapGivesBackItsPlaceWhenTheStopFails(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	h.procs.set(func(p *fakeProcs) { p.stopErr = errors.New("invented stop failure") })
	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID)
	if err == nil {
		t.Fatal("Swap succeeded, want the stop failure")
	}
	// The end of the old engine is not confirmed, so the refusal names that
	// (see TestASwapWhoseStopFailsNamesTheReason).
	wantStuckLoad(t, err, otherModel)
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d engine processes started, want 1: no new engine after a failed stop", n)
	}
	h.m.mu.Lock()
	reserved := h.m.reserved
	h.m.mu.Unlock()
	if reserved {
		t.Error("the place is still reserved after the failed stop")
	}
}

// TestSwapRefusedWhenARequestIsAdmittedAfterTheFirstCheck: a gateway request
// that is admitted after the first check of the swap, and before the stop, is
// not cut. The swap is refused with the busy error of the first check, the old
// model keeps serving, and the place is released.
func TestSwapRefusedWhenARequestIsAdmittedAfterTheFirstCheck(t *testing.T) {
	var admitted atomic.Bool
	h := newHarness(t, func(d *Deps) {
		d.InFlight = func(string) int {
			if admitted.Load() {
				return 1
			}
			return 0
		}
	})
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	// The first call of the check is the check of Swap, and the second is the
	// reservation. The request is admitted in between.
	var calls atomic.Int32
	h.m.SetPrepCheck(func() (bool, string) {
		if calls.Add(1) == 2 {
			admitted.Store(true)
		}
		return false, ""
	})
	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID)
	busy := wantCode(t, err, apitypes.CodeBusy)
	if busy.Detail["instance"] != started.ID {
		t.Errorf("detail = %v, want the instance %s", busy.Detail, started.ID)
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the old instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	h.m.mu.Lock()
	reserved := h.m.reserved
	h.m.mu.Unlock()
	if reserved {
		t.Error("the place is still reserved after the refused swap")
	}

	// The request ends, and the same swap now goes through: the place was
	// released.
	admitted.Store(false)
	if _, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID); err != nil {
		t.Fatalf("Swap after the request ended: %v", err)
	}
}

// stopGatedSwap starts a swap whose stop of the old model is held by the stop
// gate, and waits until the stop is under way. It returns the channel that
// receives the error of the swap.
func stopGatedSwap(t *testing.T, h *harness, oldID, model string) <-chan error {
	t.Helper()
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	t.Cleanup(func() { releaseStopGate(h) })
	done := make(chan error, 1)
	go func() {
		_, err := h.m.Swap(t.Context(), Want{Model: model}, oldID)
		done <- err
	}()
	h.eventually("the stop of the old model", func() bool { return len(h.procs.stops()) == 1 })
	return done
}

// releaseStopGate lets the held stop go on. It is safe to call more than once.
func releaseStopGate(h *harness) {
	h.procs.set(func(p *fakeProcs) {
		if p.stopGate != nil {
			close(p.stopGate)
			p.stopGate = nil
		}
	})
}

// waitSwap waits for the result of a swap that the test started.
func waitSwap(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testWait):
		t.Fatal("the swap did not return")
		return nil
	}
}

// TestDuringTheStopOfASwapTheWorkbenchAndASecondSwapGetBusy: while the stop of
// the old model is held, a plain start and a second swap get busy with no
// instance named, and the fleet counts the reservation as occupied.
func TestDuringTheStopOfASwapTheWorkbenchAndASecondSwapGetBusy(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	done := stopGatedSwap(t, h, started.ID, otherModel)

	if n := h.m.Occupied(); n == 0 {
		t.Error("Occupied = 0 during the stop of a swap, want the reservation counted")
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: thirdModel})
	busy := wantCode(t, err, apitypes.CodeBusy)
	if _, named := busy.Detail["instance"]; named {
		t.Errorf("busy detail = %v, want no instance named", busy.Detail)
	}
	_, err = h.m.Swap(t.Context(), Want{Model: thirdModel}, started.ID)
	wantCode(t, err, apitypes.CodeBusy)

	releaseStopGate(h)
	if err := waitSwap(t, done); err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if n := h.m.Occupied(); n == 0 {
		t.Error("Occupied = 0 after the swap, want the new instance counted")
	}
}

// TestCloseDuringTheStopOfASwapEndsTheSwap: a stop of the old model that does
// not end does not hold the swap when the fleet closes.
func TestCloseDuringTheStopOfASwapEndsTheSwap(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	done := stopGatedSwap(t, h, started.ID, otherModel)

	// Close waits for the held stop only until its context ends. Cancelling
	// that context is the shutdown that the test models.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	closed := make(chan error, 1)
	go func() { closed <- h.m.Close(ctx) }()
	cancel()
	if err := waitSwap(t, done); err == nil {
		t.Error("Swap succeeded, want an error when the fleet closes during its stop")
	}
	select {
	case <-closed:
	case <-time.After(testWait):
		t.Fatal("Close did not return")
	}
}

// TestSwapComebackUnderTheNewOrder: the old model stops, the new load then
// fails, and the old model is started again. The failed instance stays listed
// with its failure.
func TestSwapComebackUnderTheNewOrder(t *testing.T) {
	h := newHarness(t)
	old := h.untilState(h.start(nil).ID, apitypes.InstanceReady)
	h.refuse(otherModel)

	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	failed := h.ended(swapped.ID)
	wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	if got := h.get(old.ID); got.State != apitypes.InstanceStopped || got.StopReason != apitypes.StopReasonSwap {
		t.Errorf("the old instance = %+v, want it stopped with the reason swap", got)
	}

	back := h.newest()
	if back.Model != demoModel || back.StartReason != apitypes.StartReasonSwapFailed {
		t.Fatalf("the newest instance = %+v, want %s again with the start reason %s", back, demoModel, apitypes.StartReasonSwapFailed)
	}
	h.untilState(back.ID, apitypes.InstanceReady)
	if listed := h.get(failed.ID); listed.Failure == nil {
		t.Error("the failed instance is not listed with its failure")
	}
	h.wantStarts(3)
}
