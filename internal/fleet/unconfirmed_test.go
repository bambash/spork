package fleet

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// tryState returns whether the wire holds the field of an unconfirmed stop, and
// whether a stop of the instance runs again now.
func tryState(in apitypes.Instance) (set, retrying bool) {
	if in.StopUnconfirmed == nil {
		return false, false
	}
	return true, in.StopUnconfirmed.Retrying
}

// wantWireFollows checks the invariant of the wire: an instance has a stop
// error if and only if its snapshot has the field of an unconfirmed stop.
func wantWireFollows(t *testing.T, h *harness) {
	t.Helper()
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	for _, in := range h.m.list {
		if (in.stopErr != nil) != (in.snap.StopUnconfirmed != nil) {
			t.Errorf("instance %s: stop error %v, but the wire field is %+v", in.id, in.stopErr, in.snap.StopUnconfirmed)
		}
	}
}

// wantUnconfirmed checks the field of an unconfirmed stop of an instance: a
// try does not run, and the message names the process ID.
func wantUnconfirmed(t *testing.T, got apitypes.Instance, pid int) {
	t.Helper()
	u := got.StopUnconfirmed
	if u == nil {
		t.Fatalf("the instance in the state %s has no stop_unconfirmed field", got.State)
	}
	if u.Retrying {
		t.Error("retrying is true, want no try to run")
	}
	if !strings.Contains(u.Message, strconv.Itoa(pid)) {
		t.Errorf("message = %q, want the process ID %d in it", u.Message, pid)
	}
}

func TestUnconfirmedMessage(t *testing.T) {
	cause := errors.New("the pretend stop failed")
	named := proc.Identity{PID: 4242}
	tests := []struct {
		name string
		goos string
		left []leftProcess
		want string
	}{
		{
			name: "windows with no process",
			goos: "windows",
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				"No process that Spork recorded for it runs now. Unload the model again.",
		},
		{
			name: "windows with one named process",
			goos: "windows",
			left: []leftProcess{{id: named, name: "engine.exe"}},
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				"The process 4242 (engine.exe) may still run. " +
				"The column Command line in the Details tab of Task Manager shows what it runs. " +
				"Unload the model again. If that fails and the process is the engine, end it yourself in Task Manager, then unload the model again.",
		},
		{
			name: "linux with one process without a name",
			goos: "linux",
			left: []leftProcess{{id: named}},
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				`The process 4242 may still run. Check what it runs with "ps -ww -o args= -p 4242". ` +
				`Unload the model again. If that fails and the process is the engine, end it yourself with "kill 4242", then unload the model again.`,
		},
		{
			name: "linux with two processes, one named",
			goos: "linux",
			left: []leftProcess{{id: named, name: "engine"}, {id: proc.Identity{PID: 4243}}},
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				`The processes 4242 (engine), 4243 may still run. Check what they run with "ps -ww -o pid= -o args= -p 4242,4243". ` +
				`Unload the model again. If that fails and they belong to the engine, end them yourself with "kill 4242 4243", then unload the model again.`,
		},
		{
			name: "windows with two named processes",
			goos: "windows",
			left: []leftProcess{{id: named, name: "engine.exe"}, {id: proc.Identity{PID: 4243}, name: "worker.exe"}},
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				"The processes 4242 (engine.exe), 4243 (worker.exe) may still run. " +
				"The column Command line in the Details tab of Task Manager shows what they run. " +
				"Unload the model again. If that fails and they belong to the engine, end them yourself in Task Manager, then unload the model again.",
		},
		{
			name: "linux with ten processes",
			goos: "linux",
			left: tenProcesses(),
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				"The processes 4241, 4242, 4243, 4244, 4245, 4246, 4247, 4248, and 2 more may still run. " +
				`Check what they run with "ps -ww -o pid= -o args= -p 4241,4242,4243,4244,4245,4246,4247,4248". ` +
				`Unload the model again. If that fails and they belong to the engine, end them yourself with "kill 4241 4242 4243 4244 4245 4246 4247 4248", then unload the model again.`,
		},
		{
			name: "windows with ten processes",
			goos: "windows",
			left: tenProcesses(),
			want: "Spork could not confirm that the engine has ended: the pretend stop failed. " +
				"The processes 4241, 4242, 4243, 4244, 4245, 4246, 4247, 4248, and 2 more may still run. " +
				"The column Command line in the Details tab of Task Manager shows what they run. " +
				"Unload the model again. If that fails and they belong to the engine, end them yourself in Task Manager, then unload the model again.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := unconfirmedMessage(tc.goos, cause, tc.left); got != tc.want {
				t.Errorf("message =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// tenProcesses returns ten processes without a name, with the IDs 4241 to 4250.
func tenProcesses() []leftProcess {
	var out []leftProcess
	for i := range 10 {
		out = append(out, leftProcess{id: proc.Identity{PID: 4241 + i}})
	}
	return out
}

func TestAnUnconfirmedStopIsOnTheWire(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")

	t.Run("a stop that was asked for", func(t *testing.T) {
		h := newHarness(t)
		started := h.start(nil)
		h.untilState(started.ID, apitypes.InstanceReady)
		h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
		if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
			t.Fatalf("Stop = %v, want the cause", err)
		}
		got := h.get(started.ID)
		if got.State != apitypes.InstanceStopped {
			t.Fatalf("state = %s, want stopped", got.State)
		}
		wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
		wantUnconfirmed(t, got, started.PID)
	})

	t.Run("a load that timed out", func(t *testing.T) {
		h := newHarness(t)
		h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
		started := h.start(map[string]any{"fail": "slow"})
		failed := h.ended(started.ID)
		if failed.State != apitypes.InstanceFailed {
			t.Fatalf("state = %s, want failed", failed.State)
		}
		wantFailure(t, failed, apitypes.FailureReadyTimeout, engine.ExitUnknown)
		wantUnconfirmed(t, failed, started.PID)
	})
}

func TestTheWireFollowsTheStopError(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	id := started.ID

	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), id); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	wantWireFollows(t, h)

	// A retry that fails: the try runs, then ends with the field still set.
	before := len(h.procs.stops())
	if _, err := h.m.RequestStop(id); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the retry that fails", func() bool {
		set, retrying := tryState(h.get(id))
		return len(h.procs.stops()) == before+1 && set && !retrying
	})
	wantWireFollows(t, h)

	// A retry that works: the field goes.
	h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
	if _, err := h.m.RequestStop(id); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the retry that works", func() bool {
		set, _ := tryState(h.get(id))
		return !set
	})
	wantWireFollows(t, h)
	if got := h.get(id); got.Failure != nil {
		t.Errorf("failure = %+v after a stop that worked, want none", got.Failure)
	}
}

