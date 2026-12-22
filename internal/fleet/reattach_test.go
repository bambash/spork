package fleet

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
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
	for name, boot := range map[string]string{"no boot ID": "", "the same boot ID": "boot-a"} {
		t.Run(name, func(t *testing.T) { checkReusedProcessIDIsLeftAlone(t, boot) })
	}
}

// checkReusedProcessIDIsLeftAlone runs the restart of TestARestartDoesNotTakeOverAReusedProcessID
// on a system whose runs have the boot ID boot, or on one with no boot ID.
func checkReusedProcessIDIsLeftAlone(t *testing.T, boot string) {
	first := newHarness(t, onBoot(boot))
	ready, _ := readyThenClosed(first)
	// The engine ends while no daemon runs, and the system gives its process
	// ID to a new process.
	first.procs.exit(firstEngine, 0)
	other := proc.Identity{PID: firstEngine.PID, Created: 9999}
	first.procs.adopt(other)
	first.procs.rename(other, filepath.Base(first.self))
	asked := first.procs.questions()

	second := first.restart(onBoot(boot))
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
	// The unreadable process table is not here: a take-over with it asks the
	// key question (TestATakeOverWithoutAProofNeedsAnAnswerForTheKey).
	cases := map[string]struct {
		boot   string
		now    string
		change func(p *fakeProcs)
	}{
		"another program":                    {boot: "", change: func(p *fakeProcs) { p.rename(firstEngine, "another-program.exe") }},
		"another program, and a boot ID now": {boot: "", now: "boot-a", change: func(p *fakeProcs) { p.rename(firstEngine, "another-program.exe") }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t, onBoot(tc.boot))
			ready, _ := readyThenClosed(first)
			tc.change(first.procs)
			asked := first.procs.questions()

			now := tc.now
			if now == "" {
				now = tc.boot
			}
			second := first.restart(onBoot(now))
			failure := wantFailure(t, second.get(ready.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
			for _, want := range []string{"left the process", "40001", "GPU memory"} {
				if !strings.Contains(failure.Message, want) {
					t.Errorf("message = %q, want it to say that Spork left the process running, with %q", failure.Message, want)
				}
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

// A launcher can replace itself with another program, as basalt does on Linux.
// The process ID and the creation stamp stay, and in the same run of the system
// they prove the process, so the fleet takes the engine over.
func TestARestartTakesOverAnEngineThatReplacedItsProgram(t *testing.T) {
	first := newHarness(t, onBoot("boot-a"))
	ready, _ := readyThenClosed(first)
	first.procs.rename(firstEngine, "python")

	second := first.restart(onBoot("boot-a"))
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceReady || got.PID != ready.PID || got.Port != ready.Port || got.Failure != nil {
		t.Fatalf("the instance after the restart = %+v, want it ready as it was: %+v\nthe log:\n%s", got, ready, second.logs.String())
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if serving := second.m.Serving(); len(serving) != 1 || serving[0].InstanceID != ready.ID {
		t.Errorf("Serving = %d entries, want the taken-over engine", len(serving))
	}
	if !strings.Contains(second.logs.String(), "replaced its program") {
		t.Errorf("the log does not say that the program was replaced:\n%s", second.logs.String())
	}
	if boot := second.savedState().Instances[0].Boot; boot != "boot-a" {
		t.Errorf("the saved boot ID = %q, want %q", boot, "boot-a")
	}

	third := second.restart(onBoot("boot-a"))
	if got := third.get(ready.ID); got.State != apitypes.InstanceReady || got.PID != ready.PID || got.Failure != nil {
		t.Errorf("the instance after the second restart = %+v, want it ready again", got)
	}
}

// A renamed process is left alone unless the saved boot ID and the boot ID of
// now are both known and equal. The fleet asks nothing of the port, and it
// stops nothing.
func TestAnotherProgramIsLeftAloneWithoutABootProof(t *testing.T) {
	cases := map[string]struct{ saved, now string }{
		"a boot ID only when saved": {"boot-a", ""},
		"a boot ID only now":        {"", "boot-a"},
		"no boot ID on either side": {"", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t, onBoot(tc.saved))
			ready, _ := readyThenClosed(first)
			first.procs.rename(firstEngine, "another-program.exe")
			asked := first.procs.questions()

			second := first.restart(onBoot(tc.now))
			failure := wantFailure(t, second.get(ready.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
			for _, want := range []string{"left the process", "GPU memory"} {
				if !strings.Contains(failure.Message, want) {
					t.Errorf("message = %q, want it to say that Spork left the process running, with %q", failure.Message, want)
				}
			}
			if !strings.Contains(second.logs.String(), "runs another program") {
				t.Errorf("the log does not say that the process runs another program:\n%s", second.logs.String())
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
		})
	}
}

// After a restart of the system, the process ID and the start time can repeat
// for another process. The boot ID then differs, and the fleet asks and stops
// nothing: the process that has the ID now is not the engine of the record.
func TestARestartOfTheSystemLeavesTheProcessAlone(t *testing.T) {
	const stopFailedTail = "End the process yourself if it still runs."
	cases := map[string]struct {
		state           apitypes.InstanceState
		program, name   string
		stopUnconfirmed bool
		// ownCode is the failure code of a failed instance whose stop was not
		// confirmed. Its own code stays, and no stop ran.
		ownCode string
	}{
		"ready with the same program name": {state: apitypes.InstanceReady, program: "fake-engine", name: "fake-engine"},
		"ready with another name":          {state: apitypes.InstanceReady, program: "fake-engine", name: "python"},
		"loading":                          {state: apitypes.InstanceLoading, program: "fake-engine", name: "fake-engine"},
		"stopping":                         {state: apitypes.InstanceStopping, program: "fake-engine", name: "fake-engine"},
		"a stop that was not confirmed":    {state: apitypes.InstanceStopped, program: "fake-engine", name: "fake-engine", stopUnconfirmed: true},
		"a failed engine whose stop was not confirmed": {
			state: apitypes.InstanceFailed, program: "fake-engine", name: "fake-engine",
			stopUnconfirmed: true, ownCode: "engine_failed",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			record := savedRecord(t, layout, "i-aaaaaaaa", tc.state, firstEngine.PID)
			record.Process = firstEngine
			record.Boot = "boot-a"
			record.Program = tc.program
			record.StopUnconfirmed = tc.stopUnconfirmed
			if tc.state == apitypes.InstanceStopped || tc.ownCode != "" {
				ended := testStart().Add(-time.Minute)
				record.Instance.StoppedAt = &ended
			}
			if tc.stopUnconfirmed {
				code, message := apitypes.FailureStopFailed, "the pretend stop failed. "+stopFailedTail
				if tc.ownCode != "" {
					code, message = tc.ownCode, "the pretend engine failed. "+stopFailedTail
				}
				record.Instance.Failure = &apitypes.InstanceFailure{
					Class: string(engine.ExitUnknown), Code: code,
					Message: message, LogTail: []string{},
				}
			}
			writeState(t, layout, record)

			h := newHarnessIn(t, layout, onBoot("boot-b"), func(d *Deps) {
				p := d.Procs.(*fakeProcs)
				p.adopt(firstEngine)
				p.rename(firstEngine, tc.name)
			})
			got := h.get(record.Instance.ID)
			wantCode, wantState := apitypes.FailureEndedWhileAway, apitypes.InstanceStopped
			if tc.ownCode != "" {
				wantCode, wantState = tc.ownCode, apitypes.InstanceFailed
			}
			failure := wantFailure(t, got, wantCode, engine.ExitUnknown)
			if tc.ownCode != "" && failure.Message != endedWithEarlierBoot {
				t.Errorf("message = %q, want %q: no stop ran after the restart of the system", failure.Message, endedWithEarlierBoot)
			}
			if got.State != wantState {
				t.Errorf("state = %s, want %s", got.State, wantState)
			}
			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if n := h.procs.questions(); n != 0 {
				t.Errorf("the fleet asked the port %d times, want no question", n)
			}
			if !h.procs.Alive(firstEngine) {
				t.Error("the fleet ended the process that has the ID now")
			}
			if names := h.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q, want nothing", names)
			}
			if use := h.m.InUse(); len(use) != 0 {
				t.Errorf("InUse = %+v, want none", use)
			}
			if h.savedState().Instances[0].StopUnconfirmed {
				t.Error("the state file says that a stop is not confirmed")
			}

			started := h.start(nil)
			h.untilState(started.ID, apitypes.InstanceReady)
		})
	}
}

// A system whose boot ID cannot be read keeps the rule of the program name:
// an engine with the same program is taken over, as before the boot ID.
func TestAFleetThatCannotReadTheBootIDStillChecksTheProgram(t *testing.T) {
	unreadable := func(d *Deps) {
		d.BootID = func() (string, error) { return "", errors.New("the pretend system has no boot ID") }
	}
	first := newHarness(t, unreadable)
	ready, _ := readyThenClosed(first)
	if !strings.Contains(first.logs.String(), "cannot read the boot ID") {
		t.Errorf("the log does not warn about the boot ID:\n%s", first.logs.String())
	}
	if boot := first.savedState().Instances[0].Boot; boot != "" {
		t.Errorf("the saved boot ID = %q, want none", boot)
	}

	second := first.restart(unreadable)
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceReady || got.PID != ready.PID || got.Failure != nil {
		t.Errorf("the instance after the restart = %+v, want it ready as it was", got)
	}
	if !strings.Contains(second.logs.String(), "cannot read the boot ID") {
		t.Errorf("the log of the new fleet does not warn about the boot ID:\n%s", second.logs.String())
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

// An engine that an earlier Spork loaded has no switch in its record. The
// answer of the question at the take-over sets it, and a false answer keeps
// a switch that was saved.
func TestAnEngineTakenOverGetsTheThinkingSwitch(t *testing.T) {
	readyWith := func(thinkingOff bool) *scriptedEngine {
		return &scriptedEngine{ready: answers(engine.Readiness{State: engine.StateReady, ContextLength: 4096, ThinkingOff: thinkingOff})}
	}
	tests := []struct {
		name  string
		saved bool // the switch of the record before the take-over
		now   bool // the answer of the question at the take-over
		want  bool
	}{
		{"the check says yes", false, true, true},
		{"the check says no and nothing was saved", false, false, false},
		{"the check says no and the saved switch stays", true, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			first := newHarness(t, scripted(t, readyWith(tc.saved)))
			ready, _ := readyThenClosed(first)
			if ready.ThinkingSwitch != tc.saved {
				t.Fatalf("the switch before the restart = %v, want %v", ready.ThinkingSwitch, tc.saved)
			}

			second := first.restart(scripted(t, readyWith(tc.now)))
			if got := second.get(ready.ID); got.State != apitypes.InstanceReady || got.ThinkingSwitch != tc.want {
				t.Errorf("after the take-over: state %s, switch %v; want ready with the switch %v", got.State, got.ThinkingSwitch, tc.want)
			}
		})
	}
}

// The flag that says whether the engine reports the prompt is saved with the
// instance, so a daemon restart keeps it.
func TestThePromptProgressFlagSurvivesARestart(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	if !ready.ReportsPromptProgress {
		t.Fatal("the instance does not report the prompt before the restart")
	}
	second := first.restart()
	if got := second.get(ready.ID); got.State != apitypes.InstanceReady || !got.ReportsPromptProgress {
		t.Errorf("after the restart: state %s, reports the prompt %v; want ready and true", got.State, got.ReportsPromptProgress)
	}
}

// runsAs makes the process id of the table of a new fleet, under the program
// name name.
func runsAs(id proc.Identity, name string) func(*Deps) {
	return func(d *Deps) {
		p := d.Procs.(*fakeProcs)
		p.adopt(id)
		p.rename(id, name)
	}
}

// leftLoading returns the record of an engine that was loading when an
// earlier daemon stopped. Without a saved boot ID, a daemon with a boot ID
// cannot prove it, so the fleet leaves it running.
func leftLoading(t *testing.T, layout config.Layout) savedInstance {
	t.Helper()
	record := savedRecord(t, layout, "i-aaaaaaaa", apitypes.InstanceLoading, firstEngine.PID)
	record.Process = firstEngine
	record.Program = "fake-engine"
	return record
}

// leftRecord returns the record of a process that an earlier daemon had left
// running: a stopped instance with the code left_running. boot is the boot ID
// that the record saved.
func leftRecord(t *testing.T, layout config.Layout, boot string) savedInstance {
	t.Helper()
	record := savedRecord(t, layout, "i-aaaaaaaa", apitypes.InstanceStopped, firstEngine.PID)
	record.Process = firstEngine
	record.Boot = boot
	ended := testStart().Add(-time.Minute)
	record.Instance.StoppedAt = &ended
	record.Instance.Failure = &apitypes.InstanceFailure{
		Class: string(engine.ExitUnknown), Code: apitypes.FailureLeftRunning,
		Message: "an earlier message", LogTail: []string{},
	}
	return record
}

// finishRecord gives a stopped or failed record its end. With unconfirmed, the
// record also holds a stop that the earlier daemon could not confirm.
func finishRecord(record *savedInstance, unconfirmed bool) {
	if s := record.Instance.State; s == apitypes.InstanceStopped || s == apitypes.InstanceFailed {
		ended := testStart().Add(-time.Minute)
		record.Instance.StoppedAt = &ended
	}
	if !unconfirmed {
		return
	}
	record.StopUnconfirmed = true
	code := apitypes.FailureStopFailed
	if record.Instance.State == apitypes.InstanceFailed {
		code = apitypes.FailureEngineExited
	}
	record.Instance.Failure = &apitypes.InstanceFailure{
		Class: string(engine.ExitUnknown), Code: code,
		Message: "the pretend stop failed. End the process yourself if it still runs.", LogTail: []string{"the last line of the engine"},
	}
}

// unprovenCases are the records that an earlier daemon left as running, and
// that the fleet takes over only with a proof. The programs and the ports of
// the records are those of a record that the fleet could take over.
var unprovenCases = []unprovenCase{
	{name: "starting", state: apitypes.InstanceStarting},
	{name: "loading", state: apitypes.InstanceLoading},
	{name: "stopping", state: apitypes.InstanceStopping},
	{name: "ready with no saved program", state: apitypes.InstanceReady},
	{name: "ready with no key file", state: apitypes.InstanceReady, program: true, dropKey: true},
	{name: "ready with a port outside the range", state: apitypes.InstanceReady, program: true, badPort: true},
	{name: "stopped with an unconfirmed stop", state: apitypes.InstanceStopped, program: true, unconfirmed: true},
	{name: "failed with an unconfirmed stop", state: apitypes.InstanceFailed, program: true, unconfirmed: true},
}

// unprovenCase is one record of unprovenCases.
type unprovenCase struct {
	name        string
	state       apitypes.InstanceState
	program     bool // the record names the program of the engine
	dropKey     bool // the key file is gone
	badPort     bool // the port is outside the range
	unconfirmed bool // the stop was not confirmed
}

// unprovenRecord returns the record of a case of unprovenCases.
func unprovenRecord(t *testing.T, layout config.Layout, tc unprovenCase, boot string) savedInstance {
	t.Helper()
	record := savedRecord(t, layout, "i-aaaaaaaa", tc.state, firstEngine.PID)
	record.Process = firstEngine
	record.Boot = boot
	if tc.program {
		record.Program = "fake-engine"
	}
	if tc.badPort {
		record.Instance.Port = testPortMax + 1
	}
	if tc.dropKey {
		if err := os.Remove(record.Files[0]); err != nil {
			t.Fatal(err)
		}
	}
	finishRecord(&record, tc.unconfirmed)
	return record
}

// Acceptance: a record that does not prove its process gets no signal. The
// process stays, the instance says so, and no stop of any kind runs.
func TestAnUnprovenRecordIsLeftRunning(t *testing.T) {
	boots := []struct {
		name  string
		saved string
		now   func(*Deps)
	}{
		{"no saved boot ID, now a boot ID", "", onBoot("boot-a")},
		{"a saved boot ID, now none", "boot-a", noBootID},
		{"no boot ID", "", noBootID},
	}
	for _, tc := range unprovenCases {
		for _, b := range boots {
			t.Run(tc.name+", "+b.name, func(t *testing.T) {
				layout := newLayout(t)
				record := unprovenRecord(t, layout, tc, b.saved)
				writeState(t, layout, record)
				h := newHarnessIn(t, layout, b.now, runsAs(firstEngine, "fake-engine"))

				id := record.Instance.ID
				wantFailure(t, h.get(id), apitypes.FailureLeftRunning, engine.ExitUnknown)
				if got := h.get(id); got.State != apitypes.InstanceStopped {
					t.Errorf("state = %s, want stopped", got.State)
				}
				if n := len(h.procs.stops()); n != 0 {
					t.Errorf("%d stops, want none", n)
				}
				if !h.procs.Alive(firstEngine) {
					t.Error("the fleet ended a process that it could not prove")
				}
				if h.savedState().Instances[0].StopUnconfirmed {
					t.Error("the state file says that a stop is not confirmed")
				}
				if use := h.m.InUse(); len(use) != 0 {
					t.Errorf("InUse = %+v, want none", use)
				}
				if n := h.events.count(); n != 0 {
					t.Errorf("%d events, want none for a record that the fleet did not change", n)
				}
				if _, err := h.m.RequestStop(id); err != nil {
					t.Errorf("RequestStop = %v, want no error", err)
				}
				if n := len(h.procs.stops()); n != 0 {
					t.Errorf("RequestStop made %d stops, want none", n)
				}
				started := h.start(nil)
				h.untilState(started.ID, apitypes.InstanceReady)
			})
		}
	}
}

// A failed record whose stop was not confirmed keeps its first code in the
// log, and its log lines and its time of end stay.
func TestAFailedRecordThatIsLeftKeepsItsFirstCodeInTheLog(t *testing.T) {
	layout := newLayout(t)
	record := unprovenRecord(t, layout, unprovenCases[7], "")
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"))

	got := h.get(record.Instance.ID)
	failure := wantFailure(t, got, apitypes.FailureLeftRunning, engine.ExitUnknown)
	if !strings.Contains(h.logs.String(), "earlier_code=engine_exited") {
		t.Errorf("the log does not keep the first code:\n%s", h.logs.String())
	}
	if !slices.Equal(failure.LogTail, []string{"the last line of the engine"}) {
		t.Errorf("the log tail = %q, want the one of the record", failure.LogTail)
	}
	if want := testStart().Add(-time.Minute); got.StoppedAt == nil || !got.StoppedAt.Equal(want) {
		t.Errorf("stopped at %v, want the time of the record %v", got.StoppedAt, want)
	}
}

// With a proof, a record is stopped as before: one stop of the saved identity
// as a root from Start, with the grace time of its stop rule.
func TestAProvenRecordIsStillStopped(t *testing.T) {
	boots := []struct {
		name  string
		saved string
		now   func(*Deps)
	}{
		{"equal boot IDs", "boot-a", onBoot("boot-a")},
		{"no boot ID needed", "", func(*Deps) {}},
	}
	for _, tc := range unprovenCases {
		for _, b := range boots {
			t.Run(tc.name+", "+b.name, func(t *testing.T) {
				layout := newLayout(t)
				record := unprovenRecord(t, layout, tc, b.saved)
				writeState(t, layout, record)
				h := newHarnessIn(t, layout, b.now, runsAs(firstEngine, "fake-engine"))

				stops := h.procs.stops()
				wantOpts := proc.StopOptions{Grace: 7 * time.Second, Helper: []string{h.self, stopHelperCommand}, FromStart: true}
				if len(stops) != 1 || stops[0].id != firstEngine || !reflect.DeepEqual(stops[0].opts, wantOpts) {
					t.Errorf("stops = %+v, want one stop of the saved identity with %+v", stops, wantOpts)
				}
				if h.procs.Alive(firstEngine) {
					t.Error("the engine still runs")
				}
				if tc.state == apitypes.InstanceStarting || tc.state == apitypes.InstanceLoading || tc.state == apitypes.InstanceStopping || tc.state == apitypes.InstanceReady {
					wantFailure(t, h.get(record.Instance.ID), apitypes.FailureDaemonRestarted, engine.ExitUnknown)
				}
			})
		}
	}
}

// A record whose processes have all ended, with no proof, ends as before: no
// stop, the code ended_while_away, and the note about the group only when the
// group of the engine cannot be checked.
func TestAnUnprovenRecordWhoseProcessEndedEndsAsBefore(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "without a group"
		if grouped {
			name = "with a group"
		}
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			record := savedRecord(t, layout, "i-aaaaaaaa", apitypes.InstanceReady, firstEngine.PID)
			record.Process = firstEngine
			record.Program = "fake-engine"
			if grouped {
				record.Process.Group = "pretend-group"
			}
			writeState(t, layout, record)
			var changes []func(*Deps)
			if grouped {
				changes = append(changes, withGroups(&groupProcs{}))
			}
			h := newHarnessIn(t, layout, append(changes, onBoot("boot-a"))...)

			got := wantFailure(t, h.get(record.Instance.ID), apitypes.FailureEndedWhileAway, engine.ExitUnknown)
			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if has := strings.Contains(got.Message, groupUncheckedNote); has != grouped {
				t.Errorf("message = %q, want the note about the group %v", got.Message, grouped)
			}
		})
	}
}

// A left process that ends drops out of the message. The message then names the
// processes that run, in the snapshot, in the state file and in one event. After
// the last end, the code is ended_while_away, with one more event and no stop.
func TestALeftProcessThatEndsClearsTheWarning(t *testing.T) {
	child := childID(31001)
	cases := []struct {
		name  string
		first bool // the first process ends before the child
	}{
		{"the child ends first", false},
		{"the first process ends first", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			record := leftLoading(t, layout)
			record.Tree = []proc.Identity{child}
			writeState(t, layout, record)
			h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"), adoptIDs(child))
			id := record.Instance.ID
			if got := h.get(id); got.Failure == nil || got.Failure.Code != apitypes.FailureLeftRunning {
				t.Fatalf("the instance = %+v, want the code left_running", got)
			}
			ended, kept := child, firstEngine
			if tc.first {
				ended, kept = firstEngine, child
			}

			// The message names the process that runs, and only that one.
			h.procs.exit(ended, 0)
			h.until("the message names only the process that runs", func() bool {
				msg := h.get(id).Failure.Message
				return strings.Contains(msg, pidText(kept)) && !strings.Contains(msg, pidText(ended))
			})
			if got := h.get(id); got.Failure.Code != apitypes.FailureLeftRunning {
				t.Errorf("after the first of two ends, the code = %s, want left_running", got.Failure.Code)
			}
			h.until("one event for the first end", func() bool { return h.events.count() == 1 })
			if saved := h.savedState().Instances[0].Instance.Failure.Message; saved != h.get(id).Failure.Message {
				t.Errorf("the state file says %q, want the message of the snapshot", saved)
			}

			h.procs.exit(kept, 0)
			h.until("the end of the left processes", func() bool { return h.get(id).Failure.Code == apitypes.FailureEndedWhileAway })
			if got := h.get(id); got.Failure.Message != leftEndedMessage {
				t.Errorf("message = %q, want %q", got.Failure.Message, leftEndedMessage)
			}
			if code := h.savedState().Instances[0].Instance.Failure.Code; code != apitypes.FailureEndedWhileAway {
				t.Errorf("the state file has the code %q, want %q", code, apitypes.FailureEndedWhileAway)
			}
			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			h.until("two events, one for each end", func() bool { return h.events.count() == 2 })
		})
	}
}

// pidText returns the process ID of id as text, as a message shows it.
func pidText(id proc.Identity) string { return strconv.Itoa(id.PID) }

// withChild adds a pretend child to the first process, before the fleet starts.
func withChild(parent, child proc.Identity) func(*Deps) {
	return func(d *Deps) { d.Procs.(*fakeProcs).addChild(parent, child) }
}

// A left process that the system cannot wait for is looked at every few
// seconds, and the warning goes when it has ended.
func TestALeftProcessThatCannotBeWaitedForIsLookedAt(t *testing.T) {
	layout := newLayout(t)
	record := leftLoading(t, layout)
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"), func(d *Deps) {
		d.Procs.(*fakeProcs).set(func(p *fakeProcs) { p.waitErr = errors.New("the pretend system cannot wait for a process") })
	})
	id := record.Instance.ID
	h.procs.exit(firstEngine, 0)
	h.elapse(maxPause)
	h.until("the end of the left process", func() bool { return h.get(id).Failure.Code == apitypes.FailureEndedWhileAway })
}

