package fleet

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

// progressOf writes the progress of each snapshot, with "-" for a progress
// that is not known.
func progressOf(snaps []apitypes.Instance) []string {
	var out []string
	for _, s := range snaps {
		if s.Progress == nil {
			out = append(out, "-")
			continue
		}
		out = append(out, fmt.Sprintf("%.2f", *s.Progress))
	}
	return out
}

// untilProgress lets the time pass until the instance shows the progress. A
// negative value stands for a progress that is not known.
func (h *harness) untilProgress(id string, want float64) {
	h.t.Helper()
	h.until(fmt.Sprintf("the progress %v", want), func() bool {
		got := h.get(id).Progress
		if want < 0 {
			return got == nil
		}
		return got != nil && *got == want
	})
}

func TestALoadGoesFromStartingToLoadingToReady(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)

	// The fake engine reports its load after a tenth of the load time.
	loading := h.untilState(started.ID, apitypes.InstanceLoading)
	if loading.Progress == nil || *loading.Progress != 0 {
		t.Errorf("progress at the start of the load = %v, want 0", loading.Progress)
	}
	if got := h.clock.Now().Sub(testStart()); got != 200*time.Millisecond {
		t.Errorf("the load showed after %s, want the 200 ms of the first pause", got)
	}
	if loading.ReadyAt != nil || loading.LoadSeconds != nil || loading.StoppedAt != nil || loading.Failure != nil {
		t.Errorf("an instance that loads has a time or a failure: %+v", loading)
	}

	ready := h.untilState(started.ID, apitypes.InstanceReady)
	one, readyAt, seconds := 1.0, testStart().Add(3*time.Second), 3.0
	want := started
	want.State = apitypes.InstanceReady
	want.Progress = &one
	want.ReadyAt = &readyAt
	want.LoadSeconds = &seconds
	if !reflect.DeepEqual(ready, want) {
		t.Errorf("the ready instance = %+v, want %+v", ready, want)
	}

	// Each change arrived as an event, in order.
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady)
	events := h.events.all(started.ID)
	if got, want := progressOf(events), []string{"-", "0.00", "0.22", "0.67", "1.00"}; !slices.Equal(got, want) {
		t.Errorf("the events carry the progress %v, want %v", got, want)
	}
	if last := events[len(events)-1]; !reflect.DeepEqual(last, want) {
		t.Errorf("the last event = %+v, want the ready instance %+v", last, want)
	}
}

func TestAReadyInstanceIsServedAndInUse(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	key := h.keyOf(started.ID)

	serving := h.m.Serving()
	if len(serving) != 1 {
		t.Fatalf("Serving = %v, want the one ready instance", serving)
	}
	got := serving[0]
	if got.InstanceID != started.ID || got.ModelID != demoModel || got.ServedName != "mirepoix-9b" {
		t.Errorf("Serving = %+v, want the instance, the model ID and the served name", got)
	}
	if got.Endpoint.BaseURL != "http://127.0.0.1:40100" {
		t.Errorf("endpoint = %q, want the loopback address with the port of the instance", got.Endpoint.BaseURL)
	}
	if got.Endpoint.Key.Reveal() != key {
		t.Error("the endpoint does not hold the key of the engine")
	}
	// The key does not show when something prints or writes the value.
	printed := fmt.Sprintf("%v %+v %#v %s", serving, got, got, got.Endpoint.Key)
	written, err := json.Marshal(serving)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(printed, key) || strings.Contains(string(written), key) {
		t.Error("a print of Serving shows the key")
	}
	if use := h.m.InUse(); len(use) != 1 || use[0].InstanceID != started.ID {
		t.Errorf("InUse = %+v, want the ready instance", use)
	}
}

