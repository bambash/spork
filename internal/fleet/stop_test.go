package fleet

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

func TestStopOfAReadyInstance(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	key := h.keyOf(started.ID)

	// The stop is held, so the test can look at the state stopping.
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	stopping, err := h.m.RequestStop(started.ID)
	if err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	want := ready
	want.State = apitypes.InstanceStopping
	if !reflect.DeepEqual(stopping, want) {
		t.Errorf("RequestStop = %+v, want the ready instance in the state stopping: %+v", stopping, want)
	}
	h.eventually("the stop to reach the process", func() bool { return len(h.procs.stops()) == 1 })

	// The engine still runs: the instance is in use, it serves nothing, and
	// its key file is there for the engine to read.
	if use := h.m.InUse(); len(use) != 1 || use[0].InstanceID != started.ID {
		t.Errorf("InUse = %+v, want the instance that stops", use)
	}
	if len(h.m.Serving()) != 0 {
		t.Error("an instance that stops is served")
	}
	if h.keyOf(started.ID) != key {
		t.Error("the key file changed while the engine still ran")
	}
	// A second request changes nothing.
	again, err := h.m.RequestStop(started.ID)
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Errorf("the second RequestStop = %+v, %v; want the same instance and no error", again, err)
	}

	close(gate)
	stopped := h.ended(started.ID)
	stoppedAt := testStart().Add(3 * time.Second)
	want.State = apitypes.InstanceStopped
	want.StoppedAt = &stoppedAt
	if !reflect.DeepEqual(stopped, want) {
		t.Errorf("the stopped instance = %+v, want %+v", stopped, want)
	}

	// One stop, by the saved identity, with the grace time of the plan and
	// the stop helper, and as a root that the process manager started.
	stops := h.procs.stops()
	if len(stops) != 1 {
		t.Fatalf("%d stops, want 1", len(stops))
	}
	if want := (proc.Identity{PID: 40001, Created: 7001}); stops[0].id != want {
		t.Errorf("stopped %+v, want %+v", stops[0].id, want)
	}
	wantOpts := proc.StopOptions{Grace: 5 * time.Second, Helper: []string{h.self, stopHelperCommand}, FromStart: true}
	if !reflect.DeepEqual(stops[0].opts, wantOpts) {
		t.Errorf("stop options = %+v, want %+v", stops[0].opts, wantOpts)
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs")
	}

	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady,
		apitypes.InstanceStopping, apitypes.InstanceStopped)
	if events := h.events.all(started.ID); !reflect.DeepEqual(events[len(events)-1], want) {
		t.Errorf("the last event = %+v, want the stopped instance", events[len(events)-1])
	}

	// The key file and the instance folder are gone, and the instance
	// stays in the list.
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the stop, want nothing", names)
	}
	if len(h.m.InUse()) != 0 {
		t.Error("a stopped instance is in use")
	}
	if list := h.m.List(); len(list) != 1 || list[0].State != apitypes.InstanceStopped {
		t.Errorf("List = %+v, want the stopped instance", list)
	}

	// A stop of an instance that has ended gives the instance as it is.
	after, err := h.m.RequestStop(started.ID)
	if err != nil || !reflect.DeepEqual(after, want) {
		t.Errorf("RequestStop after the end = %+v, %v; want the stopped instance and no error", after, err)
	}
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Errorf("Stop after the end: %v", err)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Errorf("%d stops after a stop of an ended instance, want still 1", n)
	}
}

func TestStopReturnsWhenTheProcessIsGone(t *testing.T) {
	tests := []struct {
		name string
		// until is the state in which the test stops the instance.
		until      apitypes.InstanceState
		wantStates []apitypes.InstanceState
	}{
		{
			"before the engine answers", apitypes.InstanceStarting,
			[]apitypes.InstanceState{apitypes.InstanceStarting, apitypes.InstanceStopping, apitypes.InstanceStopped},
		},
		{
			"while the model loads", apitypes.InstanceLoading,
			[]apitypes.InstanceState{apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceStopping, apitypes.InstanceStopped},
		},
		{
			"when the model is ready", apitypes.InstanceReady,
			[]apitypes.InstanceState{apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady, apitypes.InstanceStopping, apitypes.InstanceStopped},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			started := h.start(nil)
			h.untilState(started.ID, tt.until)

			if err := h.m.Stop(t.Context(), started.ID); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			// Stop returned, so all of this holds now, with no wait.
			got := h.get(started.ID)
			if got.State != apitypes.InstanceStopped || got.Failure != nil || got.StoppedAt == nil {
				t.Errorf("the instance after Stop = %+v, want it stopped with no failure", got)
			}
			if h.procs.running() != 0 {
				t.Error("Stop returned while the engine process still ran")
			}
			if names := h.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q after Stop, want nothing", names)
			}
			if got := h.events.states(started.ID); !reflect.DeepEqual(got, tt.wantStates) {
				t.Errorf("the events went through the states %v, want %v", got, tt.wantStates)
			}
			if n := len(h.procs.stops()); n != 1 {
				t.Errorf("%d stops, want 1", n)
			}
		})
	}
}