// A second daemon reads a left record again. A process that runs stays left,
// and a process that has ended, or a record of another boot, ends the warning.
// No case stops a process, also with a proof.
func TestALeftRecordIsReadAgain(t *testing.T) {
	cases := []struct {
		name      string
		savedBoot string
		now       string
		alive     bool
		want      string
	}{
		{"alive, no proof", "", "boot-a", true, apitypes.FailureLeftRunning},
		{"gone, no proof", "", "boot-a", false, apitypes.FailureEndedWhileAway},
		{"alive, another boot", "boot-a", "boot-b", true, apitypes.FailureEndedWhileAway},
		{"alive, equal boot IDs", "boot-a", "boot-a", true, apitypes.FailureLeftRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			record := leftRecord(t, layout, tc.savedBoot)
			writeState(t, layout, record)
			changes := []func(*Deps){onBoot(tc.now)}
			if tc.alive {
				changes = append(changes, adoptIDs(firstEngine))
			}
			h := newHarnessIn(t, layout, changes...)
			wantFailure(t, h.get(record.Instance.ID), tc.want, engine.ExitUnknown)
			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
		})
	}
}

// A left record with an equal boot ID and a live process gets no stop, also
// when the record carries an unconfirmed stop. Such a record would reach
// confirmRestored, and its boot ID would prove the process there, if the case
// of a left record did not come first in restore.
func TestALeftRecordWithAnUnconfirmedStopIsNeverStopped(t *testing.T) {
	layout := newLayout(t)
	record := leftRecord(t, layout, "boot-a")
	record.StopUnconfirmed = true
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(firstEngine))
	wantFailure(t, h.get(record.Instance.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if !h.procs.Alive(firstEngine) {
		t.Error("the left process ended")
	}
	if h.savedState().Instances[0].StopUnconfirmed {
		t.Error("the state file keeps the unconfirmed stop of a left record")
	}
}

// A take-over without a boot ID saves the boot ID of now at once, so that the
// next daemon has the proof. With no recorded child, the file changes too.
func TestATakeOverWithoutABootIDSavesTheOneOfNow(t *testing.T) {
	t.Run("no children", func(t *testing.T) {
		first := newHarness(t)
		ready, _ := readyThenClosed(first)
		second := first.restart(onBoot("boot-a"))
		if got := second.get(ready.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("the state after the take-over = %s, want ready", got.State)
		}
		if boot := second.savedState().Instances[0].Boot; boot != "boot-a" {
			t.Fatalf("the saved boot ID = %q, want %q at once", boot, "boot-a")
		}
		second.procs.rename(firstEngine, "python")
		third := second.restart(onBoot("boot-a"))
		if got := third.get(ready.ID); got.State != apitypes.InstanceReady || got.Failure != nil {
			t.Errorf("the instance after the second restart = %+v, want it ready", got)
		}
	})
	t.Run("a recorded process that is no child", func(t *testing.T) {
		first := newHarness(t)
		ready, _ := readyThenClosed(first)
		stray := childID(31001)
		state := first.savedState()
		state.Instances[0].Tree = []proc.Identity{stray}
		writeState(t, first.layout, state.Instances...)
		second := first.restart(onBoot("boot-a"), adoptIDs(stray))
		if got := second.get(ready.ID); got.State != apitypes.InstanceReady {
			t.Fatalf("the state after the take-over = %s, want ready", got.State)
		}
		for _, id := range second.savedState().Instances[0].Tree {
			if id.PID == stray.PID {
				t.Errorf("the saved tree still names the process %d", stray.PID)
			}
		}
		if !second.procs.Alive(stray) {
			t.Error("the fleet ended the recorded process that is no child")
		}
		if n := len(second.procs.stops()); n != 0 {
			t.Errorf("%d stops, want none", n)
		}
	})
}

// A left process keeps its port: the next load takes the next free port.
func TestALeftProcessKeepsItsPort(t *testing.T) {
	layout := newLayout(t)
	record := leftLoading(t, layout)
	// A new engine of this daemon takes the identities after firstEngine, so the
	// left process gets another one.
	record.Process = childID(31001)
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(record.Process))
	h.busyPorts[testPortMin] = true
	started := h.start(nil)
	if got := h.untilState(started.ID, apitypes.InstanceReady); got.Port != testPortMin+1 {
		t.Errorf("port = %d, want %d: the left process holds %d", got.Port, testPortMin+1, testPortMin)
	}
}

