package fleet

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

func TestTheStateFileNamesTheProcessAndHoldsNoKey(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	key := h.keyOf(started.ID)
	dir := filepath.Join(h.layout.InstancesDir(), started.ID)

	want := stateFile{
		Version: 1,
		Instances: []savedInstance{{
			Instance:  started,
			Process:   proc.Identity{PID: 40001, Created: 7001},
			FromStart: true,
			Program:   filepath.Base(h.self),
			Root:      filepath.Dir(h.self),
			Stop:      engine.StopRule{Grace: 5 * time.Second},
			LogFile:   filepath.Join(h.layout.LogsDir(), proc.LogName(demoModel, testStart())),
			Dir:       dir,
			Files:     []string{filepath.Join(dir, engine.KeyFileName), filepath.Join(dir, fleetKeyFileName)},
		}},
	}
	if got := h.savedState(); !reflect.DeepEqual(got, want) {
		t.Errorf("the state file = %+v, want %+v", got, want)
	}
	text := h.stateText()
	if strings.Contains(text, key) {
		t.Error("the state file holds the key")
	}
	// The file holds what a later daemon needs, and not the plan: a plan
	// that is written as JSON cannot start an engine again.
	for _, name := range []string{`"version": 1`, `"process"`, `"from_start": true`, `"stop"`, `"log_file"`, `"dir"`, `"files"`} {
		if !strings.Contains(text, name) {
			t.Errorf("the state file does not hold %s:\n%s", name, text)
		}
	}
	for _, name := range []string{`"args"`, `"env"`, `"executable"`, `"secrets"`, engine.Mask} {
		if strings.Contains(text, name) {
			t.Errorf("the state file holds %s, which belongs to a plan:\n%s", name, text)
		}
	}
	// The boot ID is left out on a system that needs none.
	if strings.Contains(text, `"boot"`) {
		t.Errorf("the state file holds a boot ID on a system that needs none:\n%s", text)
	}
}

// The state file holds the boot ID of the run of the system in which the
// process started, so a later daemon can tell that run from another one.
func TestTheStateFileHoldsTheBootID(t *testing.T) {
	h := newHarness(t, onBoot("boot-a"))
	h.start(nil)
	if got := h.savedState().Instances[0].Boot; got != "boot-a" {
		t.Errorf("the saved boot ID = %q, want %q", got, "boot-a")
	}
}

// The state file is written on every change of the state, in the order of
// the changes, and before the event of the change goes out. It says stopping
// before the engine process is asked to stop.
func TestTheStateFileIsWrittenOnEveryChangeOfTheState(t *testing.T) {
	h := newHarness(t)
	// write is one write of the state file: the state of the instance in it,
	// and the number of process stops at the time of the write.
	type write struct {
		state apitypes.InstanceState
		stops int
	}
	var (
		mu     sync.Mutex
		writes []write
		early  []apitypes.InstanceState
	)
	h.m.afterSave = func(state stateFile) {
		if len(state.Instances) != 1 {
			return
		}
		w := write{state: state.Instances[0].Instance.State, stops: len(h.procs.stops())}
		mu.Lock()
		defer mu.Unlock()
		if n := len(writes); n == 0 || writes[n-1].state != w.state {
			writes = append(writes, w)
		}
	}
	h.events.onEvent = func(event apitypes.Instance) {
		mu.Lock()
		defer mu.Unlock()
		if !slices.ContainsFunc(writes, func(w write) bool { return w.state == event.State }) {
			early = append(early, event.State)
		}
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	// The snapshot is ready before the save of ready runs. The event of
	// ready leaves only after that save, so wait for it before the stop.
	h.eventually("the event of ready", func() bool {
		return slices.Contains(h.events.states(started.ID), apitypes.InstanceReady)
	})
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	want := []write{
		{apitypes.InstanceStarting, 0},
		{apitypes.InstanceLoading, 0},
		{apitypes.InstanceReady, 0},
		{apitypes.InstanceStopping, 0},
		{apitypes.InstanceStopped, 1},
	}
	if !reflect.DeepEqual(writes, want) {
		t.Errorf("the writes of the state file, with the process stops at the time of each = %v, want %v", writes, want)
	}
	if len(early) != 0 {
		t.Errorf("events left before the state file held their state: %v", early)
	}
}

func TestTheStateFileIsNotWrittenForAProgressValue(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceLoading)
	// The event of a change leaves after the save of the change.
	h.eventually("the event of the load", func() bool {
		return slices.Contains(h.events.states(started.ID), apitypes.InstanceLoading)
	})
	before, err := os.Stat(h.statePath())
	if err != nil {
		t.Fatal(err)
	}
	h.until("more progress", func() bool {
		progress := h.get(started.ID).Progress
		return progress != nil && *progress > 0.5
	})
	h.eventually("the event of the progress", func() bool { return len(h.events.all(started.ID)) >= 4 })

	saved := h.savedState().Instances
	if len(saved) != 1 || saved[0].Instance.Progress == nil || *saved[0].Instance.Progress != 0 {
		t.Errorf("the state file = %+v, want the progress 0 of the last change of the state", saved)
	}
	after, err := os.Stat(h.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the state file was written again for a progress value")
	}
}