func TestStopReturnsWhenItsContextEnds(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err := h.m.Stop(ctx, started.ID)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop = %v, want the error of its context", err)
	}
	// The stop goes on.
	if got := h.get(started.ID).State; got != apitypes.InstanceStopping {
		t.Errorf("state = %s, want stopping", got)
	}
	close(gate)
	if got := h.ended(started.ID); got.State != apitypes.InstanceStopped {
		t.Errorf("state = %s, want stopped", got.State)
	}
}

func TestAnInstanceThatIsNotThere(t *testing.T) {
	h := newHarness(t)
	h.start(nil)
	const id = "i-nothing2"
	_, err := h.m.RequestStop(id)
	if coded := wantCode(t, err, apitypes.CodeInstanceNotFound); coded.Detail["instance"] != id {
		t.Errorf("RequestStop: detail = %v, want the instance", coded.Detail)
	}
	wantCode(t, h.m.Stop(t.Context(), id), apitypes.CodeInstanceNotFound)
	_, err = h.m.LogTail(id, 10)
	wantCode(t, err, apitypes.CodeInstanceNotFound)
	if _, ok := h.m.Get(id); ok {
		t.Error("Get found an instance that is not there")
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process for an instance that is not there")
	}
}

func TestAStopThatFails(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	key := h.keyOf(started.ID)
	cause := errors.New("the pretend system cannot say whether the process runs")
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })

	err := h.m.Stop(t.Context(), started.ID)
	if !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	got := h.get(started.ID)
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	for _, part := range []string{"40001", cause.Error()} {
		if !strings.Contains(failure.Message, part) {
			t.Errorf("message = %q, want %q in it", failure.Message, part)
		}
	}
	// Nothing confirms that the engine is gone. So its files stay: it can
	// still read its key file.
	if h.keyOf(started.ID) != key {
		t.Error("the key file changed after a stop that failed")
	}
	if !strings.Contains(h.logs.String(), "the fleet could not stop an engine") {
		t.Errorf("the log holds no warning:\n%s", h.logs.String())
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady,
		apitypes.InstanceStopping, apitypes.InstanceStopped)

	// The engine may still hold its memory: no second model loads, and the
	// record stays however many instances end after it.
	_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if coded := wantCode(t, err, apitypes.CodeBusy); coded.Detail["instance"] != started.ID {
		t.Errorf("detail = %v, want the instance whose end is not confirmed", coded.Detail)
	}
	h.m.mu.Lock()
	for range keptEnded + 2 {
		h.m.list = append(h.m.list, &instance{id: "i-filler", snap: apitypes.Instance{ID: "i-filler", State: apitypes.InstanceStopped}})
	}
	h.m.trimLocked()
	h.m.mu.Unlock()
	if _, ok := h.m.Get(started.ID); !ok {
		t.Error("the fleet dropped the instance whose end is not confirmed")
	}

	// A second Stop tries again, and gives the error again while the stop
	// still fails.
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Errorf("the second Stop = %v, want the cause", err)
	}
	if n := len(h.procs.stops()); n != 2 {
		t.Errorf("%d stops, want 2: a stop tries again", n)
	}

	// A third Stop that works confirms the end. The files go, and a model
	// can start.
	h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
	snap, err := h.m.RequestStop(started.ID)
	if err != nil || snap.State != apitypes.InstanceStopped {
		t.Fatalf("RequestStop = %s, %v; want the instance as it is", snap.State, err)
	}
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("the third Stop: %v", err)
	}
	if got := h.get(started.ID); got.Failure != nil {
		t.Errorf("failure = %+v after a stop that worked, want none", got.Failure)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
	h.eventually("the event of the confirmed end", func() bool {
		all := h.events.all(started.ID)
		return len(all) > 0 && all[len(all)-1].Failure == nil && all[len(all)-1].State == apitypes.InstanceStopped
	})
	h.start(nil)
}

