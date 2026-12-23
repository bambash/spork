package fleet

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// replaceRig is the part of the gateway that a replacement sees: the count of
// the requests in flight, and the holds. The count is set by the test, and
// the holds are recorded under mu.
type replaceRig struct {
	inFlight atomic.Int64

	mu sync.Mutex
	// held counts the holds of each instance, and holds lists each call.
	held  map[string]int
	holds []string
	// reads counts every read of the count, by instance ID. unheld counts the
	// reads of each instance while it has no hold. The idle watcher reads an
	// instance once when it turns ready, so a test resets unheld after that.
	reads  map[string]int
	unheld map[string]int
}

// newRigCounts returns a rig with its maps made.
func newRigCounts() *replaceRig {
	return &replaceRig{held: map[string]int{}, reads: map[string]int{}, unheld: map[string]int{}}
}

// readsOf returns the number of reads of the count of the instance so far.
func (r *replaceRig) readsOf(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads[id]
}

// resetUnheld forgets the unheld reads of the instance, so that a later count
// starts from zero.
func (r *replaceRig) resetUnheld(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unheld[id] = 0
}

// unheldOf returns the reads of the count of the instance while it had no hold.
func (r *replaceRig) unheldOf(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unheld[id]
}

// newReplaceRig starts a fleet with a rig for its count and holds.
func newReplaceRig(t *testing.T, changes ...func(*Deps)) (*harness, *replaceRig) {
	t.Helper()
	rig := newRigCounts()
	all := append([]func(*Deps){func(d *Deps) {
		d.InFlight = func(id string) int {
			rig.mu.Lock()
			rig.reads[id]++
			if rig.held[id] == 0 {
				rig.unheld[id]++
			}
			rig.mu.Unlock()
			return int(rig.inFlight.Load())
		}
		d.Hold = func(id string) func() {
			rig.mu.Lock()
			rig.held[id]++
			rig.holds = append(rig.holds, id)
			rig.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					rig.mu.Lock()
					defer rig.mu.Unlock()
					rig.held[id]--
				})
			}
		}
	}}, changes...)
	return newHarness(t, all...), rig
}

// heldOf returns the number of holds that the instance has now.
func (r *replaceRig) heldOf(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held[id]
}

// anyHeld reports whether any instance has a hold now.
func (r *replaceRig) anyHeld() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range r.held {
		if n > 0 {
			return true
		}
	}
	return false
}

// replaceWith asks for a load of the model that replaces the instance.
func (h *harness) replaceWith(model, replaces string) (apitypes.Instance, error) {
	h.t.Helper()
	return h.m.Start(h.t.Context(), StartRequest{Model: model, Replace: replaces})
}

// wantNoStops fails when the fleet has stopped an engine.
func (h *harness) wantNoStops() {
	h.t.Helper()
	if n := len(h.procs.stops()); n != 0 {
		h.t.Fatalf("%d stops, want none", n)
	}
}

// wantNoQueued fails when a replacement is still queued or has a hold. The
// hold ends after the state turns ready, so the look waits for its end.
func (h *harness) wantNoQueued(rig *replaceRig) {
	h.t.Helper()
	for _, in := range h.m.List() {
		if in.State == apitypes.InstanceQueued {
			h.t.Fatalf("instance %s is still queued", in.ID)
		}
	}
	if rig != nil {
		wantHoldsReleased(h, rig)
	}
}

func TestReplaceAnswersQueuedAndLoadsUnderTheSameID(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(0)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if queued.State != apitypes.InstanceQueued {
		t.Fatalf("state = %s, want queued", queued.State)
	}
	if queued.Replaces == nil || queued.Replaces.Instance != old.ID || queued.Replaces.Model != demoModel {
		t.Fatalf("replaces = %+v, want the old instance and model", queued.Replaces)
	}
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	now := h.get(queued.ID)
	if now.Replaces == nil || now.Replaces.Unload != apitypes.ReplaceUnloadDone {
		t.Fatalf("unload = %+v, want done", now.Replaces)
	}
	if got := h.get(old.ID); got.State != apitypes.InstanceStopped || got.StopReason != "" {
		t.Fatalf("old instance = %s with stop reason %q, want stopped with no reason", got.State, got.StopReason)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1", n)
	}
	h.wantNoQueued(rig)
}