// savedRecord returns a record of the state file for an instance of an
// earlier daemon, and makes its instance folder with a key file.
func savedRecord(t *testing.T, layout config.Layout, id string, state apitypes.InstanceState, pid int) savedInstance {
	t.Helper()
	dir := filepath.Join(layout.InstancesDir(), id)
	keyFile := filepath.Join(dir, engine.KeyFileName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("a-pretend-key-of-an-earlier-daemon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return savedInstance{
		Instance: apitypes.Instance{
			ID: id, Engine: "fake", EngineName: "Fake engine", Model: demoModel, ModelName: "Mirepoix 9B",
			ServedName: "mirepoix-9b", State: state, Port: testPortMin, PID: pid,
			StartedAt: testStart().Add(-time.Hour), ReadyTimeoutSeconds: 14, ContextLength: 32768,
			Settings: map[string]any{}, SettingSources: map[string]string{}, LeftOut: []apitypes.LaunchProblem{},
		},
		Process:   proc.Identity{PID: pid, Created: int64(pid) + 5000},
		FromStart: true,
		Stop:      engine.StopRule{Grace: 7 * time.Second},
		LogFile:   filepath.Join(layout.LogsDir(), proc.LogName(demoModel, testStart().Add(-time.Hour))),
		Dir:       dir,
		Files:     []string{keyFile},
	}
}

// writeState writes a state file with the records.
func writeState(t *testing.T, layout config.Layout, records ...savedInstance) {
	t.Helper()
	state := stateFile{Version: stateVersion, Instances: records}
	if err := store.WriteJSON(filepath.Join(layout.StateDir(), stateFileName), state, 0o600); err != nil {
		t.Fatal(err)
	}
}

// adopt makes the process of a record run in the process table of the new
// fleet.
func adopt(records ...savedInstance) func(*Deps) {
	return func(d *Deps) {
		for _, record := range records {
			d.Procs.(*fakeProcs).adopt(record.Process)
		}
	}
}

func TestANewFleetStopsTheEngineOfAnEarlierDaemon(t *testing.T) {
	active := []apitypes.InstanceState{
		apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading,
		apitypes.InstanceReady, apitypes.InstanceStopping,
	}
	for _, state := range active {
		t.Run(string(state), func(t *testing.T) {
			layout := newLayout(t)
			record := savedRecord(t, layout, "i-earlier22", state, 51001)
			writeState(t, layout, record)
			h := newHarnessIn(t, layout, adopt(record))

			got := h.get("i-earlier22")
			if got.State != apitypes.InstanceStopped {
				t.Fatalf("state = %s, want stopped", got.State)
			}
			failure := wantFailure(t, got, apitypes.FailureDaemonRestarted, engine.ExitUnknown)
			if len(failure.LogTail) != 0 {
				t.Errorf("log tail = %q, want none: the key of that engine is gone, so no line can be masked", failure.LogTail)
			}
			if !got.StoppedAt.Equal(testStart()) {
				t.Errorf("the instance ended at %s, want the time of the new fleet", got.StoppedAt)
			}
			// What the record held stays.
			want := record.Instance
			want.State, want.StoppedAt, want.Failure = got.State, got.StoppedAt, got.Failure
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the instance = %+v, want %+v", got, want)
			}

			// The new daemon did not start the process. So the stop says
			// that the identity is a root from Start: without that, the
			// engine is ended without being asked.
			stops := h.procs.stops()
			if len(stops) != 1 {
				t.Fatalf("%d stops, want 1", len(stops))
			}
			if stops[0].id != record.Process {
				t.Errorf("stopped %+v, want the saved identity %+v", stops[0].id, record.Process)
			}
			wantOpts := proc.StopOptions{Grace: 7 * time.Second, Helper: []string{h.self, stopHelperCommand}, FromStart: true}
			if !reflect.DeepEqual(stops[0].opts, wantOpts) {
				t.Errorf("stop options = %+v, want %+v", stops[0].opts, wantOpts)
			}
			if h.procs.running() != 0 {
				t.Error("the engine of the earlier daemon still runs")
			}

			// The files with the key are gone, and the state file says what
			// happened.
			if names := h.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q, want nothing", names)
			}
			saved := h.savedState().Instances
			if len(saved) != 1 || !reflect.DeepEqual(saved[0].Instance, got) {
				t.Errorf("the state file = %+v, want the stopped instance", saved)
			}
			if h.events.count() != 0 {
				t.Errorf("%d events for an instance of an earlier daemon, want none", h.events.count())
			}

			// The instance is like any other one that has ended.
			if len(h.m.InUse()) != 0 || len(h.m.Serving()) != 0 {
				t.Error("an instance of an earlier daemon is in use or served")
			}
			if err := h.m.Stop(t.Context(), "i-earlier22"); err != nil {
				t.Errorf("Stop: %v", err)
			}
			if lines, err := h.m.LogTail("i-earlier22", 10); err != nil || lines == nil || len(lines) != 0 {
				t.Errorf("LogTail = %#v, %v; want an empty list", lines, err)
			}
			if _, err := h.m.Start(t.Context(), StartRequest{Model: demoModel}); err != nil {
				t.Errorf("Start after the restart: %v", err)
			}
		})
	}
}