func TestTheWireFollowsAStopErrorOfARestoredRecord(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
	finishRecord(&record, true)
	writeState(t, layout, record)
	cause := errors.New("the pretend system has no handle left")
	h := newHarnessIn(t, layout, adopt(record), func(d *Deps) { d.Procs.(*fakeProcs).stopErr = cause })
	wantWireFollows(t, h)
	wantUnconfirmed(t, h.get("i-earlier22"), 51001)
}

func TestARetryThatFailsTellsThePage(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	id := started.ID
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), id); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}

	before, events := len(h.procs.stops()), len(h.events.all(id))
	snap, err := h.m.RequestStop(id)
	if err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	if set, retrying := tryState(snap); !set || !retrying {
		t.Fatalf("RequestStop answered %+v, want a try that runs", snap.StopUnconfirmed)
	}
	// The end of the try is seen when its two events have left.
	h.eventually("the end of the try", func() bool {
		set, retrying := tryState(h.get(id))
		return len(h.procs.stops()) == before+1 && set && !retrying && len(h.events.all(id)) == events+2
	})
	// The events of the try: one that says the try runs, then one that says it
	// is over, and the field stays in both.
	seen := h.events.all(id)[events:]
	if len(seen) != 2 {
		t.Fatalf("%d events for the try, want 2", len(seen))
	}
	for i, want := range []bool{true, false} {
		set, retrying := tryState(seen[i])
		if !set || retrying != want {
			t.Errorf("event %d: field set %v and retrying %v, want set and retrying %v", i, set, retrying, want)
		}
	}

	// A DELETE that follows the last event starts a new try, and does not join
	// the one that is over.
	events = len(h.events.all(id))
	if _, err := h.m.RequestStop(id); err != nil {
		t.Fatalf("the second RequestStop: %v", err)
	}
	h.eventually("the second try", func() bool {
		set, retrying := tryState(h.get(id))
		return len(h.procs.stops()) == before+2 && set && !retrying && len(h.events.all(id)) == events+2
	})
}

