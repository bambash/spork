package fleet

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/proc"
)

// releaseStartGate lets a held start go on. It is safe to call more than once.
func releaseStartGate(h *harness) {
	h.procs.set(func(p *fakeProcs) {
		if p.startGate != nil {
			close(p.startGate)
			p.startGate = nil
		}
	})
}

// wantHoldsReleased waits until no hold of the rig stands. The release comes
// just after the load is ready, so the look waits for it.
func wantHoldsReleased(h *harness, rig *replaceRig) {
	h.t.Helper()
	h.eventually("the hold of the gateway is released", func() bool { return !rig.anyHeld() })
}

// TestAFitRefusedReplacementIsRefusedBeforeTheWait: a replacement whose model
// will not fit is refused before anything waits. The old model stays ready,
// no hold is taken, and nothing is stopped.
func TestAFitRefusedReplacementIsRefusedBeforeTheWait(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	rig := newRigCounts()
	// The machine reading is kept by the start of the loaded model, so the
	// sample is in place before that start.
	h, samples := mixedHarness(t, []ModelEntry{entry}, func(d *Deps) {
		d.InFlight = func(string) int { return 0 }
		d.Hold = func(id string) func() {
			rig.mu.Lock()
			rig.holds = append(rig.holds, id)
			rig.held[id]++
			rig.mu.Unlock()
			return func() {}
		}
	})
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(8 * fitGiBTest)
	sample.Memory.CommitChargeBytes = ptrInt(79 * fitGiBTest)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)
	old := h.readyDemo()

	_, err := h.m.Start(t.Context(), StartRequest{
		Model:   fitModelName,
		Options: map[string]any{"resident-budget-gib": 8, "kv-pool": "full"},
		Replace: old.ID,
	})
	wantCode(t, err, apitypes.CodeModelWontFit)
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the running instance is %s after the refusal, want ready", got.State)
	}
	if len(rig.holds) != 0 {
		t.Fatalf("holds = %v, want none: the refusal came before the wait", rig.holds)
	}
	h.wantNoQueued(nil)
}

// TestAFailedLoadAfterAReplacementBringsNothingBack: the new engine fails to
// start after the old model is unloaded. Nothing comes back, the answer says
// the old model was unloaded, and the fleet is free for the next start.
func TestAFailedLoadAfterAReplacementBringsNothingBack(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	h.procs.set(func(p *fakeProcs) { p.startErr = errors.New("the engine would not start") })

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	if failed.Replaces == nil || failed.Replaces.Unload != apitypes.ReplaceUnloadDone {
		t.Fatalf("unload = %+v, want done: the old model was unloaded", failed.Replaces)
	}
	if got := h.get(old.ID); got.State != apitypes.InstanceStopped {
		t.Fatalf("old instance is %s, want stopped", got.State)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1: the unload only", n)
	}
	wantHoldsReleased(h, rig)

	// The fleet is free, and the old model is not loaded again.
	h.procs.set(func(p *fakeProcs) { p.startErr = nil })
	next, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if err != nil {
		t.Fatalf("the next start after the failed load: %v", err)
	}
	for _, in := range h.m.List() {
		if in.ID != next.ID && in.Model == demoModel && (in.State == apitypes.InstanceReady || in.State == apitypes.InstanceStarting) {
			t.Fatalf("the old model comes back as %s", in.ID)
		}
	}
}

// TestAnUnconfirmedUnloadStartsNothing: the old engine does not end. The
// unload is marked started, the load fails with the code of the unconfirmed
// stop, and the new model does not start beside the old one.
func TestAnUnconfirmedUnloadStartsNothing(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	oldProc := h.procs.last()
	h.procs.set(func(p *fakeProcs) {
		p.stopErrOf = map[proc.Identity]error{oldProc.id: errors.New("the process would not end")}
	})

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	if failed.Failure == nil || failed.Failure.Code != apitypes.CodeBusy {
		t.Fatalf("failure = %+v, want the code %s of the unconfirmed stop", failed.Failure, apitypes.CodeBusy)
	}
	if failed.Replaces == nil || failed.Replaces.Unload != apitypes.ReplaceUnloadStarted {
		t.Fatalf("unload = %+v, want started: the unload began and did not end", failed.Replaces)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Fatalf("%d engine processes started, want 1: the new model did not start beside the old one", n)
	}
	wantHoldsReleased(h, rig)
}