func TestANewFleetMarksAnEngineThatEndedWhileNoDaemonRan(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	writeState(t, layout, record)
	// No process of the table has the saved identity.
	h := newHarnessIn(t, layout)

	got := h.get("i-earlier22")
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops of a process that does not run, want none", n)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file = %+v, want the stopped instance", saved)
	}
}

// The process ID of the saved identity can belong to another process now.
// That process is not ours, and the engine has ended.
func TestANewFleetLeavesAProcessAloneThatIsNotItsEngine(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, adopt(record), func(d *Deps) {
		d.Procs.(*fakeProcs).stopErr = proc.ErrIdentityMismatch
	})

	got := h.get("i-earlier22")
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if h.procs.running() != 1 {
		t.Error("the fleet ended a process that is not its engine")
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
}

func TestANewFleetGoesOnWhenItCannotStopTheEngine(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	writeState(t, layout, record)
	cause := errors.New("the pretend system has no handle left")
	h := newHarnessIn(t, layout, adopt(record), func(d *Deps) { d.Procs.(*fakeProcs).stopErr = cause })

	got := h.get("i-earlier22")
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	for _, part := range []string{"51001", cause.Error()} {
		if !strings.Contains(failure.Message, part) {
			t.Errorf("message = %q, want %q in it", failure.Message, part)
		}
	}
	// One try, and never a loop.
	if n := len(h.procs.stops()); n != 1 {
		t.Errorf("%d stops, want 1", n)
	}
	if !strings.Contains(h.logs.String(), "level=WARN") || !strings.Contains(h.logs.String(), cause.Error()) {
		t.Errorf("the log holds no warning with the cause:\n%s", h.logs.String())
	}
	// The engine may still run and read its key file.
	if _, err := os.Stat(record.Files[0]); err != nil {
		t.Errorf("the key file is gone after a stop that failed: %v", err)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].Instance.Failure == nil ||
		saved[0].Instance.Failure.Code != apitypes.FailureStopFailed || !saved[0].StopUnconfirmed {
		t.Errorf("the state file = %+v, want the instance with the failure and the stop not confirmed", saved)
	}
	// The engine may still hold its memory, so no second model loads.
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if coded := wantCode(t, err, apitypes.CodeBusy); coded.Detail["instance"] != "i-earlier22" {
		t.Errorf("detail = %v, want the instance whose end is not confirmed", coded.Detail)
	}
	if len(h.m.InUse()) != 1 {
		t.Errorf("InUse = %+v, want the instance whose end is not confirmed", h.m.InUse())
	}

	// A stop tries again. When it works, the fleet starts a model again.
	h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
	if err := h.m.Stop(t.Context(), "i-earlier22"); err != nil {
		t.Fatalf("the second Stop: %v", err)
	}
	if got := h.get("i-earlier22"); got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance after the second stop = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	if _, err := os.Stat(record.Files[0]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the key file is still there after a stop that worked: %v", err)
	}
	h.start(nil)
}

// A record whose end an earlier daemon could not confirm gets one more stop
// when the fleet starts.
func TestANewFleetStopsAnEngineWhoseEndWasNotConfirmed(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
	record.Instance.Failure = &apitypes.InstanceFailure{Class: "unknown", Code: apitypes.FailureStopFailed, Message: "Not confirmed.", LogTail: []string{}}
	record.StopUnconfirmed = true
	stoppedAt := testStart()
	record.Instance.StoppedAt = &stoppedAt
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, adopt(record))

	got := h.get("i-earlier22")
	wantFailure(t, got, apitypes.FailureDaemonRestarted, engine.ExitUnknown)
	if n := len(h.procs.stops()); n != 1 {
		t.Errorf("%d stops, want 1", n)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].StopUnconfirmed {
		t.Errorf("the state file = %+v, want the end confirmed", saved)
	}
	h.start(nil)
}

// A folder of the instances that no record names belongs to a start that
// no daemon recorded. It can hold a key file, so a new fleet removes it.
func TestANewFleetRemovesTheFoldersThatNoRecordNames(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
	writeState(t, layout, record)
	stray := filepath.Join(layout.InstancesDir(), "i-strayaaa")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stray, engine.KeyFileName), []byte("pretend key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarnessIn(t, layout)

	if names := h.instanceFolders(); !slices.Equal(names, []string{"i-earlier22"}) {
		t.Errorf("the folder of the instances holds %q, want only the folder that a record names", names)
	}
}