// After ready, the watcher only waits for the process to end. It does not
// ask the engine again and it does not sleep.
func TestAfterReadyTheWatcherAsksNoMore(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady)

	asked, events := h.procs.questions(), h.events.count()
	h.elapse(time.Hour)
	if _, asleep := h.clock.state(); asleep != 0 {
		t.Errorf("%d goroutines sleep after ready, want none", asleep)
	}
	if got := h.procs.questions(); got != asked {
		t.Errorf("the watcher asked %d more times after ready", got-asked)
	}
	if got := h.events.count(); got != events {
		t.Errorf("%d more events after ready", got-events)
	}
	if got := h.get(started.ID).State; got != apitypes.InstanceReady {
		t.Errorf("state = %s, want ready", got)
	}
}

func TestReadyTimeout(t *testing.T) {
	h := newHarness(t)
	// The plan gives a load of 2 s the time of 14 s, and the slow engine
	// takes 20 s.
	started := h.start(map[string]any{"fail": "slow"})
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureReadyTimeout, engine.ExitUnknown)
	if !strings.Contains(failure.Message, "14s") {
		t.Errorf("message = %q, want it to name the 14 s of the plan", failure.Message)
	}
	if want := testStart().Add(14 * time.Second); !failed.StoppedAt.Equal(want) {
		t.Errorf("the instance ended at %s, want %s: the timeout of the plan, no sooner and no later", failed.StoppedAt, want)
	}
	if failed.ReadyAt != nil || failed.LoadSeconds != nil {
		t.Errorf("an instance that was never ready has a ready time: %+v", failed)
	}

	// The pause between two questions starts at 0.2 s, doubles up to 2 s,
	// and never passes the timeout.
	ms := time.Millisecond
	wantSleeps := []time.Duration{200 * ms, 400 * ms, 800 * ms, 1600 * ms, 2000 * ms, 2000 * ms, 2000 * ms, 2000 * ms, 2000 * ms, 1000 * ms}
	if got := h.clock.sleeps(); !slices.Equal(got, wantSleeps) {
		t.Errorf("the watcher slept %v, want %v", got, wantSleeps)
	}

	// The watcher stopped the tree, by the saved identity and with the stop
	// rule of the plan.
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
		t.Error("the engine process still runs after the timeout")
	}
	if want := []string{"level=INFO msg=listening addr=127.0.0.1:40100 model=mirepoix-9b", stoppedLine}; !slices.Equal(failure.LogTail, want) {
		t.Errorf("log tail = %q, want %q", failure.LogTail, want)
	}

	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceFailed)
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the end, want nothing", names)
	}
	if len(h.m.InUse()) != 0 || len(h.m.Serving()) != 0 {
		t.Error("an instance that failed is in use or served")
	}
}

// A manager that gives up before the engine's own timeout ends a healthy
// load. So the limit is the timeout of the plan, however long it is.
func TestALongLoadGetsTheTimeOfItsPlan(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"load-time": 30})
	if started.ReadyTimeoutSeconds != 70 {
		t.Fatalf("ready timeout = %v s, want the 70 s of the plan", started.ReadyTimeoutSeconds)
	}
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	if ready.LoadSeconds == nil || *ready.LoadSeconds != 31 {
		t.Errorf("load seconds = %v, want 31: the first question after the 30 s of the load", ready.LoadSeconds)
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped an engine that loaded within the time of its plan")
	}
}

func TestTheProcessEndsBeforeTheEngineAnswers(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	if want := "The engine process ended before the model was ready, with the exit code 78."; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	if !slices.Equal(failure.LogTail, []string{refusedLine}) {
		t.Errorf("log tail = %q, want the line of the refusal", failure.LogTail)
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process that had ended by itself")
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceFailed)
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the end, want nothing", names)
	}
}

func TestTheProcessEndsWhileTheModelLoads(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceLoading)
	h.procs.exit(h.procs.last().id, 134, crashLine)
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if want := "The engine process ended before the model was ready, with the exit code 134."; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	if n := len(failure.LogTail); n == 0 || failure.LogTail[n-1] != crashLine {
		t.Errorf("log tail = %q, want the line of the crash last", failure.LogTail)
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process that had ended by itself")
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceFailed)
}