// A load that replaces a model can stop only an active instance, and never a
// left process.
func TestAReplacementBesideALeftProcess(t *testing.T) {
	const leftID = "i-aaaaaaaa"
	// The left process has an identity that no start of the fleet takes.
	leftProc := childID(31001)
	fleetWithLeft := func(t *testing.T) *harness {
		layout := newLayout(t)
		record := leftLoading(t, layout)
		record.Process = leftProc
		writeState(t, layout, record)
		return newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(leftProc))
	}
	t.Run("a load replaces a model of this daemon", func(t *testing.T) {
		h := fleetWithLeft(t)
		a := h.untilState(h.start(nil).ID, apitypes.InstanceReady)
		next, err := h.replaceWith(otherModel, a.ID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		h.untilState(next.ID, apitypes.InstanceReady)
		if stops := h.procs.stops(); len(stops) != 1 || stops[0].id == leftProc {
			t.Errorf("stops = %+v, want one stop of the model that was replaced", stops)
		}
		if !h.procs.Alive(leftProc) {
			t.Error("the left process ended")
		}
	})
	t.Run("a replacement names the left instance and nothing runs", func(t *testing.T) {
		h := fleetWithLeft(t)
		next, err := h.replaceWith(demoModel, leftID)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}
		h.untilState(next.ID, apitypes.InstanceReady)
		if n := len(h.procs.stops()); n != 0 {
			t.Errorf("%d stops, want none", n)
		}
		if !h.procs.Alive(leftProc) {
			t.Error("the left process ended")
		}
	})
	t.Run("a replacement names the left instance while another model runs", func(t *testing.T) {
		h := fleetWithLeft(t)
		h.untilState(h.start(nil).ID, apitypes.InstanceReady)
		_, err := h.replaceWith(otherModel, leftID)
		wantCode(t, err, apitypes.CodeBusy)
		if !h.procs.Alive(leftProc) {
			t.Error("the left process ended")
		}
	})
}