func TestAStopThatFailsAfterATimeoutKeepsTheCodeOfTheTimeout(t *testing.T) {
	h := newHarness(t)
	cause := errors.New("the pretend system cannot say whether the process runs")
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	started := h.start(map[string]any{"fail": "slow"})
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureReadyTimeout, engine.ExitUnknown)
	for _, part := range []string{"14s", "could not confirm", cause.Error()} {
		if !strings.Contains(failure.Message, part) {
			t.Errorf("message = %q, want %q in it", failure.Message, part)
		}
	}
	if _, err := os.Stat(filepath.Join(h.layout.InstancesDir(), started.ID, engine.KeyFileName)); err != nil {
		t.Errorf("the key file is gone after a stop that failed: %v", err)
	}
}

// The process ID of an engine that has ended can belong to another process.
// That process is not the fleet's to stop, and the engine is gone.
func TestAStopOfAProcessIDThatBelongsToAnotherProcess(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.procs.set(func(p *fakeProcs) { p.stopErr = proc.ErrIdentityMismatch })

	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got := h.get(started.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = %+v, want it stopped with no failure", got)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the stop, want nothing", names)
	}
}

// The files of an instance go when its engine has ended. A file that the
// engine itself left in the folder is not the fleet's to remove.
func TestTheFleetRemovesOnlyTheFilesOfThePlan(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	dir := filepath.Join(h.layout.InstancesDir(), started.ID)
	own := filepath.Join(dir, "engine-cache.bin")
	if err := os.WriteFile(own, []byte("pretend cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, engine.KeyFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the key file is still there after the stop: %v", err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("the file of the engine is gone: %v", err)
	}
}

func TestLogTail(t *testing.T) {
	h := newHarness(t)
	h.procs.set(func(p *fakeProcs) {
		p.chatter = func(string) []string { return []string{"level=INFO msg=one", "level=INFO msg=two"} }
	})
	started := h.start(nil)
	all := []string{"level=INFO msg=one", "level=INFO msg=two", "level=INFO msg=listening addr=127.0.0.1:40100 model=mirepoix-9b"}

	tests := []struct {
		lines int
		want  []string
	}{
		{200, all},
		{3, all},
		{2, all[1:]},
		{1, all[2:]},
		{0, []string{}},
		{-4, []string{}},
	}
	for _, tt := range tests {
		got, err := h.m.LogTail(started.ID, tt.lines)
		if err != nil {
			t.Fatalf("LogTail(%d): %v", tt.lines, err)
		}
		if got == nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("LogTail(%d) = %#v, want %#v", tt.lines, got, tt.want)
		}
	}

	// The log stays readable after the instance has ended.
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got, err := h.m.LogTail(started.ID, 1)
	if err != nil || !reflect.DeepEqual(got, []string{stoppedLine}) {
		t.Errorf("LogTail after the stop = %q, %v; want the last line of the engine", got, err)
	}
}

func TestLogTailOfAnEngineThatWroteNothing(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	if err := os.Remove(h.procs.last().spec.LogFile); err != nil {
		t.Fatal(err)
	}
	got, err := h.m.LogTail(started.ID, 10)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("LogTail = %#v, %v; want an empty list that is not nil", got, err)
	}
}

func TestTheFleetKeepsTheLastTenInstancesThatEnded(t *testing.T) {
	h := newHarness(t)
	var ids []string
	for range 12 {
		// The process of each start ends at once, so the instance fails.
		started := h.start(map[string]any{"fail": "refuse"})
		h.ended(started.ID)
		ids = append([]string{started.ID}, ids...)
	}
	list := h.m.List()
	if len(list) != keptEnded {
		t.Fatalf("List holds %d instances, want %d", len(list), keptEnded)
	}
	for i, instance := range list {
		if instance.ID != ids[i] {
			t.Fatalf("List[%d] = %s, want %s: the newest first", i, instance.ID, ids[i])
		}
	}
	if saved := h.savedState().Instances; len(saved) != keptEnded || saved[0].Instance.ID != ids[0] {
		t.Errorf("the state file holds %d instances, want the same %d", len(saved), keptEnded)
	}
	if _, ok := h.m.Get(ids[11]); ok {
		t.Error("the fleet still knows the oldest instance")
	}

	// The instance that runs does not count: ten ended ones stay beside it.
	running := h.start(nil)
	list = h.m.List()
	if len(list) != keptEnded+1 || list[0].ID != running.ID || list[keptEnded].ID != ids[9] {
		t.Errorf("List holds %d instances with %s first, want the running one and ten ended ones", len(list), list[0].ID)
	}
}