func TestReplaceWaitsForTheRepliesInFlight(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(2)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.elapse(10 * time.Second)
	rig.inFlight.Store(1)
	h.elapse(10 * time.Second)
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s while a reply runs, want ready", got.State)
	}
	rig.inFlight.Store(0)
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1", n)
	}
}

func TestReplaceHoldsTheOldModelBeforeItCounts(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	// The idle watcher reads the count of the old instance once, when it turns
	// ready, with no hold. That read is the watcher's own: it is forgotten
	// before the replacement asks.
	h.eventually("the first read of the old instance", func() bool { return rig.readsOf(old.ID) > 0 })
	rig.resetUnheld(old.ID)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	// The hold ends when the replacement returns, which is after the state
	// turns ready. The checks wait for that end.
	h.eventually("the end of the hold of the old model", func() bool { return rig.heldOf(old.ID) == 0 })
	if n := rig.unheldOf(old.ID); n != 0 {
		t.Errorf("the count of the old instance was read %d times with no hold, want none", n)
	}
	rig.mu.Lock()
	defer rig.mu.Unlock()
	if len(rig.holds) != 1 || rig.holds[0] != old.ID {
		t.Errorf("holds = %v, want one hold of %s", rig.holds, old.ID)
	}
	if rig.held[old.ID] != 0 {
		t.Errorf("the hold is still on after the end: %d", rig.held[old.ID])
	}
}

func TestReplaceEndsAfterTheLongestWait(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	if failed.Failure == nil || failed.Failure.Code != apitypes.FailureRepliesRunning {
		t.Fatalf("failure = %+v, want %s", failed.Failure, apitypes.FailureRepliesRunning)
	}
	if failed.Replaces == nil || failed.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started", failed.Replaces)
	}
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	h.wantNoQueued(rig)
}

func TestCancelDuringTheWaitUnloadsNothing(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	ended := h.untilState(queued.ID, apitypes.InstanceStopped)
	if ended.Failure != nil {
		t.Fatalf("failure = %+v, want none for a cancel", ended.Failure)
	}
	h.wantNoStops()
	if got := h.get(old.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("old instance is %s, want ready", got.State)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Fatalf("%d engine processes started, want 1: the old model only", n)
	}
	h.wantNoQueued(rig)
}

func TestReplaceIsRefusedAndTouchesNothing(t *testing.T) {
	cases := []struct {
		name   string
		model  string
		with   string
		change func(h *harness)
		code   string
	}{
		{name: "another instance", model: otherModel, with: "i-nothere", code: apitypes.CodeBusy},
		{name: "pinned without the confirmation", model: otherModel, code: apitypes.CodeModelPinned, change: func(h *harness) {
			if _, err := h.m.SetPolicy(apitypes.FleetPolicy{Pinned: []string{demoModel}}); err != nil {
				h.t.Fatalf("pin: %v", err)
			}
		}},
		{name: "unknown model", model: "demo-no-such-model", code: apitypes.CodeModelNotFound},
		{name: "bad option", model: otherModel, code: apitypes.CodeOptionValueInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, rig := newReplaceRig(t)
			old := h.readyDemo()
			if c.change != nil {
				c.change(h)
			}
			with := c.with
			if with == "" {
				with = old.ID
			}
			req := StartRequest{Model: c.model, Replace: with}
			if c.name == "bad option" {
				req.Options = map[string]any{"no-such-setting": "x"}
			}
			_, err := h.m.Start(t.Context(), req)
			wantCode(t, err, c.code)
			h.wantNoStops()
			if got := h.get(old.ID); got.State != apitypes.InstanceReady {
				t.Fatalf("old instance is %s after the refusal, want ready", got.State)
			}
			if len(rig.holds) != 0 {
				t.Fatalf("holds = %v after the refusal, want none", rig.holds)
			}
			h.wantNoQueued(rig)
		})
	}
}

