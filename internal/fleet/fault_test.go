package fleet

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// The lines of the fake engine for a failure inside a request. They are the
// lines of internal/engine/fake, which the fleet reads through the adapter.
const (
	faultText   = "an illegal memory access was encountered"
	faultLine   = "fake engine: a request failed: " + faultText
	endedLine   = "fake engine: the engine ended, the next request starts it again: " + faultText
	restartLine = "fake engine: starting the engine again"
	runningLine = "fake engine: the engine runs again"
)

// faultEngine is the fake engine with a scripted answer to the health
// question. Its log lines are read by the fake engine, unless read is set.
type faultEngine struct {
	engine.Engine
	mu    sync.Mutex
	state engine.State
	asks  int
	// read, when it is set, reads the log lines in place of the fake engine.
	read func(line string) engine.FaultSign
}

// set changes the state that the health question gives.
func (f *faultEngine) set(state engine.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
}

// count returns how often the health question was asked.
func (f *faultEngine) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asks
}

// ReadFault reads a line of the log in place of the fake engine.
func (f *faultEngine) ReadFault(line string) engine.FaultSign {
	f.mu.Lock()
	read := f.read
	f.mu.Unlock()
	if read != nil {
		return read(line)
	}
	return f.Engine.(engine.FaultReader).ReadFault(line)
}

// Health gives the scripted state.
func (f *faultEngine) Health(context.Context, engine.Endpoint) (engine.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks++
	return f.state, nil
}

// withFaults puts the scripted engine in the place of the fake adapter.
func withFaults(t *testing.T, f *faultEngine) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake adapter: %v", err)
		}
		f.Engine = inner
		d.Engines = mustRegistry(t, f)
	}
}

// logLines appends lines to the log of the running pretend engine.
func (h *harness) logLines(lines ...string) {
	h.procs.last().log(h.t, lines...)
}

// faultOf returns the engine fault of the instance, or nil.
func (h *harness) faultOf(id string) *apitypes.InstanceEngineFault {
	return h.get(id).EngineFault
}

// wantFault waits until the engine fault of the instance satisfies ok.
func (h *harness) wantFault(id, what string, ok func(*apitypes.InstanceEngineFault) bool) {
	h.t.Helper()
	h.eventually(what, func() bool { return ok(h.faultOf(id)) })
}

// TestAFaultInsideARequestShowsBesideReady: the log shows a failure and the
// health question says the engine is stopped. The state stays ready, and the
// fault is in the state file.
func TestAFaultInsideARequestShowsBesideReady(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)

	h.wantFault(ready.ID, "the fault beside the ready state", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil
	})
	got := h.get(ready.ID)
	if got.State != apitypes.InstanceReady {
		t.Errorf("state = %s, want ready", got.State)
	}
	fault := got.EngineFault
	if fault.Phase != apitypes.EngineFaultStopped || fault.Count != 1 {
		t.Errorf("fault = phase %s count %d, want stopped and 1", fault.Phase, fault.Count)
	}
	if fault.Message != faultText {
		t.Errorf("message = %q, want %q", fault.Message, faultText)
	}
	if fault.Advice != nil {
		t.Errorf("advice = %+v, want none before the second failure", fault.Advice)
	}
	h.eventually("the state file holds the fault", func() bool {
		for _, saved := range h.savedState().Instances {
			if saved.Instance.ID == ready.ID && saved.Instance.EngineFault != nil {
				return saved.Instance.EngineFault.Count == 1
			}
		}
		return false
	})
}

// TestTheEngineServesAgain: a loading engine gives the phase starting, and a
// running one the phase serving. The count stays 1.
func TestTheEngineServesAgain(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "phase stopped", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStopped
	})

	f.set(engine.StateLoading)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "phase starting", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStarting
	})

	// The engine is loading, so the follower polls it on the clock, and no
	// request is needed: the time moves until the poll sees the end.
	f.set(engine.StateReady)
	h.logLines(runningLine)
	h.until("phase serving", func() bool {
		e := h.faultOf(ready.ID)
		return e != nil && e.Phase == apitypes.EngineFaultServing && e.Count == 1
	})
}

// TestAReportedErrorAloneIsNoFault: an error line that the engine survives is
// a suspicion. After the window, no fault is shown, and the follower waits
// for the next request again.
func TestAReportedErrorAloneIsNoFault(t *testing.T) {
	f := &faultEngine{state: engine.StateReady}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine)
	start := h.clock.Now()
	h.m.InFlightChanged(ready.ID)
	h.until("the window of the suspicion is over", func() bool {
		return h.clock.Now().Sub(start) >= faultWindow
	})
	h.m.InFlightChanged(ready.ID)
	if got := h.faultOf(ready.ID); got != nil {
		t.Fatalf("fault = %+v after a suspicion alone, want none", got)
	}
	if f.count() == 0 {
		t.Fatal("the health question was never asked, so the suspicion was not checked")
	}
}