// A ready engine outlives the daemon, and the next daemon takes it over. So
// a fleet that closes leaves the ready engine alone, and the state file
// still names it.
func TestCloseLeavesTheReadyEngineRunning(t *testing.T) {
	state := apitypes.InstanceReady
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, state)
	key := h.keyOf(started.ID)
	before := []apitypes.InstanceState{apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady}
	h.wantStates(started.ID, before...)

	h.close()

	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("Close stopped %d processes, want none", n)
	}
	if h.procs.running() != 1 {
		t.Error("the engine process ended with the fleet")
	}
	if h.keyOf(started.ID) != key {
		t.Error("the key file changed when the fleet closed")
	}
	saved := h.savedState().Instances
	if len(saved) != 1 || saved[0].Instance.State != state || saved[0].Process != (proc.Identity{PID: 40001, Created: 7001}) {
		t.Errorf("the state file = %+v, want the instance in the state %s with its process", saved, state)
	}
	if got := h.events.states(started.ID); !reflect.DeepEqual(got, before) {
		t.Errorf("Close published events: the states went from %v to %v", before, got)
	}
	if _, asleep := h.clock.state(); asleep != 0 {
		t.Errorf("%d goroutines still sleep after Close", asleep)
	}

	// A closed fleet takes no start and no stop.
	if _, err := h.m.Start(t.Context(), StartRequest{Model: demoModel}); !errors.Is(err, ErrClosed) {
		t.Errorf("Start after Close = %v, want ErrClosed", err)
	}
	if _, err := h.m.RequestStop(started.ID); !errors.Is(err, ErrClosed) {
		t.Errorf("RequestStop after Close = %v, want ErrClosed", err)
	}
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, ErrClosed) {
		t.Errorf("Stop after Close = %v, want ErrClosed", err)
	}
	if got := h.get(started.ID).State; got != state {
		t.Errorf("state after Close = %s, want %s", got, state)
	}
	// Close can be called again.
	h.close()
}

// An engine that has not finished its load cannot be taken over by the next
// daemon, so Close stops it.
func TestCloseStopsAnEngineThatIsNotReady(t *testing.T) {
	for _, state := range []apitypes.InstanceState{apitypes.InstanceStarting, apitypes.InstanceLoading} {
		t.Run(string(state), func(t *testing.T) {
			h := newHarness(t)
			started := h.start(nil)
			h.untilState(started.ID, state)

			h.close()

			stops := h.procs.stops()
			wantOpts := proc.StopOptions{Grace: 5 * time.Second, Helper: []string{h.self, stopHelperCommand}, FromStart: true}
			if len(stops) != 1 || !reflect.DeepEqual(stops[0].opts, wantOpts) {
				t.Errorf("stops = %+v, want one stop with the options %+v", stops, wantOpts)
			}
			if h.procs.running() != 0 {
				t.Error("the engine process still runs after Close")
			}
			if got := h.get(started.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
				t.Errorf("the instance = %+v, want it stopped with no failure", got)
			}
			if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
				t.Errorf("the state file = %+v, want the stopped instance", saved)
			}
			if names := h.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q after Close, want nothing", names)
			}
		})
	}
}

// In demo mode a pretend engine holds nothing that is worth keeping.
func TestCloseWithStopOnCloseStopsTheEngine(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.StopOnClose = true })
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	h.close()

	stops := h.procs.stops()
	wantOpts := proc.StopOptions{Grace: 5 * time.Second, Helper: []string{h.self, stopHelperCommand}, FromStart: true}
	if len(stops) != 1 || !reflect.DeepEqual(stops[0].opts, wantOpts) {
		t.Errorf("stops = %+v, want one stop with the options %+v", stops, wantOpts)
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs after Close")
	}
	got := h.get(started.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = %+v, want it stopped with no failure", got)
	}
	if got := h.events.states(started.ID); !reflect.DeepEqual(got, []apitypes.InstanceState{
		apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady, apitypes.InstanceStopping, apitypes.InstanceStopped,
	}) {
		t.Errorf("the events went through the states %v, want the stop last", got)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file = %+v, want the stopped instance", saved)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after Close, want nothing", names)
	}
}