func TestARetryThatWorksClearsTheField(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")

	t.Run("a stop that was asked for", func(t *testing.T) {
		h := newHarness(t)
		started := h.start(nil)
		h.untilState(started.ID, apitypes.InstanceReady)
		h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
		if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
			t.Fatalf("Stop = %v, want the cause", err)
		}
		h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
		if _, err := h.m.RequestStop(started.ID); err != nil {
			t.Fatalf("RequestStop: %v", err)
		}
		h.eventually("the end of the field", func() bool {
			set, _ := tryState(h.get(started.ID))
			return !set
		})
		if got := h.get(started.ID); got.Failure != nil {
			t.Errorf("failure = %+v, want none for a stop that is confirmed", got.Failure)
		}
		h.start(nil)
	})

	t.Run("a load that timed out", func(t *testing.T) {
		h := newHarness(t)
		h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
		started := h.start(map[string]any{"fail": "slow"})
		h.ended(started.ID)
		h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
		if _, err := h.m.RequestStop(started.ID); err != nil {
			t.Fatalf("RequestStop: %v", err)
		}
		h.eventually("the end of the field", func() bool {
			set, _ := tryState(h.get(started.ID))
			return !set
		})
		got := h.get(started.ID)
		if got.Failure == nil || got.Failure.Code != apitypes.FailureReadyTimeout {
			t.Errorf("failure = %+v, want the code %s", got.Failure, apitypes.FailureReadyTimeout)
		}
		h.start(nil)
	})
}

func TestARestoredRecordResetsRetrying(t *testing.T) {
	tests := []struct {
		name      string
		flag      bool
		field     *apitypes.InstanceStopUnconfirmed
		wantField bool
	}{
		{
			name:      "a saved try does not run after a restart",
			flag:      true,
			field:     &apitypes.InstanceStopUnconfirmed{Retrying: true, Message: "The engine did not stop."},
			wantField: true,
		},
		{
			name:      "a record of an earlier version has no field",
			flag:      true,
			wantField: true,
		},
		{
			name:      "a record whose flag is false loses the field",
			flag:      false,
			field:     &apitypes.InstanceStopUnconfirmed{Retrying: false, Message: "The engine did not stop."},
			wantField: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
			finishRecord(&record, tc.flag)
			record.Instance.StopUnconfirmed = tc.field
			writeState(t, layout, record)
			cause := errors.New("the pretend system has no handle left")
			h := newHarnessIn(t, layout, adopt(record), func(d *Deps) { d.Procs.(*fakeProcs).stopErr = cause })
			got := h.get("i-earlier22")
			set, retrying := tryState(got)
			if set != tc.wantField {
				t.Fatalf("field set = %v, want %v", set, tc.wantField)
			}
			if retrying {
				t.Error("retrying is true after a restart, want false")
			}
			wantWireFollows(t, h)
		})
	}
}

func TestARefusedLoadNamesTheReason(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}

	check := func(what string, err error) {
		t.Helper()
		coded := wantCode(t, err, apitypes.CodeBusy)
		if coded.Detail["instance"] != started.ID {
			t.Errorf("%s: detail instance = %v, want %s", what, coded.Detail["instance"], started.ID)
		}
		if coded.Detail["reason"] != apitypes.BusyReasonStopUnconfirmed {
			t.Errorf("%s: detail reason = %v, want %s", what, coded.Detail["reason"], apitypes.BusyReasonStopUnconfirmed)
		}
		if !isUnconfirmed(err) {
			t.Errorf("%s: isUnconfirmed = false", what)
		}
	}

	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	check("a plain start", err)

	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel, Replace: started.ID})
	check("a replacement", err)

	_, _, err = h.m.start(t.Context(), StartRequest{Model: demoModel}, startNote{evict: started.ID})
	check("a swap whose stop fails", err)
}

func TestAPlainBusyRefusalHasNoReason(t *testing.T) {
	h := newHarness(t)
	h.start(nil)
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeBusy)
	if _, has := coded.Detail["reason"]; has {
		t.Errorf("detail = %v, want no reason for a model that is ready", coded.Detail)
	}
	if isUnconfirmed(err) {
		t.Error("isUnconfirmed = true for a plain busy refusal")
	}
}

func TestTheSnapshotBeforeATryKeepsItsValue(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	id := started.ID
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), id); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}

	before := h.get(id)
	if set, retrying := tryState(before); !set || retrying {
		t.Fatalf("before the try: field set %v, retrying %v", set, retrying)
	}
	stops := len(h.procs.stops())
	if _, err := h.m.RequestStop(id); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the end of the try", func() bool {
		set, retrying := tryState(h.get(id))
		return len(h.procs.stops()) == stops+1 && set && !retrying
	})
	if set, retrying := tryState(before); !set || retrying {
		t.Errorf("a snapshot taken before the try reads field set %v, retrying %v; want set and not retrying", set, retrying)
	}
}