func TestReplaceToAnUnsupportedModelIsRefusedBeforeTheWait(t *testing.T) {
	h, rig := unsupportedHarnessWithRig(t)
	// The unsupported model is the demo model; the running one is the other.
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("start of the supported model: %v", err)
	}
	running := h.untilState(started.ID, apitypes.InstanceReady)
	rig.inFlight.Store(1)
	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel, Replace: running.ID})
	wantCode(t, err, apitypes.CodeModelNotSupported)
	h.wantNoStops()
	if got := h.get(running.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("running instance is %s, want ready", got.State)
	}
	if len(rig.holds) != 0 {
		t.Fatalf("holds = %v, want none: the refusal came before the wait", rig.holds)
	}
	h.wantNoQueued(rig)
}

// unsupportedHarnessWithRig is unsupportedHarness with the rig of the
// replacement tests, so the holds are recorded.
func unsupportedHarnessWithRig(t *testing.T) (*harness, *replaceRig) {
	t.Helper()
	file := programFile(t)
	table := engine.ArchitectureTable{Files: []string{file}, Anchors: []string{anchorArch}}
	archs := map[string]string{demoModel: unknownArch, otherModel: knownArch, draftModel: unknownArch}
	rig := newRigCounts()
	h := newHarness(t, withArchitecture(t, archs, &table), func(d *Deps) {
		d.InFlight = func(string) int { return int(rig.inFlight.Load()) }
		d.Hold = func(id string) func() {
			rig.mu.Lock()
			rig.holds = append(rig.holds, id)
			rig.mu.Unlock()
			return func() {}
		}
	})
	return h, rig
}

func TestReplaceOfAPinnedModelNeedsTheConfirmation(t *testing.T) {
	h, _ := newReplaceRig(t)
	old := h.readyDemo()
	if _, err := h.m.SetPolicy(apitypes.FleetPolicy{Pinned: []string{demoModel}}); err != nil {
		t.Fatalf("pin: %v", err)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Replace: old.ID})
	wantCode(t, err, apitypes.CodeModelPinned)
	h.wantNoStops()

	queued, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Replace: old.ID, ReplacePinned: true})
	if err != nil {
		t.Fatalf("confirmed replace: %v", err)
	}
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
}

func TestReplaceWithNoLoadedModelIsAPlainStart(t *testing.T) {
	h, _ := newReplaceRig(t)
	started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Replace: "i-nothere"})
	if err != nil {
		t.Fatalf("start with nothing loaded: %v", err)
	}
	if started.State != apitypes.InstanceStarting {
		t.Fatalf("state = %s, want starting", started.State)
	}
	if started.Replaces != nil {
		t.Fatalf("replaces = %+v, want none", started.Replaces)
	}
}

func TestASecondLoadDuringTheWaitIsBusy(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}

	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeBusy)
	if coded.Detail["instance"] != queued.ID {
		t.Errorf("busy names %v, want the queued instance %s", coded.Detail["instance"], queued.ID)
	}
	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel, Replace: old.ID})
	wantCode(t, err, apitypes.CodeBusy)
	_, err = h.m.Swap(t.Context(), Want{Model: demoModel}, old.ID)
	wantCode(t, err, apitypes.CodeBusy)

	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	h.untilState(queued.ID, apitypes.InstanceStopped)
}

func TestAQueuedLoadIsNotInTheStateFile(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	for _, saved := range h.savedState().Instances {
		if saved.Instance.ID == queued.ID {
			t.Fatalf("the state file holds the queued instance %s", queued.ID)
		}
	}
	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	h.untilState(queued.ID, apitypes.InstanceStopped)
}