func TestCloseWithStopOnCloseAndNothingToStop(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.StopOnClose = true })
	started := h.start(map[string]any{"fail": "refuse"})
	h.ended(started.ID)
	h.close()
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("Close stopped %d processes of instances that had ended", n)
	}
}

func TestCloseWaitsForAStopThatIsUnderWay(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	if _, err := h.m.RequestStop(started.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the stop to reach the process", func() bool { return len(h.procs.stops()) == 1 })

	closed := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), testWait)
		defer cancel()
		closed <- h.m.Close(ctx)
	}()
	select {
	case err := <-closed:
		t.Fatalf("Close returned %v while the stop was under way", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(gate)
	if err := <-closed; err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := h.get(started.ID).State; got != apitypes.InstanceStopped {
		t.Errorf("state = %s, want stopped: the stop was done before Close returned", got)
	}
}

// A stop asked by the user is under way, and its grace time outlasts the
// context of Close. Close returns the error of its context, and the engine
// is ended at once all the same.
func TestCloseReturnsWhenItsContextEnds(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	gate := make(chan struct{})
	defer close(gate)
	h.procs.set(func(p *fakeProcs) {
		p.stopGate = gate
		p.gateGraced = true
	})
	if _, err := h.m.RequestStop(started.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.eventually("the stop to reach the process", func() bool { return len(h.procs.stops()) == 1 })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := h.m.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v, want the error of its context", err)
	}
	stops := h.procs.stops()
	if len(stops) != 2 || stops[0].opts.Grace != 5*time.Second || stops[1].opts.Grace != 0 {
		t.Errorf("stops = %+v, want the stop of the user with 5s, then a hard end with no grace time", stops)
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs after Close")
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file = %+v, want the instance as stopped", saved)
	}
	if !strings.Contains(h.logs.String(), "so it ends the engine now") {
		t.Errorf("the log does not say that the engine was ended at once:\n%s", h.logs.String())
	}
}

// graceAdapter is the fake engine with another grace time in its stop rule.
type graceAdapter struct {
	*fake.Adapter
	grace time.Duration
}

// Plan returns the plan of the fake engine with the grace time of a.
func (a graceAdapter) Plan(ctx context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	plan, err := a.Adapter.Plan(ctx, req)
	plan.Stop.Grace = a.grace
	return plan, err
}

// withGrace makes the fake engine of a harness plan the grace time grace.
func withGrace(t *testing.T, grace time.Duration) func(*Deps) {
	return func(d *Deps) {
		e, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake engine: %v", err)
		}
		adapter, ok := e.(*fake.Adapter)
		if !ok {
			t.Fatalf("the fake engine is a %T", e)
		}
		d.Engines = mustRegistry(t, graceAdapter{Adapter: adapter, grace: grace})
	}
}

// closeContext returns a context whose deadline is d from now on the clock
// of the harness. A timer of the system ends it when a test hangs.
func closeContext(t *testing.T, h *harness, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), h.clock.Now().Add(d))
	hang := time.AfterFunc(testWait, cancel)
	t.Cleanup(func() {
		hang.Stop()
		cancel()
	})
	return ctx
}

// The daemon gives Close a few seconds, and an engine can ask for a longer
// grace time. The stop gets the time that Close has left less the reserve
// for the hard end, and the engine ends before Close returns.
func TestCloseFitsTheGraceTimeIntoItsContext(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.StopOnClose = true }, withGrace(t, 30*time.Second))
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	if err := h.m.Close(closeContext(t, h, 10*time.Second)); err != nil {
		t.Fatalf("Close: %v", err)
	}
	stops := h.procs.stops()
	if want := 10*time.Second - closeReserve; len(stops) != 1 || stops[0].opts.Grace != want {
		t.Errorf("stops = %+v, want one stop with the grace time %v", stops, want)
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs after Close")
	}
	if got := h.get(started.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = %+v, want it stopped with no failure", got)
	}
	if !strings.Contains(h.logs.String(), "gets only the time that is left") {
		t.Errorf("the log does not say that the grace time was cut:\n%s", h.logs.String())
	}
}