func TestTheFieldIsLeftOutOfAnInstanceThatIsNotStuck(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	raw, err := json.Marshal(h.get(started.ID))
	if err != nil {
		t.Fatalf("encode the instance: %v", err)
	}
	if strings.Contains(string(raw), "stop_unconfirmed") {
		t.Errorf("the JSON of an instance that is not stuck has the key stop_unconfirmed: %s", raw)
	}
}

func TestTheFieldIsOnTheWireWhileStuck(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	raw, err := json.Marshal(h.get(started.ID))
	if err != nil {
		t.Fatalf("encode the instance: %v", err)
	}
	want := `"stop_unconfirmed":{"retrying":false,"message":`
	if !strings.Contains(string(raw), want) {
		t.Errorf("the JSON of a stuck instance lacks %s: %s", want, raw)
	}
}

func TestTheMessageNeverHoldsTheEngineKey(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	key := h.keyOf(started.ID)
	cause := fmt.Errorf("the pretend system read the key %s from the process", key)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); err == nil {
		t.Fatal("Stop returned no error, want the cause")
	}
	msg := h.get(started.ID).StopUnconfirmed.Message
	if strings.Contains(msg, key) {
		t.Errorf("the message holds the engine key: %q", msg)
	}
	if !strings.Contains(msg, engine.Mask) {
		t.Errorf("the message = %q, want the mask in the place of the key", msg)
	}
}

// A second request to stop an instance during a try that runs joins that try:
// it starts no stop, and it queues no event. The gate holds the first try
// until the test opens it.
func TestASecondRequestStopJoinsTheTryThatRuns(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	id := started.ID
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), id); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}

	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	stops, events := len(h.procs.stops()), len(h.events.all(id))
	first, err := h.m.RequestStop(id)
	if err != nil {
		t.Fatalf("the first RequestStop: %v", err)
	}
	if set, retrying := tryState(first); !set || !retrying {
		t.Fatalf("the first RequestStop answered %+v, want a try that runs", first.StopUnconfirmed)
	}
	// The try has reached the gate: its stop is recorded before the gate holds it.
	h.eventually("the try to reach the gate", func() bool { return len(h.procs.stops()) == stops+1 })

	second, err := h.m.RequestStop(id)
	if err != nil {
		t.Fatalf("the second RequestStop: %v", err)
	}
	if set, retrying := tryState(second); !set || !retrying {
		t.Errorf("the second RequestStop answered %+v, want the try that runs", second.StopUnconfirmed)
	}
	if n := len(h.procs.stops()); n != stops+1 {
		t.Errorf("%d stops after the second request, want the one try", n-stops)
	}

	close(gate)
	h.eventually("the end of the try", func() bool {
		set, retrying := tryState(h.get(id))
		return set && !retrying && len(h.procs.stops()) == stops+1 && len(h.events.all(id)) == events+2
	})
	// The events of the instance: one that says the try runs, and one that
	// says it is over. The second request queued none.
	seen := h.events.all(id)[events:]
	ends := 0
	for _, e := range seen {
		if set, retrying := tryState(e); set && !retrying {
			ends++
		}
	}
	if ends != 1 {
		t.Errorf("%d end events for the try, want exactly one", ends)
	}
}

// Every writer of the stop error keeps the field of the wire in step with it.
func TestTheWireFollowsEveryWriter(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")

	t.Run("a failed start that could not end its process", func(t *testing.T) {
		h := newHarness(t)
		in := &instance{
			id:       "i-failed01",
			identity: proc.Identity{PID: 4321},
			done:     make(chan struct{}),
			snap:     apitypes.Instance{ID: "i-failed01", State: apitypes.InstanceStarting},
		}
		h.m.keepFailedStart(in, cause)
		wantWireFollows(t, h)
		if set, _ := tryState(h.get("i-failed01")); !set {
			t.Error("the kept failed start has no stop_unconfirmed field")
		}
	})

	t.Run("an engine of an earlier daemon that could not be stopped", func(t *testing.T) {
		layout := newLayout(t)
		record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
		writeState(t, layout, record)
		h := newHarnessIn(t, layout, adopt(record), func(d *Deps) { d.Procs.(*fakeProcs).stopErr = cause })
		wantWireFollows(t, h)
		wantUnconfirmed(t, h.get("i-earlier22"), 51001)
	})

	t.Run("a held instance that takes the end of its record", func(t *testing.T) {
		h := newHarness(t)
		held := &instance{
			id:   "i-held0001",
			done: make(chan struct{}),
			snap: apitypes.Instance{ID: "i-held0001", State: apitypes.InstanceStarting},
		}
		close(held.done)
		h.m.mu.Lock()
		h.m.list = append([]*instance{held}, h.m.list...)
		h.m.mu.Unlock()
		next := &instance{id: held.id, snap: apitypes.Instance{ID: held.id, State: apitypes.InstanceStopped}}
		next.setUnconfirmed(cause, "The engine did not stop.")
		h.m.settleHeld(held, next)
		wantWireFollows(t, h)
		if set, _ := tryState(h.get(held.id)); !set {
			t.Error("the held instance has no stop_unconfirmed field after its record ended unconfirmed")
		}
	})
}