// TestCancelAtTheStartOfTheProcessAfterTheUnloadEndsIt: the cancel comes after
// the unload, while the new process is starting. The new process ends, the
// load stops without a failure, and nothing is loaded.
func TestCancelAtTheStartOfTheProcessAfterTheUnloadEndsIt(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.startGate = gate })
	t.Cleanup(func() { releaseStartGate(h) })

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.until("the new process is starting", func() bool { return len(h.procs.specs()) == 2 })
	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	releaseStartGate(h)

	ended := h.untilState(queued.ID, apitypes.InstanceStopped)
	if ended.Failure != nil {
		t.Fatalf("failure = %+v, want none for a cancel", ended.Failure)
	}
	if ended.Replaces == nil || ended.Replaces.Unload != apitypes.ReplaceUnloadDone {
		t.Fatalf("unload = %+v, want done: the unload had begun", ended.Replaces)
	}
	if n := h.procs.running(); n != 0 {
		t.Fatalf("%d engine processes run, want none", n)
	}
	wantHoldsReleased(h, rig)
}

// TestAReloadOfTheSameModelWithNewSettings: a replacement of the loaded model
// by the same model loads it with the new settings.
func TestAReloadOfTheSameModelWithNewSettings(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	queued, err := h.m.Start(t.Context(), StartRequest{
		Model:   demoModel,
		Options: map[string]any{"load-time": 0.2},
		Replace: old.ID,
	})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	h.until("the reloaded model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	got := h.get(queued.ID)
	if got.Model != demoModel || got.Settings["load-time"] == nil {
		t.Fatalf("reloaded instance = model %s settings %v, want %s with the new settings", got.Model, got.Settings, demoModel)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1", n)
	}
	wantHoldsReleased(h, rig)
}

// TestSwapDuringTheWaitReturnsTheQueuedInstance: the gateway's load on demand
// of the queued model gets the queued instance, and a swap of another model
// is busy with it. Nothing is unloaded for either.
func TestSwapDuringTheWaitReturnsTheQueuedInstance(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}

	same, err := h.m.Swap(t.Context(), Want{Model: otherModel}, "")
	if err != nil {
		t.Fatalf("swap of the queued model: %v", err)
	}
	if same.ID != queued.ID || same.State != apitypes.InstanceQueued {
		t.Fatalf("swap of the queued model = %s in %s, want the queued instance %s", same.ID, same.State, queued.ID)
	}
	_, err = h.m.Swap(t.Context(), Want{Model: demoModel}, old.ID)
	wantCode(t, err, apitypes.CodeBusy)
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	h.untilState(queued.ID, apitypes.InstanceStopped)
}

// TestAPlainStartAtTheSameTimeAsTheWaitIsBusy: a plain start and a replacement
// run at the same time, released by one channel. The replacement is queued,
// and the plain start is busy. The wait goes on.
func TestAPlainStartAtTheSameTimeAsTheWaitIsBusy(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)

	type answer struct {
		snap apitypes.Instance
		err  error
	}
	replaced := make(chan answer, 1)
	plain := make(chan answer, 1)
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-release
		snap, err := h.replaceWith(otherModel, old.ID)
		replaced <- answer{snap, err}
	}()
	go func() {
		defer wg.Done()
		<-release
		snap, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
		plain <- answer{snap, err}
	}()
	close(release)
	wg.Wait()

	r := <-replaced
	if r.err != nil || r.snap.State != apitypes.InstanceQueued {
		t.Fatalf("replacement = %+v, %v; want queued", r.snap, r.err)
	}
	p := <-plain
	wantCode(t, p.err, apitypes.CodeBusy)
	if got := h.get(r.snap.ID); got.State != apitypes.InstanceQueued {
		t.Fatalf("the queued load is %s after the plain start, want queued", got.State)
	}
	if _, err := h.m.RequestStop(r.snap.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	h.untilState(r.snap.ID, apitypes.InstanceStopped)
	wantHoldsReleased(h, rig)
}

// TestAnIdleUnloadOfTheOldModelDuringTheWaitStartsTheLoad: the idle watcher
// unloads the old model while a replacement waits for it. The load then starts
// at once, and it loads nothing more.
func TestAnIdleUnloadOfTheOldModelDuringTheWaitStartsTheLoad(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	h.elapse(2 * time.Minute)
	changes, _ := h.clock.state()
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	// The queued load has read the count and sleeps. The clock does not move,
	// so it stays asleep.
	h.untilAsleep(changes + 1)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	t.Cleanup(func() { releaseStopGate(h) })

	rig.inFlight.Store(0)
	h.setPolicy(1)
	h.eventually("the idle unload of the old model", func() bool { return len(h.procs.stops()) == 1 })
	// A request can arrive between the watcher's read of the count and its
	// stop. The count of a model that stops must not end the queued load.
	rig.inFlight.Store(1)
	h.elapse(replaceWaitMax + time.Second)
	releaseStopGate(h)

	h.untilState(queued.ID, apitypes.InstanceReady)
	got := h.get(old.ID)
	if got.State != apitypes.InstanceStopped || got.StopReason != apitypes.StopReasonIdle {
		t.Fatalf("old instance = %s stopped for %q, want stopped for idle", got.State, got.StopReason)
	}
	now := h.get(queued.ID)
	if now.Replaces == nil || now.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started: this load unloaded nothing", now.Replaces)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1: the idle unload only", n)
	}
	h.wantNoQueued(rig)
}