// With no state file, every folder of the instances is a stray.
func TestANewFleetWithNoStateFileRemovesEveryInstanceFolder(t *testing.T) {
	layout := newLayout(t)
	stray := filepath.Join(layout.InstancesDir(), "i-strayaaa")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	h := newHarnessIn(t, layout)
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
}

// A process that the earlier daemon did not get from the process manager's
// Start leads no process group. The fleet passes the saved fact on.
func TestANewFleetPassesOnWhatTheStateFileSaysAboutTheProcess(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	record.FromStart = false
	writeState(t, layout, record)
	h := newHarnessIn(t, layout, adopt(record))
	stops := h.procs.stops()
	if len(stops) != 1 || stops[0].opts.FromStart {
		t.Errorf("stops = %+v, want one stop that does not claim a root from Start", stops)
	}
}

func TestANewFleetKeepsTheInstancesThatHadEnded(t *testing.T) {
	layout := newLayout(t)
	failed := savedRecord(t, layout, "i-failed222", apitypes.InstanceFailed, 51001)
	at := testStart().Add(-30 * time.Minute)
	failed.Instance.StoppedAt = &at
	failed.Instance.Failure = &apitypes.InstanceFailure{
		Class: "out_of_memory", Code: apitypes.FailureLoadFailed,
		Message: "The engine reported that the load failed: out of memory: the pretend model does not fit",
		LogTail: []string{"level=INFO msg=listening", loadFailureLine},
	}
	stopped := savedRecord(t, layout, "i-stopped22", apitypes.InstanceStopped, 51002)
	stopped.Instance.StoppedAt = &at
	writeState(t, layout, failed, stopped)
	before, err := os.ReadFile(filepath.Join(layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatal(err)
	}

	// The processes "run": an ended instance is never a reason to stop one.
	h := newHarnessIn(t, layout, adopt(failed, stopped))

	// A record may hold no advice. The fleet gives the failure its advice
	// when it restores the record, and keeps it. The advice of a load that
	// ran out of memory is the out_of_memory rule.
	got := h.m.List()
	if len(got) != 2 || got[0].Failure == nil || got[0].Failure.Advice == nil {
		t.Fatalf("List = %+v, want the failed instance with advice", got)
	}
	if a := got[0].Failure.Advice; a.Code != "out_of_memory" || a.Action != apitypes.AdviceActionLaunchSettings {
		t.Errorf("advice = code %q and action %q, want out_of_memory and launch_settings", a.Code, a.Action)
	}
	// Apart from the advice, the restored failed instance and the stopped one
	// are kept as they were written.
	restored := got[0]
	restored.Failure = nil
	written := failed.Instance
	written.Failure = nil
	if !reflect.DeepEqual(restored, written) {
		t.Errorf("restored instance = %+v, want %+v", restored, written)
	}
	if !reflect.DeepEqual(got[1], stopped.Instance) {
		t.Errorf("stopped instance = %+v, want %+v", got[1], stopped.Instance)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops for instances that had ended, want none", n)
	}
	if after := h.stateText(); after != string(before) {
		t.Errorf("the state file changed:\n%s\nwant\n%s", after, before)
	}
	// The log of an instance of an earlier daemon is the tail that its
	// failure kept.
	lines, err := h.m.LogTail("i-failed222", 1)
	if err != nil || !reflect.DeepEqual(lines, []string{loadFailureLine}) {
		t.Errorf("LogTail = %q, %v; want the last kept line", lines, err)
	}
	lines, err = h.m.LogTail("i-stopped22", 10)
	if err != nil || lines == nil || len(lines) != 0 {
		t.Errorf("LogTail of an instance with no failure = %#v, %v; want an empty list", lines, err)
	}
	// The fleet does not touch the files of an instance that had ended.
	if _, err := os.Stat(failed.Files[0]); err != nil {
		t.Errorf("the fleet removed a file of an instance that had ended before: %v", err)
	}
}

// unreadableFleet builds a fleet with one ready engine and closes it. It
// returns the fleet, the dependencies that built it, the bytes of its state
// file and the ID of the instance. The read of the state file of the
// dependencies fails with an error that is neither a missing file nor a
// damaged one.
func unreadableFleet(t *testing.T) (*harness, Deps, []byte, string) {
	t.Helper()
	var deps Deps
	h := newHarness(t, func(d *Deps) { deps = *d })
	id := h.untilState(h.start(nil).ID, apitypes.InstanceReady).ID
	h.close()
	before, err := os.ReadFile(h.statePath())
	if err != nil {
		t.Fatal(err)
	}
	deps.ReadFile = func(path string) ([]byte, error) {
		return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("held by another program")}
	}
	return h, deps, before, id
}