// Two processes of an earlier replacement that a daemon ended in the middle:
// both are left running, and no stop runs.
func TestAReplacementThatACrashCutLeavesBothProcesses(t *testing.T) {
	layout := newLayout(t)
	old := savedRecord(t, layout, "i-old00001", apitypes.InstanceStopping, firstEngine.PID)
	old.Process = firstEngine
	newer := savedRecord(t, layout, "i-new00001", apitypes.InstanceStarting, 40002)
	newer.Process = childID(40002)
	newer.Instance.Replaces = &apitypes.InstanceReplaces{Instance: old.Instance.ID, Model: demoModel, ModelName: "Mirepoix 9B"}
	writeState(t, layout, newer, old)
	h := newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(firstEngine, newer.Process))

	for _, id := range []string{old.Instance.ID, newer.Instance.ID} {
		wantFailure(t, h.get(id), apitypes.FailureLeftRunning, engine.ExitUnknown)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if !h.procs.Alive(firstEngine) || !h.procs.Alive(newer.Process) {
		t.Error("a left process ended")
	}
	if got := h.get(newer.Instance.ID); got.Replaces == nil || got.Replaces.Instance != old.Instance.ID {
		t.Errorf("replaces = %+v, want the replaced instance %s", got.Replaces, old.Instance.ID)
	}
}