// TestAThirdModelOnDemandDuringTheWaitIsBusy: while a replacement waits, a swap
// of a third model is busy with the queued load. Nothing is stopped, and the
// old model stays ready.
func TestAThirdModelOnDemandDuringTheWaitIsBusy(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}

	_, err = h.m.Swap(t.Context(), Want{Model: thirdModel}, old.ID)
	coded := wantCode(t, err, apitypes.CodeBusy)
	if coded.Detail["instance"] != queued.ID {
		t.Errorf("detail = %v, want the queued instance %s", coded.Detail, queued.ID)
	}
	h.wantNoStops()
	if n := len(h.procs.specs()); n != 1 {
		t.Fatalf("%d engine processes started, want 1: the third model did not start", n)
	}
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	if got := h.get(queued.ID); got.State != apitypes.InstanceQueued {
		t.Fatalf("queued load is %s, want queued", got.State)
	}

	rig.inFlight.Store(0)
	h.untilState(queued.ID, apitypes.InstanceReady)
	for _, in := range h.m.List() {
		if in.Model == thirdModel {
			t.Fatalf("instance %s of the third model exists, want none", in.ID)
		}
	}
	h.wantNoQueued(rig)
}

// TestCancelLoadStopsOnlyAQueuedLoad: CancelLoad stops a queued load and
// changes nothing for a load in any other state. A queued load whose unload has
// started is in the same position: TestCancelLoadAtEachStepOfTheUnload covers
// it, with the steps of the unload.
func TestCancelLoadStopsOnlyAQueuedLoad(t *testing.T) {
	t.Run("queued", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		rig.inFlight.Store(1)
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceStopping {
			t.Fatalf("answer = %s, want stopping", answer.State)
		}
		ended := h.untilState(queued.ID, apitypes.InstanceStopped)
		if ended.Failure != nil {
			t.Fatalf("failure = %+v, want none for a cancel", ended.Failure)
		}
		if got := h.get(old.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("old instance is %s, want ready", got.State)
		}
		h.wantNoStops()
		wantHoldsReleased(h, rig)
	})

	t.Run("loading", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		h.untilState(queued.ID, apitypes.InstanceLoading)
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceLoading {
			t.Fatalf("answer = %s, want loading: a load that has started is not canceled", answer.State)
		}
		h.untilState(queued.ID, apitypes.InstanceReady)
		wantHoldsReleased(h, rig)
	})

	t.Run("ready", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		h.untilState(queued.ID, apitypes.InstanceReady)
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceReady {
			t.Fatalf("answer = %s, want ready", answer.State)
		}
		if got := h.get(queued.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("ready model is %s after the cancel, want ready", got.State)
		}
		if n := len(h.procs.stops()); n != 1 {
			t.Fatalf("%d stops, want 1: the unload of the old model only", n)
		}
		wantHoldsReleased(h, rig)
	})

	t.Run("ended", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		rig.inFlight.Store(1)
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		if _, err := h.m.CancelLoad(queued.ID); err != nil {
			t.Fatalf("first CancelLoad: %v", err)
		}
		h.untilState(queued.ID, apitypes.InstanceStopped)
		again, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("second CancelLoad: %v", err)
		}
		if again.State != apitypes.InstanceStopped {
			t.Fatalf("second answer = %s, want stopped: the load has ended", again.State)
		}
		wantHoldsReleased(h, rig)
	})

	t.Run("unknown", func(t *testing.T) {
		h, _ := newReplaceRig(t)
		_, err := h.m.CancelLoad("i-missing")
		wantCode(t, err, apitypes.CodeInstanceNotFound)
	})
}

// TestTheOldEngineDyingReleasesTheHold: the old engine dies during the wait.
// The load starts at once, unloads nothing, and the hold is released.
func TestTheOldEngineDyingReleasesTheHold(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	oldProc := h.procs.last()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.procs.exit(oldProc.id, 1)
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	wantHoldsReleased(h, rig)
	if got := h.get(queued.ID); got.Replaces == nil || got.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started", got.Replaces)
	}
}