// Letter (a) of the rule: a state file that cannot be read does not make the
// fleet empty. The fleet does not start.
func TestAnUnreadableStateIsNotTakenForAnEmptyFleet(t *testing.T) {
	h, deps, _, _ := unreadableFleet(t)
	m, err := New(deps)
	if m != nil {
		t.Error("New returned a fleet for a state file that cannot be read")
	}
	if !errors.Is(err, ErrStateNotRead) {
		t.Fatalf("error = %v, want ErrStateNotRead", err)
	}
	if strings.Contains(err.Error(), h.layout.Home) {
		t.Errorf("error %q names the home folder", err)
	}
}

// Letter (b): the folders of the instances, their key files and the records
// stay as they are.
func TestAnUnreadableStateRemovesNoFolderOrKeyFile(t *testing.T) {
	h, deps, _, _ := unreadableFleet(t)
	folders := h.instanceFolders()
	if len(folders) != 1 {
		t.Fatalf("folders = %q, want the folder of the ready instance", folders)
	}
	keys := h.savedState().Instances[0].Files
	if _, err := New(deps); !errors.Is(err, ErrStateNotRead) {
		t.Errorf("New error = %v, want ErrStateNotRead", err)
	}
	if got := h.instanceFolders(); !slices.Equal(got, folders) {
		t.Errorf("folders = %q after the refusal, want %q", got, folders)
	}
	for _, key := range keys {
		if _, err := os.Stat(key); err != nil {
			t.Errorf("the key file is gone after the refusal: %v", err)
		}
	}
	if got := h.savedState().Instances; len(got) != 1 {
		t.Errorf("the records after the refusal = %+v, want the one record", got)
	}
}

// Letter (c): nothing is saved over the state file, and the file is not moved.
func TestAnUnreadableStateIsNotSavedOverOrMoved(t *testing.T) {
	h, deps, before, _ := unreadableFleet(t)
	if _, err := New(deps); !errors.Is(err, ErrStateNotRead) {
		t.Errorf("New error = %v, want ErrStateNotRead", err)
	}
	after, err := os.ReadFile(h.statePath())
	if err != nil {
		t.Fatalf("the state file is gone: %v", err)
	}
	if string(after) != string(before) {
		t.Errorf("the state file changed after the refusal:\n%s\nwant\n%s", after, before)
	}
	entries, err := os.ReadDir(h.layout.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), asidePrefix) {
			t.Errorf("the state file was moved aside as %s", e.Name())
		}
	}
}

// Letter (d): the refusal stops no process.
func TestAnUnreadableStateStopsNoProcess(t *testing.T) {
	h, deps, _, _ := unreadableFleet(t)
	stops := len(h.procs.stops())
	if _, err := New(deps); !errors.Is(err, ErrStateNotRead) {
		t.Errorf("New error = %v, want ErrStateNotRead", err)
	}
	if got := len(h.procs.stops()); got != stops {
		t.Errorf("%d stops after the refusal, want none", got-stops)
	}
}

// Letter (f): the model keeps running, and the next start that can read the
// file takes it over.
func TestAnUnreadableStateLeavesTheModelRunning(t *testing.T) {
	h, deps, _, id := unreadableFleet(t)
	running := h.procs.running()
	if _, err := New(deps); !errors.Is(err, ErrStateNotRead) {
		t.Errorf("New error = %v, want ErrStateNotRead", err)
	}
	if got := h.procs.running(); got != running || got == 0 {
		t.Fatalf("%d processes run after the refusal, want the %d of before", got, running)
	}
	next := h.restart()
	if got := next.get(id); got.State != apitypes.InstanceReady {
		t.Errorf("the instance after the next start = %s, want ready: the fleet took the engine over", got.State)
	}
}

// A state file that was read and is damaged is moved aside, and the folders of
// its instances stay until a start reads a good file.
func TestADamagedStateFileKeepsTheInstanceFolders(t *testing.T) {
	tests := map[string]string{
		"broken JSON":     "this is not a state file\n",
		"another version": `{"version": 2, "instances": []}` + "\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
			if err := os.WriteFile(filepath.Join(layout.StateDir(), stateFileName), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newHarnessIn(t, layout)
			if _, err := os.Stat(record.Files[0]); err != nil {
				t.Errorf("the key file of the damaged file is gone: %v", err)
			}
			if _, err := os.Stat(filepath.Join(layout.StateDir(), "fleet.unreadable-20310304T050607Z.json")); err != nil {
				t.Errorf("the damaged file was not moved aside: %v", err)
			}

			// No state file now, and an earlier one was moved aside: the folders stay.
			h = h.restart()
			if names := h.instanceFolders(); !slices.Equal(names, []string{"i-earlier22"}) {
				t.Errorf("folders = %q after a start with no state file, want the record's folder", names)
			}

			// A start that reads a good state file sweeps the folders that no record names.
			started := h.untilState(h.start(nil).ID, apitypes.InstanceReady)
			h = h.restart()
			if names := h.instanceFolders(); !slices.Equal(names, []string{started.ID}) {
				t.Errorf("folders = %q after a start that reads the state file, want only %q", names, started.ID)
			}
		})
	}
}

