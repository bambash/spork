package fleet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// blockKey makes the key file of an instance unreadable on every system with
// no wait: the file moves aside, and a folder takes its name. A read of a
// folder fails at once. The returned function puts the file back.
func blockKey(t *testing.T, h *harness, id string) (free func()) {
	t.Helper()
	path := filepath.Join(h.layout.InstancesDir(), id, fleetKeyFileName)
	kept := path + ".kept"
	if err := os.Rename(path, kept); err != nil {
		t.Fatalf("move the key file aside: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("put a folder in the place of the key file: %v", err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove the folder in the place of the key file: %v", err)
		}
		if err := os.Rename(kept, path); err != nil {
			t.Fatalf("put the key file back: %v", err)
		}
	}
}

// blockingReady is the fake adapter with a question that does not answer
// until its context ends, or until release closes. Then it answers ready. The
// question sends its answer to started when it begins.
type blockingReady struct {
	engine.Engine
	started chan struct{}
	once    sync.Once
	release chan struct{}
}

func (b *blockingReady) Ready(ctx context.Context, _ engine.Endpoint) (engine.Readiness, error) {
	b.once.Do(func() { close(b.started) })
	var released <-chan struct{}
	if b.release != nil {
		released = b.release
	}
	select {
	case <-released:
		return engine.Readiness{State: engine.StateReady}, nil
	case <-ctx.Done():
		return engine.Readiness{}, ctx.Err()
	}
}

// ChecksKey passes the key question on to the fake adapter.
func (b *blockingReady) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	checker, ok := b.Engine.(engine.KeyChecker)
	if !ok {
		return false, errors.New("the adapter has no key question")
	}
	return checker.ChecksKey(ctx, ep)
}

// blockingQuestion puts a blockingReady in the place of the fake adapter.
func blockingQuestion(t *testing.T, b *blockingReady) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake adapter: %v", err)
		}
		b.Engine = inner
		d.Engines = mustRegistry(t, b)
	}
}

// keyPath returns the path of the key file of an instance.
func keyPath(h *harness, id string) string {
	return filepath.Join(h.layout.InstancesDir(), id, fleetKeyFileName)
}

// countStates counts the states of a list that equal want.
func countStates(list []apitypes.InstanceState, want apitypes.InstanceState) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