// holdTheCountRead returns a rig whose first read of the count of a held
// instance waits at a gate. reading closes when the read is reached. open ends
// the wait; it is safe to call more than once, and the test calls it at its end.
func holdTheCountRead(t *testing.T) (h *harness, rig *replaceRig, reading <-chan struct{}, open func()) {
	t.Helper()
	readingCh, gate := make(chan struct{}), make(chan struct{})
	var once, openOnce sync.Once
	open = func() { openOnce.Do(func() { close(gate) }) }
	h, rig = newReplaceRig(t, func(d *Deps) {
		count := d.InFlight
		d.InFlight = func(id string) int {
			n := count(id)
			if rig.heldOf(id) > 0 {
				once.Do(func() { close(readingCh); <-gate })
			}
			return n
		}
	})
	t.Cleanup(open)
	return h, rig, readingCh, open
}

// waitOpen waits until the channel closes, and fails the test when it does not
// close in time.
func waitOpen(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testWait):
		t.Fatalf("timed out while waiting for %s", what)
	}
}

// TestCancelLoadAtEachStepOfTheUnload: a cancel of a queued load answers by the
// step of the unload that has been reached. Before the unload the load is
// canceled, and the old model stays. From the stop of the old model on, the
// cancel changes nothing, and the new model loads.
func TestCancelLoadAtEachStepOfTheUnload(t *testing.T) {
	t.Run("the replies run", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		rig.inFlight.Store(1)
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceStopping {
			t.Fatalf("answer = %s, want stopping", answer.State)
		}
		h.untilState(queued.ID, apitypes.InstanceStopped)
		if got := h.get(old.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("old instance is %s, want ready", got.State)
		}
		h.wantNoStops()
		wantHoldsReleased(h, rig)
	})

	t.Run("the replies ended, the unload has not started", func(t *testing.T) {
		h, rig, reading, open := holdTheCountRead(t)
		old := h.readyDemo()
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		waitOpen(t, reading, "the read of the count")
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceStopping {
			t.Fatalf("answer = %s, want stopping: the unload has not started", answer.State)
		}
		open()
		h.untilState(queued.ID, apitypes.InstanceStopped)
		if got := h.get(old.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("old instance is %s, want ready", got.State)
		}
		h.wantNoStops()
		wantHoldsReleased(h, rig)
	})

	t.Run("the stop of the old model is sent", func(t *testing.T) {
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
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceQueued || answer.Replaces == nil || answer.Replaces.Unload != apitypes.ReplaceUnloadStarted {
			t.Fatalf("answer = %s with %+v, want queued with the unload started", answer.State, answer.Replaces)
		}
		releaseStopGate(h)
		h.untilState(queued.ID, apitypes.InstanceReady)
		if got := h.get(old.ID); got.State != apitypes.InstanceStopped {
			t.Fatalf("old instance is %s, want stopped", got.State)
		}
		if n := len(h.procs.stops()); n != 1 {
			t.Fatalf("%d stops, want 1: the unload only", n)
		}
		if n := len(h.procs.specs()); n != 2 {
			t.Fatalf("%d engine processes started, want 2", n)
		}
		wantHoldsReleased(h, rig)
	})

	t.Run("the unload is done, the new process starts", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		gate := make(chan struct{})
		h.procs.set(func(p *fakeProcs) { p.startGate = gate })
		t.Cleanup(func() { releaseStartGate(h) })
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		h.until("the new process is starting", func() bool { return len(h.procs.specs()) == 2 })
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceQueued || answer.Replaces == nil || answer.Replaces.Unload != apitypes.ReplaceUnloadDone {
			t.Fatalf("answer = %s with %+v, want queued with the unload done", answer.State, answer.Replaces)
		}
		releaseStartGate(h)
		h.untilState(queued.ID, apitypes.InstanceReady)
		if n := h.procs.running(); n != 1 {
			t.Fatalf("%d engine processes run, want 1: the new model", n)
		}
		wantHoldsReleased(h, rig)
	})

	t.Run("a person stopped the old model", func(t *testing.T) {
		h, rig := newReplaceRig(t)
		old := h.readyDemo()
		rig.inFlight.Store(1)
		gate := make(chan struct{})
		h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
		t.Cleanup(func() { releaseStopGate(h) })
		queued, err := h.replaceWith(otherModel, old.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		if _, err := h.m.RequestStop(old.ID); err != nil {
			t.Fatalf("unload of the old model: %v", err)
		}
		h.eventually("the stop of the old model", func() bool { return len(h.procs.stops()) == 1 })
		answer, err := h.m.CancelLoad(queued.ID)
		if err != nil {
			t.Fatalf("CancelLoad: %v", err)
		}
		if answer.State != apitypes.InstanceStopping {
			t.Fatalf("answer = %s, want stopping: this load unloaded nothing", answer.State)
		}
		if answer.Replaces == nil || answer.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
			t.Fatalf("unload = %+v, want not started", answer.Replaces)
		}
		releaseStopGate(h)
		h.untilState(queued.ID, apitypes.InstanceStopped)
		h.untilState(old.ID, apitypes.InstanceStopped)
		wantHoldsReleased(h, rig)
	})
}