// A state file of this version that holds fields of a later version still
// restores its records: the fields that are not known are ignored.
func TestANewFleetReadsARecordWithFieldsOfALaterVersion(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
	stoppedAt := testStart()
	record.Instance.StoppedAt = &stoppedAt
	path := filepath.Join(layout.StateDir(), stateFileName)
	var raw map[string]any
	data, err := json.Marshal(stateFile{Version: stateVersion, Instances: []savedInstance{record}})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["from_a_later_version"] = true
	for _, r := range raw["instances"].([]any) {
		r.(map[string]any)["from_a_later_version"] = "x"
	}
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarnessIn(t, layout)
	if got := h.get("i-earlier22"); got.State != apitypes.InstanceStopped {
		t.Errorf("state = %s, want the record restored as stopped", got.State)
	}
	if names := h.instanceFolders(); !slices.Equal(names, []string{"i-earlier22"}) {
		t.Errorf("folders = %q, want the folder of the record", names)
	}
}

// damagedFleet returns the fleet of a state file that holds one stopped
// record, and the dependencies of that fleet. The fleet is closed, and the
// state file then holds content, which does not decode or has another
// version.
func damagedFleet(t *testing.T, content string) (*harness, Deps) {
	t.Helper()
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceStopped, 51001)
	data, err := json.Marshal(stateFile{Version: stateVersion, Instances: []savedInstance{record}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layout.StateDir(), stateFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var deps Deps
	h := newHarnessIn(t, layout, func(d *Deps) { deps = *d })
	h.close()
	if err := os.WriteFile(h.statePath(), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, deps
}

// takeAsideNames makes every name that a damaged state file can take in the
// second of the test clock. It returns the paths with their content.
func takeAsideNames(t *testing.T, dir string) map[string]string {
	t.Helper()
	const stamp = "20310304T050607Z"
	files := map[string]string{}
	for i := 1; i <= 99; i++ {
		name := asidePrefix + stamp + ".json"
		if i > 1 {
			name = fmt.Sprintf("%s%s-%d.json", asidePrefix, stamp, i)
		}
		path := filepath.Join(dir, name)
		content := "an earlier file moved aside\n"
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		files[path] = content
	}
	return files
}

// A damaged state file that something removes between its read and its move
// is not a missing file: the store stays unread, so the start is refused and
// the instance folders stay.
func TestADamagedStateRemovedBeforeItsMoveStopsTheStart(t *testing.T) {
	h, deps := damagedFleet(t, "this is not a state file\n")
	folders := h.instanceFolders()
	deps.ReadFile = func(path string) ([]byte, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		// Something removes the file after the read and before the move.
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		return data, nil
	}

	m, err := New(deps)
	if m != nil {
		t.Error("New returned a fleet for a state file that was removed before its move")
	}
	if !errors.Is(err, ErrStateNotRead) {
		t.Fatalf("New error = %v, want ErrStateNotRead", err)
	}
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Errorf("New error = %v, want a *store.NotReadError", err)
	}
	if got := h.instanceFolders(); !slices.Equal(got, folders) {
		t.Errorf("folders = %q after the refusal, want %q", got, folders)
	}
}

// A damaged state file that cannot be moved aside stops the start. The file
// stays, and no folder of an instance or process is touched.
func TestADamagedStateThatCannotBeMovedStopsTheStart(t *testing.T) {
	tests := map[string]string{
		"broken JSON":     "this is not a state file\n",
		"another version": `{"version": 2, "instances": []}` + "\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			h, deps := damagedFleet(t, content)
			folders := h.instanceFolders()
			stops := len(h.procs.stops())
			earlier := takeAsideNames(t, h.layout.StateDir())

			m, err := New(deps)
			if m != nil {
				t.Error("New returned a fleet for a damaged state file that cannot be moved aside")
			}
			if !errors.Is(err, ErrStateNotRead) {
				t.Fatalf("New error = %v, want ErrStateNotRead", err)
			}
			if strings.Contains(err.Error(), h.layout.Home) {
				t.Errorf("error %q names the home folder", err)
			}
			if !strings.Contains(err.Error(), filepath.Join("state", stateFileName)) {
				t.Errorf("error %q does not name the state file", err)
			}
			if after, err := os.ReadFile(h.statePath()); err != nil || string(after) != content {
				t.Errorf("the state file = %q, %v; want the damaged content", after, err)
			}
			for path, want := range earlier {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Errorf("the file moved aside before, %s, = %q, %v; want it kept", filepath.Base(path), got, err)
				}
			}
			if got := h.instanceFolders(); !slices.Equal(got, folders) {
				t.Errorf("folders = %q after the refusal, want %q", got, folders)
			}
			if got := len(h.procs.stops()); got != stops {
				t.Errorf("%d stops after the refusal, want none", got-stops)
			}
		})
	}
}