func TestACrashAfterReady(t *testing.T) {
	h := newHarness(t)
	// The engine is ready after 2 s and crashes 5 s later.
	started := h.start(map[string]any{"fail": "crash", "crash-after": 5})
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	h.elapse(4 * time.Second)
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if want := "The engine process ended while it served the model, with the exit code 134."; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	if n := len(failure.LogTail); n == 0 || failure.LogTail[n-1] != crashLine {
		t.Errorf("log tail = %q, want the line of the crash last", failure.LogTail)
	}
	if want := testStart().Add(7 * time.Second); !failed.StoppedAt.Equal(want) {
		t.Errorf("the instance ended at %s, want %s", failed.StoppedAt, want)
	}
	// The instance keeps the times of its load.
	if failed.ReadyAt == nil || !failed.ReadyAt.Equal(*ready.ReadyAt) || failed.LoadSeconds == nil {
		t.Errorf("the failed instance lost the time of its load: %+v", failed)
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process that had ended by itself")
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady, apitypes.InstanceFailed)
	if len(h.m.Serving()) != 0 || len(h.m.InUse()) != 0 {
		t.Error("an instance that crashed is served or in use")
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the end, want nothing", names)
	}
}

func TestAFailedLoad(t *testing.T) {
	h := newHarness(t)
	// The engine reports the failure after half of its load time of 2 s,
	// and its process ends with the code 1 when the load time is over.
	started := h.start(map[string]any{"fail": "load"})
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	// The process ended by itself, so its own exit says why.
	failure := wantFailure(t, failed, apitypes.FailureLoadFailed, engine.ExitOutOfMemory)
	if want := "The engine reported that the load failed: out of memory: the pretend model does not fit"; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	wantTail := []string{"level=INFO msg=listening addr=127.0.0.1:40100 model=mirepoix-9b", loadFailureLine}
	if !slices.Equal(failure.LogTail, wantTail) {
		t.Errorf("log tail = %q, want %q", failure.LogTail, wantTail)
	}
	if failed.Detail != "out of memory: the pretend model does not fit" {
		t.Errorf("detail = %q, want the reason of the engine", failed.Detail)
	}
	if failed.Progress != nil {
		t.Errorf("progress = %v, want none for a load that failed", *failed.Progress)
	}
	if want := testStart().Add(2 * time.Second); !failed.StoppedAt.Equal(want) {
		t.Errorf("the instance ended at %s, want %s: the end of the process", failed.StoppedAt, want)
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process that had ended by itself")
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceFailed)
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the end, want nothing", names)
	}
}

// An engine can report a failed load and go on running. The watcher gives
// it a moment to end by itself, and then stops it.
func TestAFailedLoadOfAnEngineThatStays(t *testing.T) {
	h := newHarness(t)
	// The failure shows after 10 s, and the process would end after 20 s.
	started := h.start(map[string]any{"fail": "load", "load-time": 20})
	failed := h.ended(started.ID)

	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	// Spork ended the process, so its exit code says nothing.
	wantFailure(t, failed, apitypes.FailureLoadFailed, engine.ExitUnknown)
	// The first question after 10 s is at 11 s, and the wait is 3 s.
	if want := testStart().Add(14 * time.Second); !failed.StoppedAt.Equal(want) {
		t.Errorf("the instance ended at %s, want %s", failed.StoppedAt, want)
	}
	stops := h.procs.stops()
	if len(stops) != 1 || stops[0].opts.Grace != 5*time.Second || !stops[0].opts.FromStart {
		t.Errorf("stops = %+v, want one stop with the grace time of the plan", stops)
	}
	if h.procs.running() != 0 {
		t.Error("the engine process still runs")
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceFailed)
}