// A replacement of an engine that a take-over proved stops it once, with the
// identity that the state file saved.
func TestAReplacementOfATakenOverEngineStopsItOnce(t *testing.T) {
	first := newHarness(t, onBoot("boot-a"))
	ready, _ := readyThenClosed(first)
	second := first.restart(onBoot("boot-a"))
	if got := second.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the state after the take-over = %s, want ready", got.State)
	}
	next, err := second.replaceWith(otherModel, ready.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	second.untilState(next.ID, apitypes.InstanceReady)
	if stops := second.procs.stops(); len(stops) != 1 || stops[0].id != firstEngine {
		t.Errorf("stops = %+v, want one stop of the saved identity", stops)
	}
}

// TestLeftMessage pins the texts of the message of a left process.
func TestLeftMessage(t *testing.T) {
	id := func(pid int) proc.Identity { return proc.Identity{PID: pid, Created: int64(pid) + 5000} }
	named := func(pids ...int) []leftProcess {
		var out []leftProcess
		for _, pid := range pids {
			out = append(out, leftProcess{id: id(pid), name: "python"})
		}
		return out
	}
	nine := named(4241, 4242, 4243, 4244, 4245, 4246, 4247, 4248, 4249)
	cases := []struct {
		name, goos string
		left       []leftProcess
		why, want  string
	}{
		{
			name: "one, Linux", goos: "linux", left: named(4242), why: leftUnproven,
			want: `Spork left the process 4242 (python) running, because it has no proof that this is the engine that it started. It can still hold GPU memory. Check what it runs with "ps -ww -o args= -p 4242". If it is the engine, end it with this command: kill 4242`,
		},
		{
			name: "one, Windows", goos: "windows", left: named(4242), why: leftUnproven,
			want: "Spork left the process 4242 (python) running, because it has no proof that this is the engine that it started. It can still hold GPU memory. The column Command line in the Details tab of Task Manager shows what it runs. If it is the engine, end the process 4242 in Task Manager.",
		},
		{
			name: "several, Linux", goos: "linux", left: named(4242, 4243), why: leftUnchecked,
			want: `Spork left the processes 4242 (python), 4243 (python) running, because it could not check which program runs there. They can still hold GPU memory. Check what they run with "ps -ww -o pid= -o args= -p 4242,4243". If they belong to the engine, end them with this command: kill 4242 4243`,
		},
		{
			name: "several, Windows", goos: "windows", left: named(4242, 4243), why: leftUnchecked,
			want: "Spork left the processes 4242 (python), 4243 (python) running, because it could not check which program runs there. They can still hold GPU memory. The column Command line in the Details tab of Task Manager shows what they run. If they belong to the engine, end them in Task Manager.",
		},
		{
			name: "nine, Linux, the first eight named", goos: "linux", left: nine, why: leftOtherProgram,
			want: `Spork left the processes 4241 (python), 4242 (python), 4243 (python), 4244 (python), 4245 (python), 4246 (python), 4247 (python), 4248 (python), and 1 more running, because another program than the engine that it started runs there. They can still hold GPU memory. Check what they run with "ps -ww -o pid= -o args= -p 4241,4242,4243,4244,4245,4246,4247,4248". If they belong to the engine, end them with this command: kill 4241 4242 4243 4244 4245 4246 4247 4248`,
		},
		{
			name: "no name, Linux", goos: "linux", left: []leftProcess{{id: id(4242)}}, why: leftUnproven,
			want: `Spork left the process 4242 running, because it has no proof that this is the engine that it started. It can still hold GPU memory. Check what it runs with "ps -ww -o args= -p 4242". If it is the engine, end it with this command: kill 4242`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := leftMessage(tc.goos, tc.why, tc.left); got != tc.want {
				t.Errorf("leftMessage =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// leftWhy gives back the reason of every message that leftMessage builds, for one
// process, for several, and for a name that holds the text of the marker. Any
// other text gives leftUnproven.
func TestLeftWhy(t *testing.T) {
	id := func(pid int) proc.Identity { return proc.Identity{PID: pid, Created: int64(pid) + 5000} }
	one := []leftProcess{{id: id(4242), name: "python"}}
	several := []leftProcess{{id: id(4242), name: "python"}, {id: id(4243)}}
	marked := []leftProcess{{id: id(4242), name: "a running, because b. c"}}
	for _, reason := range leftReasons {
		for _, goos := range []string{"linux", "windows"} {
			for _, left := range [][]leftProcess{one, several, marked} {
				if got := leftWhy(leftMessage(goos, reason, left)); got != reason {
					t.Errorf("%s, %d processes: leftWhy = %q, want %q", goos, len(left), got, reason)
				}
			}
		}
	}
	unknown := []string{
		"Spork left the process 4242 running, because something else. It can still hold GPU memory.",
		"an earlier message",
		"",
	}
	for _, msg := range unknown {
		if got := leftWhy(msg); got != leftUnproven {
			t.Errorf("leftWhy(%q) = %q, want %q", msg, got, leftUnproven)
		}
	}
}

// A record that an earlier daemon left, with a process that no longer runs in
// its tree, names the processes that run. It keeps the reason of its message.
func TestALeftRecordKeepsItsReasonAndNamesOnlyTheRunning(t *testing.T) {
	layout := newLayout(t)
	child := childID(31001)
	record := leftRecord(t, layout, "boot-a")
	record.Tree = []proc.Identity{child}
	record.Instance.Failure.Message = leftMessage("linux", leftUnchecked, []leftProcess{{id: firstEngine}, {id: child}})
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(firstEngine))
	got := wantFailure(t, h.get(record.Instance.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
	if !strings.Contains(got.Message, pidText(firstEngine)) || strings.Contains(got.Message, pidText(child)) {
		t.Errorf("message = %q, want the first process and not the child", got.Message)
	}
	if want := leftUnchecked; leftWhy(got.Message) != want {
		t.Errorf("the reason of the message = %q, want %q", leftWhy(got.Message), want)
	}
	if saved := h.savedState().Instances[0].Instance.Failure.Message; saved != got.Message {
		t.Errorf("the state file says %q, want the message of the snapshot", saved)
	}
	if n := len(h.savedState().Instances[0].Tree); n != 0 {
		t.Errorf("the state file keeps %d processes besides the first, want none", n)
	}
}

// A record with no tree names the processes that its first process started, while
// the first process runs. After its end the record keeps them, and a restart still
// names them. A table that cannot list the tree names only the first process.
func TestALeftRecordWithNoTreeNamesTheChildren(t *testing.T) {
	child := childID(31001)
	t.Run("both are named, then the first ends", func(t *testing.T) {
		layout := newLayout(t)
		record := leftLoading(t, layout)
		writeState(t, layout, record)
		h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"), withChild(firstEngine, child))
		id := record.Instance.ID
		if msg := h.get(id).Failure.Message; !strings.Contains(msg, pidText(firstEngine)) || !strings.Contains(msg, pidText(child)) {
			t.Fatalf("message = %q, want both processes named", msg)
		}

		h.procs.exit(firstEngine, 0)
		h.until("the message names the child only", func() bool {
			msg := h.get(id).Failure.Message
			return strings.Contains(msg, pidText(child)) && !strings.Contains(msg, pidText(firstEngine))
		})
		if got := h.get(id); got.Failure.Code != apitypes.FailureLeftRunning {
			t.Errorf("the code = %s, want left_running while the child runs", got.Failure.Code)
		}
		h.until("one event for the first end", func() bool { return h.events.count() == 1 })

		restarted := h.restart(onBoot("boot-a"))
		msg := restarted.get(id).Failure.Message
		if !strings.Contains(msg, pidText(child)) || strings.Contains(msg, pidText(firstEngine)) {
			t.Errorf("after a restart, message = %q, want the child only", msg)
		}
	})
	t.Run("a table that cannot list the tree names the first process only", func(t *testing.T) {
		layout := newLayout(t)
		record := leftLoading(t, layout)
		writeState(t, layout, record)
		h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"), withChild(firstEngine, child), func(d *Deps) {
			d.Procs.(*fakeProcs).treeErr = errors.New("the table cannot list the tree")
		})
		msg := h.get(record.Instance.ID).Failure.Message
		if !strings.Contains(msg, pidText(firstEngine)) || strings.Contains(msg, pidText(child)) {
			t.Errorf("message = %q, want the first process and not the child", msg)
		}
	})
}

// The children of a process of another program are not those of the engine: a
// ready record with another name names its first process only.
func TestTheChildrenOfAnotherProgramAreNotNamed(t *testing.T) {
	child := childID(31001)
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-aaaaaaaa", apitypes.InstanceReady, firstEngine.PID)
	record.Process = firstEngine
	record.Program = "fake-engine"
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "other-program"), withChild(firstEngine, child))
	got := wantFailure(t, h.get(record.Instance.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
	if !strings.Contains(got.Message, pidText(firstEngine)) || strings.Contains(got.Message, pidText(child)) {
		t.Errorf("message = %q, want the first process and not the child", got.Message)
	}
	if leftWhy(got.Message) != leftOtherProgram {
		t.Errorf("the reason = %q, want %q", leftWhy(got.Message), leftOtherProgram)
	}

	// A restart reads the record again: the children of the other program
	// stay unnamed then too.
	restarted := h.restart(onBoot("boot-a"))
	again := wantFailure(t, restarted.get(record.Instance.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
	if !strings.Contains(again.Message, pidText(firstEngine)) || strings.Contains(again.Message, pidText(child)) {
		t.Errorf("after a restart, message = %q, want the first process and not the child", again.Message)
	}
}

// A left instance that the list trims while the fleet watches it: its end changes
// neither its events nor the state file. Close waits for the watch, so the end is
// known when the test reads the instance.
func TestALeftInstanceThatIsTrimmedWhileItIsWatched(t *testing.T) {
	layout := newLayout(t)
	child := childID(31001)
	record := leftLoading(t, layout)
	record.Tree = []proc.Identity{child}
	writeState(t, layout, record)
	// The table gives the first start the identity of firstEngine, so the starts
	// of this test begin later in the table.
	h := newHarnessIn(t, layout, onBoot("boot-a"), runsAs(firstEngine, "fake-engine"), adoptIDs(child), func(d *Deps) {
		d.Procs.(*fakeProcs).serial = 100
	})
	id := record.Instance.ID
	h.m.mu.Lock()
	in := h.m.findLocked(id)
	h.m.mu.Unlock()
	if in == nil {
		t.Fatal("the left instance is not in the list")
	}
	// Each refused start must end before the next one: the fleet runs one model
	// at a time.
	for range keptEnded {
		started := h.start(map[string]any{"fail": "refuse"})
		h.untilState(started.ID, apitypes.InstanceFailed)
	}
	h.until("the left instance leaves the list", func() bool {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		return h.m.findLocked(id) == nil
	})

	h.procs.exit(child, 0)
	h.procs.exit(firstEngine, 0)
	h.until("the end reaches the instance", func() bool {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		return in.snap.Failure.Code == apitypes.FailureEndedWhileAway
	})
	h.close()
	if n := len(h.events.all(id)); n != 0 {
		t.Errorf("%d events of the trimmed instance, want none", n)
	}
	for _, saved := range h.savedState().Instances {
		if saved.Instance.ID == id {
			t.Errorf("the state file holds the trimmed instance")
		}
	}
}

// Close returns while a left process runs. It waits for no process, and it stops
// none.
func TestCloseDoesNotWaitForALeftProcess(t *testing.T) {
	layout := newLayout(t)
	record := leftRecord(t, layout, "boot-a")
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, onBoot("boot-a"), adoptIDs(firstEngine))
	wantFailure(t, h.get(record.Instance.ID), apitypes.FailureLeftRunning, engine.ExitUnknown)
	h.close()
	if !h.procs.Alive(firstEngine) {
		t.Error("Close ended the left process")
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// A control character in a program name becomes a question mark, so that the
// name cannot move the cursor of a terminal.
func TestLeftOfCleansTheNames(t *testing.T) {
	h := newHarness(t, runsAs(firstEngine, "py\x07thon\n"))
	left := h.m.leftOf(&instance{id: "i-aaaaaaaa", identity: firstEngine})
	if len(left) != 1 || left[0].name != "py?thon?" {
		t.Errorf("leftOf = %+v, want one process named %q", left, "py?thon?")
	}
}

// The stop of a recorded process needs its proof, and an identity without one
// gets no signal. The error says so.
func TestStopRecordedNeedsAProof(t *testing.T) {
	cases := []struct {
		name string
		boot string
		now  func(*Deps)
	}{
		{"another boot ID", "boot-a", onBoot("boot-b")},
		{"no boot ID now", "boot-a", noBootID},
		{"no boot ID saved", "", noBootID},
		{"no boot ID needed, a boot ID saved", "boot-a", func(*Deps) {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.now, adoptIDs(firstEngine))
			in := &instance{id: "i-direct", identity: firstEngine, boot: tc.boot, restored: true}
			if err := h.m.stopRecorded(t.Context(), in); !errors.Is(err, errNotProven) {
				t.Errorf("stopRecorded = %v, want %v", err, errNotProven)
			}
			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if !h.procs.Alive(firstEngine) {
				t.Error("the process ended without a proof")
			}
		})
	}
}