// TestAFailureGroupCountsOnce: the lines of one failure, in the order of the
// measured log, are one fault.
func TestAFailureGroupCountsOnce(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine, restartLine)
	f.set(engine.StateLoading)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the group read", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStarting
	})
	if got := h.faultOf(ready.ID); got.Count != 1 {
		t.Fatalf("count = %d for one failure group, want 1", got.Count)
	}
}

// TestALateEndOfTheEngineIsAFault: the engine answers ready for 20 seconds
// after a suspicion, and then it is stopped. The end is a fault.
func TestALateEndOfTheEngineIsAFault(t *testing.T) {
	f := &faultEngine{state: engine.StateReady}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine)
	h.m.InFlightChanged(ready.ID)
	start := h.clock.Now()
	h.until("20 seconds of ready answers", func() bool {
		return h.clock.Now().Sub(start) >= 20*time.Second
	})
	f.set(engine.StateStarting)
	h.until("the late end is noticed", func() bool { return h.faultOf(ready.ID) != nil })
	if got := h.faultOf(ready.ID); got.Count != 1 {
		t.Fatalf("count = %d, want 1", got.Count)
	}
}

// TestTheSecondFaultGivesAdvice: the second failure since the load gives the
// advice of the engine fault rule.
func TestTheSecondFaultGivesAdvice(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the first fault", func(e *apitypes.InstanceEngineFault) bool { return e != nil })

	f.set(engine.StateReady)
	h.logLines(runningLine)
	h.m.InFlightChanged(ready.ID)

	f.set(engine.StateStarting)
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the advice", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Count == 2 && e.Advice != nil
	})
	if got := h.faultOf(ready.ID).Advice.Code; got != "engine_fault" {
		t.Errorf("advice code = %q, want engine_fault", got)
	}
}

// TestATakenOverEngineKeepsItsFaults: a daemon that takes the engine over reads
// the log again. It counts the same failure again, and keeps the numbers.
func TestATakenOverEngineKeepsItsFaults(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	f.set(engine.StateReady)
	h.logLines(runningLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "serving", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultServing
	})
	before := h.faultOf(ready.ID)

	h = h.restart(withFaults(t, f))
	h.untilState(ready.ID, apitypes.InstanceReady)
	h.wantFault(ready.ID, "the fault of the taken-over engine", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultServing
	})
	after := h.faultOf(ready.ID)
	if after.Count != before.Count || !after.LastAt.Equal(before.LastAt) {
		t.Errorf("after the take-over: count %d at %v, want %d at %v",
			after.Count, after.LastAt, before.Count, before.LastAt)
	}
}

// TestAnEndedInstanceKeepsItsFault: after the stop, the fault stays and shows
// that the engine does not run.
func TestAnEndedInstanceKeepsItsFault(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the fault", func(e *apitypes.InstanceEngineFault) bool { return e != nil })
	// A loading engine has the phase starting, so the stop must change it.
	f.set(engine.StateLoading)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the phase starting", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStarting
	})

	if err := h.m.Stop(h.t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got := h.get(ready.ID)
	if got.EngineFault == nil || got.EngineFault.Phase != apitypes.EngineFaultStopped || got.EngineFault.Count != 1 {
		t.Fatalf("after the stop: fault = %+v, want stopped with count 1", got.EngineFault)
	}
}

// TestTheFaultHoldsNoPathAndNoKey: a text with a path is dropped by the
// reader, and the key never reaches the reader or the fault.
func TestTheFaultHoldsNoPathAndNoKey(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	key := h.keyOf(ready.ID)
	f.mu.Lock()
	f.read = func(line string) engine.FaultSign {
		switch {
		case strings.Contains(line, "/data/"):
			return engine.FaultSign{Kind: engine.FaultEnded, Reason: engine.PlainReason(line)}
		case strings.Contains(line, "key"):
			return engine.FaultSign{Kind: engine.FaultSuspected, Reason: engine.PlainReason(line)}
		}
		return engine.FaultSign{}
	}
	f.mu.Unlock()
	h.logLines("fake engine: the key " + key + " is in this line")
	h.logLines("fake engine: a path /data/model.gguf is in this line")
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the fault", func(e *apitypes.InstanceEngineFault) bool { return e != nil })

	got := h.faultOf(ready.ID)
	if strings.Contains(got.Message, key) || strings.Contains(got.Message, "/data/") {
		t.Errorf("message %q holds the key or a path", got.Message)
	}
	if strings.Contains(h.logs.String(), key) {
		t.Error("the daemon log holds the key")
	}
	if text := h.stateText(); strings.Contains(text, key) {
		t.Error("the state file holds the key")
	}
}