// An engine that does not answer for a moment reads as "starting". That
// answer changes nothing in an instance that loads.
func TestTheStateOnlyMovesForward(t *testing.T) {
	script := &scriptedEngine{ready: answers(
		loading(0.3),
		engine.Readiness{State: engine.StateStarting},
		loading(0.5),
		engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 4096},
	)}
	h := newHarness(t, scripted(t, script))
	started := h.start(nil)
	ready := h.untilState(started.ID, apitypes.InstanceReady)

	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady)
	if got, want := progressOf(h.events.all(started.ID)), []string{"-", "0.30", "0.50", "1.00"}; !slices.Equal(got, want) {
		t.Errorf("the events carry the progress %v, want %v", got, want)
	}
	// The engine says which context length it really uses.
	if ready.ContextLength != 4096 {
		t.Errorf("context length = %d, want the 4096 that the engine reports", ready.ContextLength)
	}
}

func TestTheProgressIsBetween0And1OrNotKnown(t *testing.T) {
	script := &scriptedEngine{ready: answers(
		loading(-0.5),
		loading(1.7),
		engine.Readiness{State: engine.StateLoading},
		loading(0.25),
		loading(math.NaN()),
		loading(0.4),
	)}
	h := newHarness(t, scripted(t, script))
	id := h.start(nil).ID
	for _, want := range []float64{0, 1, -1, 0.25, -1, 0.4} {
		h.untilProgress(id, want)
	}
	if got := h.get(id).State; got != apitypes.InstanceLoading {
		t.Errorf("state = %s, want loading", got)
	}
}

func TestTheDetailOfTheEngineIsRecorded(t *testing.T) {
	script := &scriptedEngine{ready: answers(
		engine.Readiness{State: engine.StateLoading, Detail: "reading the pretend weights"},
		engine.Readiness{State: engine.StateLoading, Detail: "warming the pretend cache"},
		engine.Readiness{State: engine.StateLoading},
	)}
	h := newHarness(t, scripted(t, script))
	id := h.start(nil).ID
	for _, want := range []string{"reading the pretend weights", "warming the pretend cache", ""} {
		h.until("the detail "+want, func() bool {
			got := h.get(id)
			return got.Detail == want && got.State == apitypes.InstanceLoading
		})
	}
}

// An engine may print its own settings. Whatever it says passes the mask
// before it enters a snapshot or the log of Spork.
func TestTheKeyIsMaskedInWhatTheEngineSays(t *testing.T) {
	script := &scriptedEngine{ready: func(n int, ep engine.Endpoint) (engine.Readiness, error) {
		switch n {
		case 0:
			return engine.Readiness{}, fmt.Errorf("the pretend engine printed its key %s", ep.Key.Reveal())
		default:
			return engine.Readiness{State: engine.StateLoading, Detail: "settings: key=" + ep.Key.Reveal()}, nil
		}
	}}
	h := newHarness(t, scripted(t, script))
	id := h.start(nil).ID
	key := h.keyOf(id)

	// An answer that the adapter cannot read changes nothing, and the next
	// answer counts.
	want := "settings: key=" + engine.Mask
	h.until("the detail", func() bool { return h.get(id).Detail == want })
	if got := h.get(id).State; got != apitypes.InstanceLoading {
		t.Errorf("state = %s, want loading", got)
	}
	h.wantStates(id, apitypes.InstanceStarting, apitypes.InstanceLoading)

	logged := h.logs.String()
	if !strings.Contains(logged, "the pretend engine printed its key "+engine.Mask) {
		t.Errorf("the log does not hold the masked error of the adapter:\n%s", logged)
	}
	for what, text := range map[string]string{"the log": logged, "the events": h.events.text(t), "the state file": h.stateText()} {
		if strings.Contains(text, key) {
			t.Errorf("%s holds the key", what)
		}
	}
}

