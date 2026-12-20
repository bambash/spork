package fleet

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// firstEngine is the identity of the first process of a fake process table.
var firstEngine = proc.Identity{PID: 40001, Created: 7001}

// readyThenClosed starts the demo model, lets it get ready, and closes the
// fleet, as a daemon that stops does. It returns the ready instance and its
// key.
func readyThenClosed(h *harness) (apitypes.Instance, string) {
	h.t.Helper()
	started := h.start(nil)
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	key := h.keyOf(started.ID)
	h.close()
	return ready, key
}

// Acceptance: a daemon restart re-attaches a running fake engine. No guard
// exists yet, so there is no guard to re-attach.
func TestARestartTakesOverTheReadyEngine(t *testing.T) {
	first := newHarness(t)
	ready, key := readyThenClosed(first)
	if first.procs.running() != 1 || len(first.procs.stops()) != 0 {
		t.Fatalf("Close stopped the ready engine: %d run, %d stops", first.procs.running(), len(first.procs.stops()))
	}

	second := first.restart()
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceReady || got.PID != ready.PID || got.Port != ready.Port || got.Failure != nil || got.StopReason != "" {
		t.Fatalf("the instance after the restart = %+v, want it ready as it was: %+v", got, ready)
	}
	if got.ReadyAt == nil || !got.ReadyAt.Equal(*ready.ReadyAt) || got.LoadSeconds == nil || *got.LoadSeconds != *ready.LoadSeconds {
		t.Errorf("the times of the load changed: %+v, want those of %+v", got, ready)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if second.procs.running() != 1 {
		t.Error("the engine does not run after the restart")
	}
	serving := second.m.Serving()
	if len(serving) != 1 || serving[0].InstanceID != ready.ID || serving[0].Endpoint.Key.Reveal() != key {
		t.Errorf("Serving = %d entries, want the instance with its key", len(serving))
	}
	if use := second.m.InUse(); len(use) != 1 || use[0].Root != filepath.Dir(second.self) {
		t.Errorf("InUse = %+v, want the instance with the folder of its engine copy", use)
	}
	if lines, err := second.m.LogTail(ready.ID, 10); err != nil || len(lines) == 0 {
		t.Errorf("LogTail = %q, %v; want the lines of the engine log", lines, err)
	}

	// A taken-over instance is like any ready one.
	second.m.Touch(ready.ID)
	if used := second.get(ready.ID).LastUsedAt; used == nil || !used.Equal(second.clock.Now()) {
		t.Errorf("last used = %v, want the time of the Touch", used)
	}
	_, err := second.m.Start(t.Context(), StartRequest{Model: demoModel})
	wantCode(t, err, apitypes.CodeBusy)
	for what, text := range map[string]string{
		"the state file": second.stateText(),
		"the log":        first.logs.String() + second.logs.String(),
		"the events":     second.events.text(t),
	} {
		if strings.Contains(text, key) {
			t.Errorf("%s holds the key", what)
		}
	}

	if err := second.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stops := second.procs.stops()
	wantOpts := proc.StopOptions{Grace: 5 * time.Second, Helper: []string{second.self, stopHelperCommand}, FromStart: true}
	if len(stops) != 1 || stops[0].id != firstEngine || !reflect.DeepEqual(stops[0].opts, wantOpts) {
		t.Errorf("stops = %+v, want one stop of the saved identity with %+v", stops, wantOpts)
	}
	if got := second.ended(ready.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance after the stop = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	if names := second.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
}

// Idle unload works for an engine that the fleet took over, and counts from
// the take-over: a model that was idle while no daemon ran is not unloaded
// the moment the daemon is back.
func TestATakenOverEngineIsUnloadedWhenIdle(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	// No daemon runs for an hour.
	first.elapse(time.Hour)

	second := first.restart()
	back := second.clock.Now()
	second.setPolicy(10)
	got := second.untilState(ready.ID, apitypes.InstanceStopped)
	if got.StopReason != apitypes.StopReasonIdle || got.Failure != nil {
		t.Errorf("the instance = %+v, want it stopped for idleness with no failure", got)
	}
	if want := back.Add(10 * time.Minute); got.StoppedAt == nil || !got.StoppedAt.Equal(want) {
		t.Errorf("stopped at %v, want %v: ten minutes after the take-over", got.StoppedAt, want)
	}
	if second.procs.running() != 0 {
		t.Error("the engine still runs after the idle unload")
	}
}

// Acceptance: a reused process ID is not re-attached. The process that has
// the ID now runs the same program, and it is not asked and not stopped.
func TestARestartDoesNotTakeOverAReusedProcessID(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	// The engine ends while no daemon runs, and the system gives its process
	// ID to a new process.
	first.procs.exit(firstEngine, 0)
	other := proc.Identity{PID: firstEngine.PID, Created: 9999}
	first.procs.adopt(other)
	first.procs.rename(other, filepath.Base(first.self))
	asked := first.procs.questions()

	second := first.restart()
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if !second.procs.Alive(other) {
		t.Error("the fleet ended the process that has the ID now")
	}
	if n := second.procs.questions(); n != asked {
		t.Errorf("the fleet asked the port %d times, want no question", n-asked)
	}
	if len(second.m.Serving()) != 0 {
		t.Error("the fleet serves an engine that has ended")
	}
	if names := second.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
}

// A process whose program the fleet cannot prove is left alone, and the
// fleet asks nothing of its port.
func TestARestartLeavesAloneAProcessItCannotProve(t *testing.T) {
	cases := map[string]func(p *fakeProcs){
		"another program": func(p *fakeProcs) { p.rename(firstEngine, "another-program.exe") },
		"an unreadable process table": func(p *fakeProcs) {
			p.set(func(p *fakeProcs) { p.listErr = errors.New("the pretend system cannot list its processes") })
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t)
			ready, _ := readyThenClosed(first)
			change(first.procs)
			asked := first.procs.questions()

			second := first.restart()
			failure := wantFailure(t, second.get(ready.ID), apitypes.FailureEndedWhileAway, engine.ExitUnknown)
			if !strings.Contains(failure.Message, "left") {
				t.Errorf("message = %q, want it to say that Spork left the process alone", failure.Message)
			}
			if n := len(second.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if !second.procs.Alive(firstEngine) {
				t.Error("the fleet ended a process that it could not prove")
			}
			if n := second.procs.questions(); n != asked {
				t.Errorf("the fleet asked the port %d times, want no question", n-asked)
			}
			if len(second.m.Serving()) != 0 {
				t.Error("the fleet serves a process that it could not prove")
			}
		})
	}
}

// An engine whose identity is proven and that the fleet cannot take over is
// stopped, as before take-over existed.
func TestARestartStopsAProvenEngineThatItCannotTakeOver(t *testing.T) {
	cases := map[string]func(h *harness, id string){
		"no key file": func(h *harness, id string) {
			if err := os.Remove(filepath.Join(h.layout.InstancesDir(), id, fleetKeyFileName)); err != nil {
				h.t.Fatal(err)
			}
		},
		"no answer": func(h *harness, _ string) { h.procs.set(func(p *fakeProcs) { p.deaf = true }) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t)
			ready, _ := readyThenClosed(first)
			change(first, ready.ID)

			second := first.restart()
			wantFailure(t, second.get(ready.ID), apitypes.FailureDaemonRestarted, engine.ExitUnknown)
			stops := second.procs.stops()
			if len(stops) != 1 || stops[0].id != firstEngine || !stops[0].opts.FromStart {
				t.Errorf("stops = %+v, want one stop of the saved identity as a root from Start", stops)
			}
			if second.procs.running() != 0 {
				t.Error("the engine still runs")
			}
			if len(second.m.Serving()) != 0 {
				t.Error("the fleet serves an engine that it stopped")
			}
			if names := second.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q, want nothing", names)
			}
		})
	}
}

