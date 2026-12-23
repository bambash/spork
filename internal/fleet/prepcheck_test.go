package fleet

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// testPrepJob is the job that a busy check names in the tests.
const testPrepJob = "p-0123456789ab"

// setPrepBusy makes the prep check of the harness say whether a job runs. The
// check reads a variable that the test sets, so no goroutine is started.
func setPrepBusy(h *harness, busy bool) {
	h.m.SetPrepCheck(func() (bool, string) {
		if busy {
			return true, testPrepJob
		}
		return false, ""
	})
}

// releaseReservation gives up the start that reserve took, as the end of Start
// does.
func releaseReservation(m *Manager) {
	m.mu.Lock()
	m.reserved = false
	m.mu.Unlock()
	m.work.Done()
}

// TestStartIsRefusedWhileAPrepJobRuns: an explicit start gets the code of a
// prep job, with the job as its detail, and no process starts. With no job
// the start goes on as before.
func TestStartIsRefusedWhileAPrepJobRuns(t *testing.T) {
	h := newHarness(t)
	setPrepBusy(h, true)
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodePrepJobRunning)
	if coded.Detail["job"] != testPrepJob {
		t.Errorf("detail = %v, want the job %s", coded.Detail, testPrepJob)
	}
	if n := len(h.procs.specs()); n != 0 {
		t.Errorf("%d engine processes started, want none", n)
	}
	if n := len(h.m.List()); n != 0 {
		t.Errorf("%d instances in the list, want none", n)
	}

	setPrepBusy(h, false)
	h.start(nil)
}

// TestStartGoesOnWithoutAPrepCheck: a fleet with no check starts a model, as
// the demo mode and the tests do.
func TestStartGoesOnWithoutAPrepCheck(t *testing.T) {
	h := newHarness(t)
	if started := h.start(nil); started.Model != demoModel {
		t.Errorf("Start = %+v, want the demo model", started)
	}
}

// TestSwapIsRefusedWhileAPrepJobRunsAndStopsNothing: a load on demand gets the
// unmarked load error of class prep_running, and the model that runs keeps
// running.
func TestSwapIsRefusedWhileAPrepJobRunsAndStopsNothing(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	setPrepBusy(h, true)

	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID)
	var failed *LoadError
	if !errors.As(err, &failed) {
		t.Fatalf("Swap error = %v, want a *LoadError", err)
	}
	if failed.Code != apitypes.CodePrepJobRunning || failed.Class != prepLoadClass || failed.Marked {
		t.Errorf("LoadError = %+v, want the code %s, the class %s and no mark", failed, apitypes.CodePrepJobRunning, prepLoadClass)
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the instance is %s, want ready: nothing was stopped", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d engine processes started, want 1", n)
	}
}

// TestCheckLoadNamesThePrepJob: CheckLoad returns the prep load error while a
// job runs, and nothing once the job has ended. It stores no mark.
func TestCheckLoadNamesThePrepJob(t *testing.T) {
	h := newHarness(t)
	setPrepBusy(h, true)
	var failed *LoadError
	if err := h.m.CheckLoad(t.Context(), Want{Model: demoModel}); !errors.As(err, &failed) || failed.Class != prepLoadClass {
		t.Fatalf("CheckLoad = %v, want the prep load error", err)
	}
	if failed.Marked || failed.Model != demoModel {
		t.Errorf("LoadError = %+v, want the model %s and no mark", failed, demoModel)
	}

	setPrepBusy(h, false)
	if err := h.m.CheckLoad(t.Context(), Want{Model: demoModel}); err != nil {
		t.Errorf("CheckLoad after the job = %v, want nil", err)
	}
}

// TestOccupiedCountsAStartUnderWay: a start that has reserved the fleet and has
// no instance yet counts as one occupied slot.
func TestOccupiedCountsAStartUnderWay(t *testing.T) {
	h := newHarness(t)
	if n := h.m.Occupied(); n != 0 {
		t.Fatalf("Occupied = %d, want 0", n)
	}
	if _, err := h.m.reserve(0, "", nil); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if n := h.m.Occupied(); n != 1 {
		t.Errorf("Occupied during a start = %d, want 1", n)
	}
	releaseReservation(h.m)
	if n := h.m.Occupied(); n != 0 {
		t.Errorf("Occupied after the start = %d, want 0", n)
	}
}

// TestReserveSeesAPrepJobThatReservedFirst: a start after a job reserved the
// slot is refused with the code of the job.
func TestReserveSeesAPrepJobThatReservedFirst(t *testing.T) {
	h := newHarness(t)
	setPrepBusy(h, true)
	_, err := h.m.reserve(0, "", nil)
	wantCode(t, err, apitypes.CodePrepJobRunning)
}

// TestPrepSeesAStartThatReservedFirst: a start that reserved the fleet is
// counted by Occupied, so prep refuses to run beside it.
func TestPrepSeesAStartThatReservedFirst(t *testing.T) {
	h := newHarness(t)
	if _, err := h.m.reserve(0, "", nil); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if h.m.Occupied() == 0 {
		t.Error("Occupied = 0 during a start, want the start counted")
	}
	releaseReservation(h.m)
}

// TestPrepAndStartNeverBothRunInRounds: in each round, a start of a model and a
// prep job begin together. The job marks itself busy and then asks Occupied. The
// start reserves the fleet, which checks the prep check. In no round do both go
// ahead.
func TestPrepAndStartNeverBothRunInRounds(t *testing.T) {
	h := newHarness(t)
	var busy atomic.Pointer[string]
	h.m.SetPrepCheck(func() (bool, string) {
		if p := busy.Load(); p != nil {
			return true, *p
		}
		return false, ""
	})
	job := testPrepJob

	for round := range 200 {
		var prepOK, fleetOK bool
		start := make(chan struct{})
		var decided sync.WaitGroup
		decided.Add(2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { // prep
			defer wg.Done()
			<-start
			busy.Store(&job)
			prepOK = h.m.Occupied() == 0
			if !prepOK {
				busy.Store(nil)
			}
			decided.Done()
			decided.Wait()
		}()
		go func() { // the fleet
			defer wg.Done()
			<-start
			_, err := h.m.reserve(0, "", nil)
			fleetOK = err == nil
			decided.Done()
			decided.Wait()
			if fleetOK {
				releaseReservation(h.m)
			}
		}()
		close(start)
		wg.Wait()
		if prepOK && fleetOK {
			t.Fatalf("round %d: a prep job and an engine start both went ahead", round)
		}
		busy.Store(nil)
	}
}