// A change of the state goes out at once. A change of the progress alone
// waits until the last event is a quarter of a second old, and then goes
// out with the next answer.
func TestProgressEventsAreHeldBack(t *testing.T) {
	script := &scriptedEngine{ready: answers(
		loading(0.10), // at 0 s: a change of the state
		loading(0.20), // at 0.2 s: too soon after the last event
		loading(0.20), // at 0.6 s: the change that was held back goes out
		loading(0.20), // at 1.4 s: nothing changed
		loading(0.50), // at 3 s
		engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0)}, // at 5 s
	)}
	h := newHarness(t, scripted(t, script))
	id := h.start(nil).ID
	h.untilState(id, apitypes.InstanceReady)
	h.wantStates(id, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady)

	if got, want := progressOf(h.events.all(id)), []string{"-", "0.10", "0.20", "0.50", "1.00"}; !slices.Equal(got, want) {
		t.Errorf("the events carry the progress %v, want %v", got, want)
	}
}

// An engine that is asked twenty times a second gives four events a second.
func TestFourProgressEventsASecondAtMost(t *testing.T) {
	h := newHarness(t)
	// An instance with no watcher: the test is the one that records the
	// answers.
	in := &instance{
		id:        "i-handmade",
		started:   h.clock.Now(),
		snap:      apitypes.Instance{ID: "i-handmade", State: apitypes.InstanceLoading, StartedAt: h.clock.Now()},
		lastEvent: h.clock.Now(),
	}
	h.m.mu.Lock()
	h.m.list = []*instance{in}
	h.m.mu.Unlock()
	defer func() {
		h.m.mu.Lock()
		h.m.list = nil
		h.m.mu.Unlock()
	}()

	for i := 1; i <= 40; i++ {
		h.clock.moveTo(h.clock.Now().Add(50*time.Millisecond), false)
		h.m.record(in, loading(float64(i)/100))
	}
	// Two seconds give eight events, and each carries the newest value of
	// its moment.
	want := []string{"0.05", "0.10", "0.15", "0.20", "0.25", "0.30", "0.35", "0.40"}
	if got := progressOf(h.events.all("i-handmade")); !slices.Equal(got, want) {
		t.Errorf("the events carry the progress %v, want %v", got, want)
	}
}

func TestAFailureKeepsTheLast40LinesOfTheLog(t *testing.T) {
	h := newHarness(t)
	h.procs.set(func(p *fakeProcs) {
		p.chatter = func(string) []string {
			var lines []string
			for i := 1; i <= 60; i++ {
				lines = append(lines, fmt.Sprintf("level=INFO msg=line n=%d", i))
			}
			return lines
		}
	})
	started := h.start(nil)
	h.procs.exit(h.procs.last().id, 3, "level=ERROR msg=\"the pretend engine gave up\"")
	failed := h.ended(started.ID)

	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitUnknown)
	if len(failure.LogTail) != failureLogLines {
		t.Fatalf("the failure keeps %d log lines, want %d", len(failure.LogTail), failureLogLines)
	}
	// 62 lines were written: the 60, the line "listening" and the last one.
	if failure.LogTail[0] != "level=INFO msg=line n=23" || failure.LogTail[39] != "level=ERROR msg=\"the pretend engine gave up\"" {
		t.Errorf("log tail goes from %q to %q, want the last 40 lines", failure.LogTail[0], failure.LogTail[39])
	}
}