// TestTheFaultLogReadsWholeLines: a line is read once it is whole, a line over
// the limit is passed over, and a carriage return is dropped.
func TestTheFaultLogReadsWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	appendText := func(text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatalf("open the log: %v", err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatalf("write the log: %v", err)
		}
	}
	var got []string
	l := faultLog{path: path}
	read := func() {
		t.Helper()
		if err := l.next(func(line string) { got = append(got, line) }); err != nil {
			t.Fatalf("read the log: %v", err)
		}
	}

	appendText("first line\nsecond ")
	read()
	appendText("half\r\n" + "long " + strings.Repeat("x", maxFaultLine) + "\nlast\n")
	read()
	read()
	want := []string{"first line", "second half", "last"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

// TestAFaultNotedAgainKeepsItsNumbers: a count that does not grow keeps the
// count, the time and the text that were noted before. A new phase still
// shows.
func TestAFaultNotedAgainKeepsItsNumbers(t *testing.T) {
	h := newHarness(t)
	// An instance with no follower, so no other goroutine writes its fault.
	in := &instance{id: "i-noted", engineID: engine.Fake, snap: apitypes.Instance{
		ID: "i-noted", State: apitypes.InstanceReady,
		EngineFault: &apitypes.InstanceEngineFault{
			Phase: apitypes.EngineFaultServing, Count: 1, LastAt: testStart(), Message: "first",
		},
	}}

	later := testStart().Add(time.Hour)
	h.m.noteFault(in, faultState{phase: apitypes.EngineFaultServing, count: 1, reason: "second"}, later)
	got := in.snap.EngineFault
	if got.Count != 1 || !got.LastAt.Equal(testStart()) || got.Message != "first" {
		t.Fatalf("fault = %+v, want the count 1, the time %v and the text first", got, testStart())
	}

	h.m.noteFault(in, faultState{phase: apitypes.EngineFaultStarting, count: 1, reason: "second"}, later)
	got = in.snap.EngineFault
	if got.Phase != apitypes.EngineFaultStarting || got.Count != 1 || !got.LastAt.Equal(testStart()) {
		t.Fatalf("fault = %+v, want the phase starting and the numbers kept", got)
	}
}

// TestAStartingEngineIsPolledWithNoRequest: the engine loads the model again
// and no request is in flight, because the client gave up. The fleet still
// asks, and the phase becomes serving when the load is over.
func TestAStartingEngineIsPolledWithNoRequest(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "phase stopped", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStopped
	})
	// The engine loads again. The question must be asked for the phase to
	// become starting, so wait until it was: the follower is then idle.
	f.set(engine.StateLoading)
	h.m.InFlightChanged(ready.ID)
	h.eventually("the question about the load", func() bool { return f.count() >= 2 })
	h.wantFault(ready.ID, "phase starting", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStarting
	})

	// No further InFlightChanged: only the poll can see the end of the load.
	f.set(engine.StateReady)
	h.until("phase serving without a request", func() bool {
		e := h.faultOf(ready.ID)
		return e != nil && e.Phase == apitypes.EngineFaultServing
	})
	if got := h.faultOf(ready.ID).Count; got != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
}

// TestTheStartingPollEndsWithTheInstance: an instance that ends while its
// engine loads again ends the poll too, so Close does not wait for it.
func TestTheStartingPollEndsWithTheInstance(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	f.set(engine.StateLoading)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "phase starting", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStarting
	})

	if err := h.m.Stop(h.t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.close()
}

// TestTheCountSurvivesATakeOver: a failure that ended through the health
// answer has no line in the log. After a take-over the count of the state
// file is kept, and the next failure counts on from it.
func TestTheCountSurvivesATakeOver(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	// The first failure: its end is in the log.
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the first failure", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Count == 1
	})
	// The engine serves again, with no running line. The second failure has
	// only its error line: the health answer shows the end.
	f.set(engine.StateReady)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "serving", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultServing
	})
	f.set(engine.StateStarting)
	h.logLines(faultLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the second failure", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Count == 2
	})

	// A new daemon takes the engine over. Its replay sees one failure only.
	f.set(engine.StateReady)
	h = h.restart(withFaults(t, f))
	h.untilState(ready.ID, apitypes.InstanceReady)
	h.wantFault(ready.ID, "the taken-over engine serves", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultServing
	})

	// The third failure is counted on from the stored count.
	h.elapse(time.Minute)
	later := h.clock.Now()
	f.set(engine.StateStarting)
	h.logLines(faultLine, endedLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the third failure", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Count == 3
	})
	got := h.faultOf(ready.ID)
	if !got.LastAt.Equal(later) || got.Message != faultText {
		t.Errorf("fault = last_at %v message %q, want %v and %q", got.LastAt, got.Message, later, faultText)
	}
}

// TestATakeOverShowsTheStoredPhase: a failure with no line in the log leaves
// the stored phase stopped. The engine serves when the daemon takes it over,
// and the phase shows that.
func TestATakeOverShowsTheStoredPhase(t *testing.T) {
	f := &faultEngine{state: engine.StateStarting}
	h := newHarness(t, withFaults(t, f))
	ready := h.readyDemo()
	h.logLines(faultLine)
	h.m.InFlightChanged(ready.ID)
	h.wantFault(ready.ID, "the failure, stopped", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultStopped
	})

	f.set(engine.StateReady)
	h = h.restart(withFaults(t, f))
	h.untilState(ready.ID, apitypes.InstanceReady)
	h.wantFault(ready.ID, "phase serving after the take-over", func(e *apitypes.InstanceEngineFault) bool {
		return e != nil && e.Phase == apitypes.EngineFaultServing && e.Count == 1
	})
}