// wantStuckLoad checks the error of a load on demand that the fleet refuses
// while a stop is not confirmed: the class, the code, the mark, and no time,
// because no load ran.
func wantStuckLoad(t *testing.T, err error, model string) {
	t.Helper()
	var le *LoadError
	if !errors.As(err, &le) {
		t.Fatalf("error = %v, want a *LoadError", err)
	}
	if le.Model != model || le.Class != "stop_unconfirmed" || le.Code != apitypes.FailureStopFailed ||
		!le.Marked || !le.FailedAt.IsZero() {
		t.Errorf("LoadError = %+v, want the model %s, the class stop_unconfirmed, the code stop_failed, marked, and no time", le, model)
	}
}

func TestALoadOnDemandIsRefusedWhileAStopIsNotConfirmed(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	before := len(h.procs.specs())

	// The same model and another one are refused alike, with and without the
	// instance that a swap would replace.
	for _, model := range []string{demoModel, thirdModel} {
		wantStuckLoad(t, h.m.CheckLoad(t.Context(), Want{Model: model}), model)
		_, err := h.m.Swap(t.Context(), Want{Model: model}, "")
		wantStuckLoad(t, err, model)
		_, err = h.m.Swap(t.Context(), Want{Model: model}, started.ID)
		wantStuckLoad(t, err, model)
	}
	if got := len(h.procs.specs()) - before; got != 0 {
		t.Errorf("%d engines started, want none", got)
	}
	wantWireFollows(t, h)
}

func TestASwapWhoseStopFailsNamesTheReason(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })

	// The swap stops the ready instance, and that stop is not confirmed.
	_, err := h.m.Swap(t.Context(), Want{Model: thirdModel}, started.ID)
	wantStuckLoad(t, err, thirdModel)
	if got := h.get(started.ID); got.StopUnconfirmed == nil {
		t.Errorf("the replaced instance is in the state %s without the field of an unconfirmed stop", got.State)
	}
	wantWireFollows(t, h)
}

func TestALoadOnDemandWorksAfterTheStopIsConfirmed(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	wantStuckLoad(t, h.m.CheckLoad(t.Context(), Want{Model: thirdModel}), thirdModel)

	h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
	if _, err := h.m.RequestStop(started.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the stop that works", func() bool {
		set, _ := tryState(h.get(started.ID))
		return !set
	})
	if err := h.m.CheckLoad(t.Context(), Want{Model: thirdModel}); err != nil {
		t.Fatalf("CheckLoad = %v, want nil after the stop worked", err)
	}
	wantWireFollows(t, h)
}

// TestTheUnconfirmedStopWinsOverAFailedLoadMark: a load on demand fails, and the
// stop after it fails too. The fleet then holds a mark of the failed load and
// the unconfirmed stop. A check and a swap answer the unconfirmed refusal, not
// the mark: a person must unload first, whatever the failed load said.
func TestTheUnconfirmedStopWinsOverAFailedLoadMark(t *testing.T) {
	// The engine ends by itself with its failed load, and the group that it
	// leaves cannot be ended. That is the stop after the failure.
	g := &groupProcs{}
	h := newHarness(t, withGroups(g))
	h.saveFor(demoModel, map[string]any{"fail": "load"})
	g.setGroupErr(errLeft)
	failed := h.failOnDemand(demoModel)
	if failed.StopUnconfirmed == nil {
		t.Fatal("the failed load has no unconfirmed stop, want one")
	}
	h.m.mu.Lock()
	_, marked := h.m.marks[Want{Model: demoModel}]
	h.m.mu.Unlock()
	if !marked {
		t.Fatal("the failed load left no mark, so the test proves nothing")
	}

	wantStuckLoad(t, h.m.CheckLoad(t.Context(), Want{Model: demoModel}), demoModel)
	wantStuckLoad(t, h.m.CheckLoad(t.Context(), Want{Model: thirdModel}), thirdModel)
	_, err := h.m.Swap(t.Context(), Want{Model: demoModel}, "")
	wantStuckLoad(t, err, demoModel)
	_, err = h.m.Swap(t.Context(), Want{Model: thirdModel}, "")
	wantStuckLoad(t, err, thirdModel)
	wantWireFollows(t, h)
}