func TestTheKeyIsMaskedInEveryLogLine(t *testing.T) {
	h := newHarness(t)
	h.procs.set(func(p *fakeProcs) {
		p.chatter = func(key string) []string {
			return []string{
				"level=INFO msg=settings api-key=" + key + " port=40100",
				"level=INFO msg=\"twice: " + key + " and " + key + "\"",
			}
		}
	})
	started := h.start(nil)
	key := h.keyOf(started.ID)
	wantLines := []string{
		"level=INFO msg=settings api-key=" + engine.Mask + " port=40100",
		"level=INFO msg=\"twice: " + engine.Mask + " and " + engine.Mask + "\"",
		"level=INFO msg=listening addr=127.0.0.1:40100 model=mirepoix-9b",
	}

	// The log of an instance that runs.
	lines, err := h.m.LogTail(started.ID, 10)
	if err != nil {
		t.Fatalf("LogTail: %v", err)
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("LogTail = %q, want %q", lines, wantLines)
	}

	// The log tail of a failure.
	h.procs.exit(h.procs.last().id, 3, "level=ERROR msg=\"cannot go on with "+key+"\"")
	failed := h.ended(started.ID)
	wantLines = append(wantLines, "level=ERROR msg=\"cannot go on with "+engine.Mask+"\"")
	if failed.Failure == nil || !slices.Equal(failed.Failure.LogTail, wantLines) {
		t.Errorf("the failure = %+v, want the log tail %q", failed.Failure, wantLines)
	}

	// The engine did write its key: the test is a real one.
	raw, err := os.ReadFile(h.procs.last().spec.LogFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), key) != 4 {
		t.Fatalf("the log of the engine holds the key %d times, want 4", strings.Count(string(raw), key))
	}
	// It is in nothing that the fleet gives away.
	list, err := json.Marshal(h.m.List())
	if err != nil {
		t.Fatal(err)
	}
	after, err := h.m.LogTail(started.ID, 100)
	if err != nil {
		t.Fatalf("LogTail after the end: %v", err)
	}
	outputs := map[string]string{
		"the list":       string(list),
		"the events":     h.events.text(t),
		"the state file": h.stateText(),
		"the log tail":   strings.Join(after, "\n"),
		"the log":        h.logs.String(),
	}
	for what, text := range outputs {
		if strings.Contains(text, key) {
			t.Errorf("%s holds the key", what)
		}
	}
	if !strings.Contains(h.stateText(), engine.Mask) || !strings.Contains(h.events.text(t), engine.Mask) {
		t.Error("the state file or the events do not hold the masked log lines")
	}
}

// When the system cannot wait for a process, the fleet looks at it now and
// then, and still sees its end.
func TestAProcessThatTheSystemCannotWaitFor(t *testing.T) {
	h := newHarness(t)
	h.procs.set(func(p *fakeProcs) { p.waitErr = errors.New("the pretend system has no handle left") })
	// The goroutine that looks at the process sleeps on the clock too.
	h.sleepers = 2
	started := h.start(map[string]any{"load-time": 60})
	h.untilState(started.ID, apitypes.InstanceLoading)

	h.procs.exit(h.procs.last().id, 9)
	failed := h.ended(started.ID)
	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitUnknown)
	if want := "The engine process ended before the model was ready. Its exit code is not known."; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	if got := strings.Count(h.logs.String(), "the fleet cannot wait for an engine process"); got != 1 {
		t.Errorf("the log holds the warning %d times, want once", got)
	}
}

// A stop that is asked for wins over a failed load: the engine reported the
// failure, the watcher waits for its own exit, and the user stops it.
func TestAStopDuringTheWaitAfterAFailedLoad(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "load", "load-time": 20})
	h.until("the wait after the failed load", func() bool {
		sleeps := h.clock.sleeps()
		return len(sleeps) > 0 && sleeps[len(sleeps)-1] == failedLoadWait
	})
	snap, err := h.m.RequestStop(started.ID)
	if err != nil || snap.State != apitypes.InstanceStopping {
		t.Fatalf("RequestStop = %s, %v; want stopping", snap.State, err)
	}
	got := h.ended(started.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading,
		apitypes.InstanceStopping, apitypes.InstanceStopped)
}

// A stop that is asked for wins over the readiness timeout: the watcher
// stops the engine for the timeout, and the user asks for the stop while
// that stop runs.
func TestAStopDuringTheStopOfTheTimeout(t *testing.T) {
	h := newHarness(t)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	started := h.start(map[string]any{"fail": "slow"})
	h.until("the stop of the timeout", func() bool { return len(h.procs.stops()) == 1 })

	snap, err := h.m.RequestStop(started.ID)
	if err != nil || snap.State != apitypes.InstanceStopping {
		t.Fatalf("RequestStop = %s, %v; want stopping", snap.State, err)
	}
	close(gate)
	got := h.ended(started.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading,
		apitypes.InstanceStopping, apitypes.InstanceStopped)
}