// wantWaiting checks that an instance waits for its key file, with no request
// and no change of the engine. asked is the count of questions before the
// restart of the daemon.
func wantWaiting(t *testing.T, h *harness, id string, asked int) {
	t.Helper()
	got := h.get(id)
	if got.State != apitypes.InstanceStarting || got.Detail != heldKeyDetail {
		t.Fatalf("the instance = state %s and detail %q, want starting with the text of the wait", got.State, got.Detail)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if n := h.procs.questions(); n != asked {
		t.Errorf("%d questions to an engine, want none after the restart", n-asked)
	}
	if n := len(h.m.Serving()); n != 0 {
		t.Errorf("Serving = %d entries, want none", n)
	}
}

// Acceptance: a key file that exists and cannot be read keeps the engine, and
// the instance waits in the state starting with its text.
func TestAKeyFileThatCannotBeReadKeepsTheEngine(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	if second.procs.running() != 1 {
		t.Error("the engine does not run after the restart")
	}
	if _, err := os.Stat(keyPath(second, ready.ID)); err != nil {
		t.Errorf("the key file is not where it was: %v", err)
	}
	if saved := second.savedState(); len(saved.Instances) != 1 || saved.Instances[0].Instance.State != apitypes.InstanceReady {
		t.Errorf("the state file does not keep the record as ready: %+v", saved.Instances)
	}

	_, err := second.m.Start(t.Context(), StartRequest{Model: demoModel})
	wantCode(t, err, apitypes.CodeBusy)

	before := len(second.clock.sleeps())
	second.until("three looks at the key file", func() bool { return len(second.clock.sleeps()) >= before+3 })
	wantWaiting(t, second, ready.ID, asked)
}

// A held engine is taken over when its key file reads: the same process, port
// and load times, and the key in Serving.
func TestAHeldEngineIsTakenOverWhenItsKeyFileReads(t *testing.T) {
	first := newHarness(t)
	ready, key := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	free()

	got := second.untilState(ready.ID, apitypes.InstanceReady)
	if got.PID != ready.PID || got.Port != ready.Port || got.Failure != nil {
		t.Errorf("the instance = %+v, want the engine of %+v", got, ready)
	}
	if got.ReadyAt == nil || !got.ReadyAt.Equal(*ready.ReadyAt) || got.LoadSeconds == nil || *got.LoadSeconds != *ready.LoadSeconds {
		t.Errorf("the times of the load changed: %+v, want those of %+v", got, ready)
	}
	serving := second.m.Serving()
	if len(serving) != 1 || serving[0].InstanceID != ready.ID || serving[0].Endpoint.Key.Reveal() != key {
		t.Errorf("Serving = %d entries, want the instance with its key", len(serving))
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	second.eventually("the ready event", func() bool {
		return countStates(second.events.states(ready.ID), apitypes.InstanceReady) >= 1
	})
	if n := countStates(second.events.states(ready.ID), apitypes.InstanceReady); n != 1 {
		t.Errorf("%d ready events, want one", n)
	}
	if err := second.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if n := len(second.procs.stops()); n != 1 {
		t.Errorf("%d stops after a stop, want one", n)
	}
}

// A key file that goes away while the engine waits is a lost engine: the
// proven engine is stopped, as a key file that is missing always was.
func TestAKeyFileThatGoesAwayWhileItIsHeldIsALostEngine(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	if err := os.Remove(keyPath(second, ready.ID)); err != nil {
		t.Fatalf("remove the folder in the place of the key file: %v", err)
	}

	got := second.ended(ready.ID)
	wantFailure(t, got, apitypes.FailureDaemonRestarted, engine.ExitUnknown)
	stops := second.procs.stops()
	if len(stops) != 1 || stops[0].id != firstEngine {
		t.Errorf("stops = %+v, want one stop of the saved identity", stops)
	}
}

// An engine that ends while its key file is held ends its record, with the
// message of a held record.
func TestAnEngineThatEndsWhileItsKeyFileIsHeld(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	second.procs.exit(firstEngine, 0)

	got := second.ended(ready.ID)
	failure := wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if !strings.HasPrefix(failure.Message, endedHeldMessage) {
		t.Errorf("message = %q, want the text %q", failure.Message, endedHeldMessage)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none for an engine that ended", n)
	}
	second.start(nil)
}

// A stop of a held engine that the record proves stops the engine. A stop of
// one that the record does not prove signals nothing, and ends as left
// running.
func TestAStopOfAHeldEngine(t *testing.T) {
	t.Run("proven", func(t *testing.T) {
		first := newHarness(t)
		ready, _ := readyThenClosed(first)
		blockKey(t, first, ready.ID)

		asked := first.procs.questions()
		second := first.restart()
		wantWaiting(t, second, ready.ID, asked)
		if err := second.m.Stop(t.Context(), ready.ID); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		got := second.get(ready.ID)
		if got.State != apitypes.InstanceStopped || got.Failure != nil {
			t.Errorf("the instance = state %s and failure %+v, want stopped with no failure", got.State, got.Failure)
		}
		stops := second.procs.stops()
		if len(stops) != 1 || stops[0].id != firstEngine {
			t.Errorf("stops = %+v, want one stop of the saved identity", stops)
		}
	})
	t.Run("unproven", func(t *testing.T) {
		first := newHarness(t)
		ready, _ := readyThenClosed(first)
		blockKey(t, first, ready.ID)

		asked := first.procs.questions()
		second := first.restart(onBoot("boot-a"))
		wantWaiting(t, second, ready.ID, asked)
		if err := second.m.Stop(t.Context(), ready.ID); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		got := second.get(ready.ID)
		wantFailure(t, got, apitypes.FailureLeftRunning, engine.ExitUnknown)
		if n := len(second.procs.stops()); n != 0 {
			t.Errorf("%d stops of an engine that is not proven, want none", n)
		}
		if second.procs.running() != 1 {
			t.Error("the engine that is not proven does not run any more")
		}
	})
}

// TestTheLogSaysHowAStopOfAHeldEngineEnded: the log says whether the fleet
// stopped the engine, or whether the engine had ended before the stop. The
// last two cases guard the warnings, which do not change.
func TestTheLogSaysHowAStopOfAHeldEngineEnded(t *testing.T) {
	const (
		stopped = "stopped an engine that waited for its key file"
		ended   = "an engine that waited for its key file had ended before its stop"
		warned  = "the fleet could not stop an engine that waits for its key file"
	)
	cases := []struct {
		name     string
		restart  []func(*Deps)
		setup    func(h *harness)
		wantStop bool
		wantEnd  bool
		wantWarn bool
		wantErr  bool
	}{
		{name: "proven, runs", wantStop: true},
		{name: "proven, ended", setup: func(h *harness) { h.procs.exit(firstEngine, 0) }, wantEnd: true},
		{name: "not proven, ended", restart: []func(*Deps){onBoot("boot-a")},
			setup: func(h *harness) { h.procs.exit(firstEngine, 0) }, wantEnd: true},
		{name: "not proven, runs", restart: []func(*Deps){onBoot("boot-a")}},
		{name: "the stop fails", setup: func(h *harness) {
			h.procs.set(func(p *fakeProcs) {
				p.stopErrOf = map[proc.Identity]error{firstEngine: errors.New("the process would not end")}
			})
		}, wantWarn: true, wantErr: true},
		{name: "ended, and the stop fails", setup: func(h *harness) {
			h.procs.exit(firstEngine, 0)
			h.procs.set(func(p *fakeProcs) {
				p.stopErrOf = map[proc.Identity]error{firstEngine: errors.New("the group would not end")}
			})
		}, wantWarn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := newHarness(t)
			ready, _ := readyThenClosed(first)
			blockKey(t, first, ready.ID)

			asked := first.procs.questions()
			second := first.restart(tc.restart...)
			wantWaiting(t, second, ready.ID, asked)
			if tc.setup != nil {
				tc.setup(second)
			}
			err := second.m.Stop(t.Context(), ready.ID)
			if (err != nil) != tc.wantErr {
				t.Errorf("Stop: error %v, want an error: %v", err, tc.wantErr)
			}
			logs := second.logs.String()
			if got := strings.Count(logs, stopped); got != boolCount(tc.wantStop) {
				t.Errorf("%d lines of %q, want %d; the log:\n%s", got, stopped, boolCount(tc.wantStop), logs)
			}
			if got := strings.Count(logs, ended); got != boolCount(tc.wantEnd) {
				t.Errorf("%d lines of %q, want %d; the log:\n%s", got, ended, boolCount(tc.wantEnd), logs)
			}
			if got := strings.Contains(logs, warned); got != tc.wantWarn {
				t.Errorf("the warning is in the log: %v, want %v; the log:\n%s", got, tc.wantWarn, logs)
			}
		})
	}
}

// boolCount is 1 for true and 0 for false.
func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A close of the daemon while the instance waits keeps the record as it was
// read, and the next daemon takes the engine over.
func TestAFleetThatClosesLeavesAHeldEngineToTheNextOne(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	before := second.stateText()
	second.close()
	if after := second.stateText(); after != before {
		t.Errorf("the state file changed on close:\n%s\nwant:\n%s", after, before)
	}
	if second.procs.running() != 1 || len(second.procs.stops()) != 0 {
		t.Errorf("Close changed the engine: %d run, %d stops", second.procs.running(), len(second.procs.stops()))
	}

	free()
	third := second.restart()
	if got := third.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the third daemon shows the state %s, want ready", got.State)
	}
	if n := len(third.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// A stop of the daemon while the instance waits stops a proven engine.
func TestStopOnCloseStopsAHeldEngine(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart(func(d *Deps) { d.StopOnClose = true })
	wantWaiting(t, second, ready.ID, asked)
	second.close()
	if got := second.get(ready.ID); got.State != apitypes.InstanceStopped {
		t.Errorf("the state = %s, want stopped", got.State)
	}
	stops := second.procs.stops()
	if len(stops) != 1 || stops[0].id != firstEngine {
		t.Errorf("stops = %+v, want one stop of the saved identity", stops)
	}
}

// A close during the question to a held engine stops nothing: a canceled
// question says nothing about the engine.
func TestACloseDuringTheQuestionToAHeldEngineStopsNothing(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	blocker := &blockingReady{started: make(chan struct{})}
	asked := first.procs.questions()
	second := first.restart(blockingQuestion(t, blocker))
	wantWaiting(t, second, ready.ID, asked)
	free()
	second.until("the question to the engine", func() bool {
		select {
		case <-blocker.started:
			return true
		default:
			return false
		}
	})
	second.close()

	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops after a close during the question, want none", n)
	}
	if saved := second.savedState(); len(saved.Instances) != 1 || saved.Instances[0].Instance.State != apitypes.InstanceReady {
		t.Errorf("the state file does not keep the record as ready: %+v", saved.Instances)
	}
	if second.procs.running() != 1 {
		t.Error("the engine does not run after the close")
	}
}

// Another process that takes the process ID of a held engine is not the
// engine. The fleet asks it nothing and signals nothing, also when the key file
// reads again, and the record ends as a lost engine ends.
func TestAnotherProcessWithTheIDOfAHeldEngineIsLeftAlone(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
	second.procs.exit(firstEngine, 0)
	// The same process ID with another creation stamp is another process.
	second.procs.adopt(proc.Identity{PID: firstEngine.PID, Created: firstEngine.Created + 1})
	free()

	got := second.ended(ready.ID)
	wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if n := second.procs.questions(); n != asked {
		t.Errorf("%d questions went to a port after the restart, want none", n-asked)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops of the other process, want none", n)
	}
	if second.procs.running() != 1 {
		t.Error("the other process does not run any more")
	}
}

// A stop asked for during the question to a held engine wins over the swap: the
// engine is stopped, and Stop returns nil.
func TestAStopAskedDuringTheQuestionWinsOverTheTakeOver(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	blocker := &blockingReady{started: make(chan struct{}), release: make(chan struct{})}
	asked := first.procs.questions()
	second := first.restart(blockingQuestion(t, blocker))
	wantWaiting(t, second, ready.ID, asked)
	free()
	second.until("the question to the engine", func() bool {
		select {
		case <-blocker.started:
			return true
		default:
			return false
		}
	})

	stopped := make(chan error, 1)
	go func() { stopped <- second.m.Stop(t.Context(), ready.ID) }()
	second.until("the stop asked for", func() bool { return second.get(ready.ID).State == apitypes.InstanceStopping })
	close(blocker.release)

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(testWait):
		t.Fatal("Stop did not return")
	}
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = state %s and failure %+v, want stopped with no failure", got.State, got.Failure)
	}
	stops := second.procs.stops()
	if len(stops) != 1 || stops[0].id != firstEngine {
		t.Errorf("stops = %+v, want one stop of the saved identity", stops)
	}
}