// A record whose port is outside the engine port range is not taken over: no
// question goes to that port, and the engine of the record is stopped.
func TestARestartStopsARecordWhosePortIsOutsideTheRange(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	state := first.savedState()
	state.Instances[0].Instance.Port = testPortMax + 1
	writeState(t, first.layout, state.Instances...)
	asked := first.procs.questions()

	second := first.restart()
	wantFailure(t, second.get(ready.ID), apitypes.FailureDaemonRestarted, engine.ExitUnknown)
	stops := second.procs.stops()
	if len(stops) != 1 || stops[0].id != firstEngine || !stops[0].opts.FromStart {
		t.Errorf("stops = %+v, want one stop of the saved identity as a root from Start", stops)
	}
	if n := second.procs.questions(); n != asked {
		t.Errorf("the fleet asked the port %d times, want no question", n-asked)
	}
	if len(second.m.Serving()) != 0 {
		t.Error("the fleet serves an engine that it stopped")
	}
}

// The folder of a record must be the folder of its own instance. Any other
// folder, and an empty one, is refused before the key file is read.
func TestReadFleetKeyRefusesAFolderOutsideTheInstanceFolder(t *testing.T) {
	h := newHarness(t)
	instances := h.layout.InstancesDir()
	cases := map[string]struct{ id, dir string }{
		"the parent of the instances": {"i-aaaaaaaa", filepath.Join(instances, "..")},
		"the folder of the instances": {"i-aaaaaaaa", instances},
		"another instance's folder":   {"i-aaaaaaaa", filepath.Join(instances, "i-bbbbbbbb")},
		"an empty folder":             {"i-aaaaaaaa", ""},
		"an empty ID":                 {"", filepath.Join(instances, "i-aaaaaaaa")},
		"a parent ID":                 {"..", filepath.Join(instances, "..")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := h.m.readFleetKey(tc.id, tc.dir); err == nil {
				t.Errorf("readFleetKey(%q, %q) succeeded, want an error", tc.id, tc.dir)
			}
		})
	}
}

func TestSameProgram(t *testing.T) {
	cases := []struct {
		recorded, name string
		want           bool
	}{
		{"llama-server.exe", "llama-server.exe", true},
		{"llama-server.exe", "LLAMA-SERVER.EXE", true},
		{"a-long-engine-program", "a-long-engine-p", true},
		{"a-long-engine-program", "a-long-engine-q", false},
		{"engine.exe", "other.exe", false},
		{"", "engine.exe", false},
		{"engine.exe", "", false},
	}
	for _, tc := range cases {
		if got := sameProgram(tc.recorded, tc.name); got != tc.want {
			t.Errorf("sameProgram(%q, %q) = %v, want %v", tc.recorded, tc.name, got, tc.want)
		}
	}
}