// Two changes whose commits overlap: the first goroutine publishes while
// the second one saves. Each event leaves after the save of its change,
// and the events keep the order of the changes.
func TestOverlappingCommitsKeepTheOrderOfSavesAndEvents(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	h.wantStates(started.ID, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady)

	type seen struct{ event, saved string }
	var (
		mu   sync.Mutex
		got  []seen
		hold = make(chan struct{})
		held = make(chan struct{}, 1)
	)
	h.events.onEvent = func(event apitypes.Instance) {
		// The publisher runs in the goroutine of a change, where the test
		// cannot stop: an error goes into the result.
		saved := "no state file"
		var state stateFile
		if err := store.ReadJSON(h.statePath(), &state); err == nil && len(state.Instances) == 1 {
			saved = state.Instances[0].Instance.Detail
		}
		mu.Lock()
		got = append(got, seen{event: event.Detail, saved: saved})
		first := len(got) == 1
		mu.Unlock()
		if first {
			held <- struct{}{}
			<-hold
		}
	}
	h.m.mu.Lock()
	in := h.m.findLocked(started.ID)
	h.m.mu.Unlock()
	change := func(detail string) {
		h.m.mu.Lock()
		in.snap.Detail = detail
		h.m.queueLocked(in, h.clock.Now(), true)
		h.m.mu.Unlock()
		h.m.commit()
	}

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		change("first")
	}()
	<-held
	// The first goroutine publishes now, and the second change saves and
	// leaves its event to it.
	change("second")
	close(hold)
	<-firstDone

	mu.Lock()
	defer mu.Unlock()
	want := []seen{{"first", "first"}, {"second", "second"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the events and the state file at the time of each = %v, want %v", got, want)
	}
}

// The tail of a log starts at the start of a line. A piece of a long line
// that the read window or a cut starts in the middle is dropped, so the
// edge of the window never cuts a key.
func TestTheTailOfALogStartsAtTheStartOfALine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	long := strings.Repeat("x", 150<<10)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		text string
		n    int
		want []string
	}{
		{"a short log", "a\nb\n", 5, []string{"a", "b"}},
		{"the last lines", "a\nb\nc\nd\n", 2, []string{"c", "d"}},
		{"pieces of a long line", "a\n" + long + "\nb\nc\n", 3, []string{"b", "c"}},
		{"pieces of a long line at the end", "a\nb\n" + long + "\n", 2, []string{}},
		{"a long line that starts the file", long + "\nb\n", 10, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			write(tt.text)
			got, err := readTail(path, tt.n)
			if err != nil {
				t.Fatalf("readTail: %v", err)
			}
			if tt.want == nil {
				// The file is shorter than the window, so the long line
				// starts at the start of the file and comes whole, in pieces.
				if len(got) != 4 || got[0] != long[:logPieceBytes] || got[3] != "b" {
					t.Errorf("got %d lines, want the three pieces of the long line and b", len(got))
				}
				return
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("readTail = %q, want %q", got, tt.want)
			}
		})
	}
}