// A context that has ended before Close leaves no time for a request, and
// the engine is ended at once.
func TestCloseWithAnEndedContextStillEndsTheEngine(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.StopOnClose = true })
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.m.Close(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Close = %v, want nil or the error of its context", err)
	}
	stops := h.procs.stops()
	if len(stops) == 0 {
		t.Fatal("Close stopped nothing")
	}
	for _, s := range stops {
		if s.opts.Grace != 0 {
			t.Errorf("a stop had the grace time %v, want none", s.opts.Grace)
		}
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs after Close")
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file = %+v, want the instance as stopped", saved)
	}
}

// TestStopAllStopsEveryInstanceThatHasNotEnded checks the unload of a stop
// with engines: every instance that runs is gone when StopAll returns, and
// the fleet stays open for the rest of the stop.
func TestStopAllStopsEveryInstanceThatHasNotEnded(t *testing.T) {
	h := newHarness(t)
	ready := h.readyDemo()
	if err := h.m.StopAll(t.Context()); err != nil {
		t.Fatalf("StopAll: %v", err)
	}
	if got := h.get(ready.ID); got.State != apitypes.InstanceStopped {
		t.Errorf("the instance after StopAll is %s, want stopped", got.State)
	}
	if n := len(h.procs.stops()); n != 1 {
		t.Errorf("%d stops, want 1", n)
	}
	if err := h.m.StopAll(t.Context()); err != nil {
		t.Errorf("StopAll with nothing running: %v", err)
	}
}

// gateLog holds the goroutine that logs the message until release closes.
type gateLog struct {
	slog.Handler
	message string
	reached chan<- struct{}
	release <-chan struct{}
}

func (g gateLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == g.message {
		g.reached <- struct{}{}
		<-g.release
	}
	return g.Handler.Handle(ctx, r)
}

func TestCloseWaitsForTheSaveOfAStop(t *testing.T) {
	reached, gate := make(chan struct{}, 1), make(chan struct{})
	h := newHarness(t, func(d *Deps) {
		d.Logger = slog.New(gateLog{
			Handler: d.Logger.Handler(),
			message: "a stop of an instance was asked for",
			reached: reached,
			release: gate,
		})
	})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	ready := h.untilState(h.start(nil).ID, apitypes.InstanceReady)
	savedReady(h, ready.ID)

	stopped := make(chan error, 1)
	go func() {
		_, err := h.m.RequestStop(ready.ID)
		stopped <- err
	}()
	h.eventually("the stop to reach its log line", func() bool { return len(reached) == 1 })
	<-reached

	// The watcher ends the stop by itself. Then only the count of the save can
	// hold Close.
	h.m.mu.Lock()
	in := h.m.findLocked(ready.ID)
	h.m.mu.Unlock()
	in.wake()
	h.ended(ready.ID)

	wantCloseWaits(h)
	release()
	if err := <-stopped; err != nil {
		t.Errorf("RequestStop: %v", err)
	}
	h.close()
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file after Close = %+v, want the instance as stopped", saved)
	}
}

// The retry of a stop of a restored instance needs the proof of its record, as
// the first stop does. Without one, the retry gives errNotProven and no process
// gets a signal.
func TestARetryOfARestoredInstanceNeedsAProof(t *testing.T) {
	h := newHarness(t, noBootID, adoptIDs(firstEngine))
	done := make(chan struct{})
	close(done)
	in := &instance{
		id:       "i-retry",
		identity: firstEngine,
		restored: true,
		stopErr:  errEarlierStopFailed,
		done:     done,
		snap:     apitypes.Instance{ID: "i-retry", State: apitypes.InstanceStopped},
	}
	h.m.mu.Lock()
	h.m.list = append(h.m.list, in)
	h.m.mu.Unlock()
	err := h.m.Stop(t.Context(), "i-retry")
	if !errors.Is(err, errNotProven) {
		t.Errorf("Stop = %v, want %v", err, errNotProven)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if !h.procs.Alive(firstEngine) {
		t.Error("the retry ended a process without a proof")
	}
}