// A damaged state file that is moved aside keeps the file of an earlier move
// that has the plain name. The new file takes the name with a counter.
func TestASecondDamagedStateKeepsTheFirstAside(t *testing.T) {
	layout := newLayout(t)
	const earlier = "an earlier file moved aside\n"
	const damaged = "this is not a state file\n"
	first := filepath.Join(layout.StateDir(), asidePrefix+"20310304T050607Z.json")
	if err := os.WriteFile(first, []byte(earlier), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layout.StateDir(), stateFileName), []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	newHarnessIn(t, layout)

	if got, err := os.ReadFile(first); err != nil || string(got) != earlier {
		t.Errorf("the file moved aside before = %q, %v; want it kept", got, err)
	}
	second := filepath.Join(layout.StateDir(), asidePrefix+"20310304T050607Z-2.json")
	if got, err := os.ReadFile(second); err != nil || string(got) != damaged {
		t.Errorf("the file moved aside now = %q, %v; want the damaged content", got, err)
	}
}

func TestANewFleetSetsAsideAStateFileItCannotRead(t *testing.T) {
	tests := map[string]string{
		"no JSON":             "this is not a state file\n",
		"an empty file":       "",
		"another version":     `{"version": 2, "instances": []}` + "\n",
		"no version":          `{"instances": []}` + "\n",
		"a list in its place": `[1, 2, 3]` + "\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			path := filepath.Join(layout.StateDir(), stateFileName)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newHarnessIn(t, layout)

			if list := h.m.List(); len(list) != 0 {
				t.Errorf("List = %+v, want an empty fleet", list)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the state file is still in its place: %v", err)
			}
			aside := filepath.Join(layout.StateDir(), "fleet.unreadable-20310304T050607Z.json")
			moved, err := os.ReadFile(aside)
			if err != nil || string(moved) != content {
				t.Errorf("the file that was moved aside = %q, %v; want the old content", moved, err)
			}
			if !strings.Contains(h.logs.String(), "level=WARN") || !strings.Contains(h.logs.String(), "moved aside") {
				t.Errorf("the log holds no warning:\n%s", h.logs.String())
			}
			// The fleet works, and writes a new state file.
			started := h.start(nil)
			if saved := h.savedState(); saved.Version != stateVersion || len(saved.Instances) != 1 || saved.Instances[0].Instance.ID != started.ID {
				t.Errorf("the new state file = %+v, want the new instance", saved)
			}
		})
	}
}

func TestANewFleetDropsRecordsItCannotUse(t *testing.T) {
	layout := newLayout(t)
	good := savedRecord(t, layout, "i-stopped22", apitypes.InstanceStopped, 51001)
	twin := savedRecord(t, layout, "i-stopped22", apitypes.InstanceFailed, 51002)
	nameless := savedRecord(t, layout, "i-nameless2", apitypes.InstanceStopped, 51003)
	nameless.Instance.ID = ""
	writeState(t, layout, good, twin, nameless)
	h := newHarnessIn(t, layout)

	if got := h.m.List(); len(got) != 1 || !reflect.DeepEqual(got[0], good.Instance) {
		t.Errorf("List = %+v, want the one record with an ID of its own", got)
	}
	if saved := h.savedState().Instances; len(saved) != 1 {
		t.Errorf("the state file holds %d records, want 1", len(saved))
	}
	// Each dropped record is logged with its reason.
	logs := h.logs.String()
	for _, want := range []string{"the ID repeats another record", "the ID is empty"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log holds no line for a dropped record (%q):\n%s", want, logs)
		}
	}
}

func TestANewFleetKeepsTenEndedInstancesOfTheStateFile(t *testing.T) {
	layout := newLayout(t)
	var records []savedInstance
	for i := range 14 {
		records = append(records, savedRecord(t, layout, "i-old"+string(rune('a'+i))+"2222", apitypes.InstanceStopped, 51000+i))
	}
	writeState(t, layout, records...)
	h := newHarnessIn(t, layout)

	list := h.m.List()
	if len(list) != keptEnded || list[0].ID != records[0].Instance.ID || list[9].ID != records[9].Instance.ID {
		t.Errorf("List holds %d instances, want the first %d of the file", len(list), keptEnded)
	}
	if saved := h.savedState().Instances; len(saved) != keptEnded {
		t.Errorf("the state file holds %d records, want %d", len(saved), keptEnded)
	}
}