// A failed start has a detail: the last error line of the engine log, with
// the key masked, or a general sentence when the log holds none.
func TestAFailedStartHasADetail(t *testing.T) {
	t.Run("no error line", func(t *testing.T) {
		h := newHarness(t)
		failed := h.ended(h.start(map[string]any{"fail": "refuse"}).ID)
		if failed.State != apitypes.InstanceFailed || failed.Detail != noReasonDetail {
			t.Errorf("state %s, detail %q, want failed with %q", failed.State, failed.Detail, noReasonDetail)
		}
	})
	t.Run("an error line", func(t *testing.T) {
		h := newHarness(t)
		started := h.start(nil)
		h.untilState(started.ID, apitypes.InstanceLoading)
		key := h.keyOf(started.ID)
		h.procs.exit(h.procs.last().id, 1,
			"Traceback (most recent call last):",
			"ValueError: the pretend model has no head "+key,
			"level=INFO msg=bye")
		failed := h.ended(started.ID)
		want := "ValueError: the pretend model has no head " + engine.Mask
		if failed.State != apitypes.InstanceFailed || failed.Detail != want {
			t.Errorf("state %s, detail %q, want failed with %q", failed.State, failed.Detail, want)
		}
	})
}

func TestFailureCarriesAdvice(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	failed := h.ended(started.ID)

	wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	advice := failed.Failure.Advice
	if advice == nil {
		t.Fatal("the failure has no advice, want the advice of a refused setting")
	}
	if advice.Code != "setting_refused" || !advice.Certain {
		t.Errorf("advice = %+v, want a certain setting_refused", advice)
	}
	if advice.Action != apitypes.AdviceActionLaunchSettings || advice.FieldNote != "FN-37" {
		t.Errorf("advice = %+v, want the action launch_settings and the note FN-37", advice)
	}
	if advice.HarmlessLines == nil {
		t.Error("harmless_lines is nil, want an empty list")
	}
}

func TestTimeoutCarriesAdvice(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "slow"})
	failed := h.ended(started.ID)

	wantFailure(t, failed, apitypes.FailureReadyTimeout, engine.ExitUnknown)
	advice := failed.Failure.Advice
	if advice == nil {
		t.Fatal("the timeout has no advice")
	}
	if advice.Code != "ready_timeout" || advice.Action != apitypes.AdviceActionLoadAgain || advice.FieldNote != "FN-65" {
		t.Errorf("advice = %+v, want ready_timeout with the action load_again and the note FN-65", advice)
	}
}

func TestStoppedHasNoAdvice(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{})
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stopped := h.ended(started.ID)
	if stopped.State != apitypes.InstanceStopped || stopped.Failure != nil {
		t.Errorf("state = %s, failure = %+v; want a stopped instance with no failure", stopped.State, stopped.Failure)
	}
}

// A stop that Spork could not confirm is a failure with the code stop_failed.
// It gets no advice.
func TestAStopThatFailsHasNoAdvice(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	cause := errors.New("the pretend system cannot say whether the process runs")
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
		t.Fatalf("Stop = %v, want the cause", err)
	}
	got := h.get(started.ID)
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	if failure.Advice != nil {
		t.Errorf("advice = %+v, want none for a stop that failed", failure.Advice)
	}
}

// The switch comes with the answer that says ready. An answer that says
// loading does not set it, and the ready event carries it.
func TestAReadyInstanceCarriesTheThinkingSwitch(t *testing.T) {
	script := &scriptedEngine{ready: answers(
		engine.Readiness{State: engine.StateLoading, ThinkingOff: true},
		engine.Readiness{State: engine.StateReady, ContextLength: 4096, ThinkingOff: true},
	)}
	h := newHarness(t, scripted(t, script))
	started := h.start(nil)
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	if !ready.ThinkingSwitch {
		t.Error("the ready instance has no switch")
	}
	loadingSeen := false
	for _, snap := range h.events.all(started.ID) {
		if snap.State == apitypes.InstanceLoading {
			loadingSeen = true
			if snap.ThinkingSwitch {
				t.Error("a loading instance carries the switch")
			}
		}
	}
	if !loadingSeen {
		t.Error("no event of the loading state, so the test does not show the guard")
	}
	h.until("the ready event carries the switch", func() bool {
		events := h.events.all(started.ID)
		return len(events) > 0 && events[len(events)-1].State == apitypes.InstanceReady && events[len(events)-1].ThinkingSwitch
	})
}