// TestCancelLoadDuringAnUnloadThatIsNotConfirmed: the old engine does not end
// after its stop. The cancel comes during the stop. The unload has started, so
// the cancel changes nothing, and the load fails with the code of the
// unconfirmed stop. The failure is not hidden.
func TestCancelLoadDuringAnUnloadThatIsNotConfirmed(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	oldProc := h.procs.last()
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) {
		p.stopGate = gate
		p.stopErrOf = map[proc.Identity]error{oldProc.id: errors.New("the process would not end")}
	})
	t.Cleanup(func() { releaseStopGate(h) })

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.eventually("the stop of the old model", func() bool { return len(h.procs.stops()) == 1 })
	answer, err := h.m.CancelLoad(queued.ID)
	if err != nil {
		t.Fatalf("CancelLoad: %v", err)
	}
	if answer.State != apitypes.InstanceQueued || answer.Replaces == nil || answer.Replaces.Unload != apitypes.ReplaceUnloadStarted {
		t.Fatalf("answer = %s with %+v, want queued with the unload started", answer.State, answer.Replaces)
	}
	releaseStopGate(h)

	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	if failed.Failure == nil || failed.Failure.Code != apitypes.CodeBusy {
		t.Fatalf("failure = %+v, want the code %s of the unconfirmed stop", failed.Failure, apitypes.CodeBusy)
	}
	if failed.Replaces == nil || failed.Replaces.Unload != apitypes.ReplaceUnloadStarted {
		t.Fatalf("unload = %+v, want started", failed.Replaces)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Fatalf("%d engine processes started, want 1: the new model did not start", n)
	}
	wantHoldsReleased(h, rig)
}

// TestCancelLoadAgainstTheUnloadLeavesAModelLoaded: the cancel and the release
// of the count start together, 10 times. The race detector sees the two
// critical sections in the cancel-first order, which the runs reach. The
// answer decides what must hold: a stopping answer keeps the old model ready,
// and any other answer loads the new model. The step tests pin the rule for
// each step of the unload.
func TestCancelLoadAgainstTheUnloadLeavesAModelLoaded(t *testing.T) {
	for i := range 10 {
		t.Run(fmt.Sprint("run ", i), func(t *testing.T) {
			h, rig, reading, open := holdTheCountRead(t)
			old := h.readyDemo()
			queued, err := h.replaceWith(otherModel, old.ID)
			if err != nil {
				t.Fatalf("replace: %v", err)
			}
			waitOpen(t, reading, "the read of the count")

			start := make(chan struct{})
			var answer apitypes.Instance
			var cancelErr error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				answer, cancelErr = h.m.CancelLoad(queued.ID)
			}()
			go func() {
				defer wg.Done()
				<-start
				open()
			}()
			close(start)
			wg.Wait()
			if cancelErr != nil {
				t.Fatalf("CancelLoad: %v", cancelErr)
			}

			if answer.State == apitypes.InstanceStopping {
				h.untilState(queued.ID, apitypes.InstanceStopped)
				if got := h.get(old.ID); got.State != apitypes.InstanceReady {
					t.Fatalf("old instance is %s, want ready: the cancel came first", got.State)
				}
				h.wantNoStops()
			} else {
				if answer.State != apitypes.InstanceQueued || answer.Replaces == nil || answer.Replaces.Unload == apitypes.ReplaceUnloadNotStarted {
					t.Fatalf("answer = %s with %+v, want queued with the unload begun", answer.State, answer.Replaces)
				}
				h.untilState(queued.ID, apitypes.InstanceReady)
				if got := h.get(old.ID); got.State != apitypes.InstanceStopped {
					t.Fatalf("old instance is %s, want stopped: the unload began", got.State)
				}
				if n := len(h.procs.stops()); n != 1 {
					t.Fatalf("%d stops, want 1", n)
				}
			}
			wantHoldsReleased(h, rig)
		})
	}
}