// A record that holds more sources and left-out settings than a start can
// send is bounded when it loads, and a long message is cut.
func TestANewFleetBoundsWhatARecordSaysAboutItsSettings(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-bounded22", apitypes.InstanceStopped, 51003)
	at := testStart().Add(-time.Hour)
	record.Instance.StoppedAt = &at
	record.Instance.SettingSources = map[string]string{}
	for i := range apitypes.StartOptionsMax + 10 {
		record.Instance.SettingSources[fmt.Sprintf("key-%03d", i)] = apitypes.SettingSourceSaved
	}
	long := "The saved value does not fit: " + strings.Repeat("é", 300)
	for i := range apitypes.StartOptionsMax + 10 {
		record.Instance.LeftOut = append(record.Instance.LeftOut, apitypes.LaunchProblem{
			Code: string(engine.CodeOptionValueInvalid), Key: fmt.Sprintf("left-%03d", i), Message: long,
		})
	}
	writeState(t, layout, record)
	h := newHarnessIn(t, layout)

	list := h.m.List()
	if len(list) != 1 {
		t.Fatalf("List holds %d instances, want the one record", len(list))
	}
	got := list[0]
	if len(got.SettingSources) != apitypes.StartOptionsMax {
		t.Errorf("sources hold %d entries, want %d", len(got.SettingSources), apitypes.StartOptionsMax)
	}
	if _, ok := got.SettingSources["key-000"]; !ok {
		t.Error("the first key in sorted order was dropped")
	}
	if _, ok := got.SettingSources[fmt.Sprintf("key-%03d", apitypes.StartOptionsMax)]; ok {
		t.Error("a key beyond the limit was kept")
	}
	if len(got.LeftOut) != apitypes.StartOptionsMax {
		t.Fatalf("left out holds %d problems, want %d", len(got.LeftOut), apitypes.StartOptionsMax)
	}
	if got.LeftOut[0].Key != "left-000" {
		t.Errorf("first left-out key = %q, want the first of the file", got.LeftOut[0].Key)
	}
	for _, p := range got.LeftOut {
		if len(p.Message) > leftOutMessageMax+len("…") || !utf8.ValidString(p.Message) || !strings.HasSuffix(p.Message, "…") {
			t.Errorf("message of %q = %d bytes, want at most %d and an ellipsis, valid UTF-8", p.Key, len(p.Message), leftOutMessageMax)
			break
		}
	}
}

// The paths of a record come from a file. The fleet removes a file only
// when it is inside a folder that is directly inside the folder of the
// instances.
func TestANewFleetRemovesNoFileOutsideTheInstanceFolders(t *testing.T) {
	layout := newLayout(t)
	elsewhere := t.TempDir()
	precious := filepath.Join(elsewhere, "precious.txt")
	inRun := filepath.Join(layout.RunDir(), "daemon.json")
	for _, file := range []string{precious, inRun} {
		if err := os.WriteFile(file, []byte("keep me"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// The first record names a folder outside the folder of the instances.
	outside := savedRecord(t, layout, "i-outside22", apitypes.InstanceReady, 51001)
	outside.Dir = elsewhere
	outside.Files = []string{precious}
	// The second one names its own folder, and files that are not in it.
	climbing := savedRecord(t, layout, "i-climbing2", apitypes.InstanceReady, 51002)
	ownKey := climbing.Files[0]
	climbing.Files = []string{ownKey, precious, inRun, filepath.Join(climbing.Dir, "..", "..", "daemon.json"), climbing.Dir}
	// The third one names the folder of the instances itself.
	whole := savedRecord(t, layout, "i-whole2222", apitypes.InstanceReady, 51003)
	whole.Dir = layout.InstancesDir()
	whole.Files = []string{filepath.Join(layout.InstancesDir(), "i-outside22", engine.KeyFileName)}
	writeState(t, layout, outside, climbing, whole)

	h := newHarnessIn(t, layout)
	for _, id := range []string{"i-outside22", "i-climbing2", "i-whole2222"} {
		if got := h.get(id); got.State != apitypes.InstanceStopped {
			t.Errorf("%s: state = %s, want stopped", id, got.State)
		}
	}
	for _, file := range []string{precious, inRun, filepath.Join(layout.InstancesDir(), "i-outside22", engine.KeyFileName)} {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("the fleet removed %s: %v", file, err)
		}
	}
	// The file that is where it belongs is gone.
	if _, err := os.Stat(ownKey); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the key file of the record is still there: %v", err)
	}
	if !strings.Contains(h.logs.String(), "level=WARN") {
		t.Errorf("the log holds no warning about the paths:\n%s", h.logs.String())
	}
}

func TestAReadOfTheStateFileWaitsForTheSave(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceLoading)
	h.savedState() // The save of loading is over after this read.

	// The save of ready waits for the mutex. The read lets it go on.
	h.m.saveMu.Lock()
	release := sync.OnceFunc(h.m.saveMu.Unlock)
	defer release()
	h.whileUnsaved = release
	h.untilState(started.ID, apitypes.InstanceReady)
	savedReady(h, started.ID)
}
