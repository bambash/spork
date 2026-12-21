package fleet

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestSwapReservesBeforeItStopsTheOldModel: the prep check runs while the
// old model still runs, and before the stop. Every check sees no stop yet,
// so no job can start after the stop and before the reservation.
func TestSwapReservesBeforeItStopsTheOldModel(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	var stopsAtCheck []int
	h.m.SetPrepCheck(func() (bool, string) {
		stopsAtCheck = append(stopsAtCheck, len(h.procs.stops()))
		return false, ""
	})
	if _, err := h.m.Swap(t.Context(), otherModel, started.ID); err != nil {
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
	_, err := h.m.Swap(t.Context(), otherModel, started.ID)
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
	_, err := h.m.Swap(t.Context(), otherModel, started.ID)
	if err == nil {
		t.Fatal("Swap succeeded, want the stop failure")
	}
	var failed *LoadError
	if errors.As(err, &failed) {
		t.Errorf("Swap error = %v, want a stop failure that is not a *LoadError", err)
	}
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