// A stop asked for while the fleet waits for the question to a held engine
// shows as stopping in the state file.
func TestAStopAskedForShowsAsStoppingInTheStateFile(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	free := blockKey(t, first, ready.ID)

	blocker := &blockingReady{started: make(chan struct{}), release: make(chan struct{})}
	asked := first.procs.questions()
	second := first.restart(blockingQuestion(t, blocker))
	wantWaiting(t, second, ready.ID, asked)
	free()
	second.until("the question to the engine", func() bool {
		select {
		case <-blocker.started:
			return true
		default:
			return false
		}
	})

	stopped := make(chan error, 1)
	go func() { stopped <- second.m.Stop(t.Context(), ready.ID) }()
	second.until("the state file says stopping", func() bool {
		saved := second.savedState()
		return len(saved.Instances) == 1 && saved.Instances[0].Instance.State == apitypes.InstanceStopping
	})
	close(blocker.release)

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(testWait):
		t.Fatal("Stop did not return")
	}
}

// A key file with no access for the account keeps the engine. The test needs
// a file that the account cannot read, so it skips where that is not possible.
func TestAKeyFileWithNoAccessKeepsTheEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a mode of a file has no meaning on Windows")
	}
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	path := keyPath(first, ready.ID)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("remove the access to the key file: %v", err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("the account can still read the file, as root does")
	}

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)
}