func TestCloseEndsAQueuedLoad(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := h.m.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got, ok := h.m.Get(queued.ID); !ok || got.State != apitypes.InstanceStopped {
		t.Fatalf("queued instance = %+v, want stopped", got)
	}
	h.wantNoStops()
	if got, ok := h.m.Get(old.ID); !ok || got.State != apitypes.InstanceReady {
		t.Fatalf("old instance = %+v, want ready: the next daemon takes it over", got)
	}
}

func TestTwoReplacementsAtOnceOneWinsAndTheOtherIsBusy(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)

	type answer struct {
		snap apitypes.Instance
		err  error
	}
	results := make(chan answer, 2)
	start := make(chan struct{})
	for _, model := range []string{otherModel, demoModel} {
		go func() {
			<-start
			snap, err := h.replaceWith(model, old.ID)
			results <- answer{snap, err}
		}()
	}
	close(start)

	var won []apitypes.Instance
	var lost []error
	for range 2 {
		got := <-results
		if got.err != nil {
			lost = append(lost, got.err)
			continue
		}
		won = append(won, got.snap)
	}
	if len(won) != 1 || len(lost) != 1 {
		t.Fatalf("%d replacements won and %d lost; want one of each", len(won), len(lost))
	}
	wantCode(t, lost[0], apitypes.CodeBusy)
	if won[0].State != apitypes.InstanceQueued {
		t.Fatalf("winner state = %s, want queued", won[0].State)
	}
	if _, err := h.m.RequestStop(won[0].ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	h.untilState(won[0].ID, apitypes.InstanceStopped)
	h.wantNoStops()
}

func TestAPersonUnloadsTheOldModelDuringTheWait(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	// The person's unload cuts the replies, and the queued load goes on.
	if _, err := h.m.RequestStop(old.ID); err != nil {
		t.Fatalf("unload of the old model: %v", err)
	}
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	// This load did not unload the model: the person did. So the mark stays
	// not_started.
	if got := h.get(queued.ID); got.Replaces == nil || got.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started", got.Replaces)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Fatalf("%d stops, want 1: the person's stop only", n)
	}
}

func TestTheOldEngineDyingDuringTheWaitStartsTheLoad(t *testing.T) {
	h, rig := newReplaceRig(t)
	old := h.readyDemo()
	oldProc := h.procs.last()
	rig.inFlight.Store(1)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	// The engine crashes while its replies are waited for. Nothing is stopped
	// for it, and the load goes on at once.
	h.procs.exit(oldProc.id, 1)
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	if n := len(h.procs.stops()); n != 0 {
		t.Fatalf("%d stops, want none: the engine ended by itself", n)
	}
	if got := h.get(queued.ID); got.Replaces == nil || got.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("unload = %+v, want not started: this load unloaded nothing", got.Replaces)
	}
}

func TestCancelDuringTheUnloadLoadsNothing(t *testing.T) {
	h, _ := newReplaceRig(t)
	old := h.readyDemo()
	// The stop of the old model waits at the gate, so the unload is under way
	// when the cancel comes.
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	t.Cleanup(func() { releaseStopGate(h) })

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.eventually("the stop of the old model", func() bool { return len(h.procs.stops()) == 1 })
	if _, err := h.m.RequestStop(queued.ID); err != nil {
		t.Fatalf("cancel during the unload: %v", err)
	}
	releaseStopGate(h)

	ended := h.untilState(queued.ID, apitypes.InstanceStopped)
	if ended.Failure != nil {
		t.Fatalf("failure = %+v, want none for a cancel", ended.Failure)
	}
	if ended.Replaces == nil || ended.Replaces.Unload != apitypes.ReplaceUnloadDone {
		t.Fatalf("unload = %+v, want done: the unload finishes once it has begun", ended.Replaces)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Fatalf("%d engine processes started, want 1: the new model did not load", n)
	}
	h.wantNoQueued(nil)
}
