package fleet

import (
	"errors"
	"sync"
	"testing"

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
	rig := &replaceRig{held: map[string]int{}}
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

	same, err := h.m.Swap(t.Context(), otherModel, "")
	if err != nil {
		t.Fatalf("swap of the queued model: %v", err)
	}
	if same.ID != queued.ID || same.State != apitypes.InstanceQueued {
		t.Fatalf("swap of the queued model = %s in %s, want the queued instance %s", same.ID, same.State, queued.ID)
	}
	_, err = h.m.Swap(t.Context(), demoModel, old.ID)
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
