package fleet

// The tests cover the groups of engine processes (D81) with the pretend
// process table. The table knows no groups, so groupProcs adds them.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// testGroup is the group of a saved record in the tests of a restored engine.
const testGroup = "spork-group-00112233445566778899aabbccddeeff"

// errLeft is the error of a group that still has processes in it.
var errLeft = errors.New("2 processes of the group still run")

// groupProcs gives the pretend processes a group. The pretend table knows no
// groups: every call reaches it with the identity without its group, as the
// process table of the system lists a process.
type groupProcs struct {
	*fakeProcs
	mu     sync.Mutex
	serial int
	// groupErr is what a stop of an identity with a group finds after the
	// tree has ended. Nil means that the group is empty.
	groupErr error
	// calls holds every stop with the identity as the fleet passed it.
	calls []stopCall
}

// bare returns the identity without its group, as the process table lists it.
func bare(id proc.Identity) proc.Identity {
	id.Group = ""
	return id
}

// withGroups makes the dependencies use g in place of the pretend table. The
// adopted identities are processes that an earlier daemon started.
func withGroups(g *groupProcs, adopted ...proc.Identity) func(*Deps) {
	return func(d *Deps) {
		g.fakeProcs = d.Procs.(*fakeProcs)
		for _, id := range adopted {
			g.adopt(bare(id))
		}
		d.Procs = g
	}
}

// Start starts a pretend process, and gives it a group when the spec asks.
func (g *groupProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	id, err := g.fakeProcs.Start(ctx, spec)
	if err != nil || !spec.Group {
		return id, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.serial++
	id.Group = fmt.Sprintf("spork-group-%032x", g.serial)
	return id, nil
}

// Stop ends the pretend process. A stop of an identity with a group also
// reports groupErr, when the tree has ended and the group is not empty.
func (g *groupProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	g.mu.Lock()
	g.calls = append(g.calls, stopCall{id: id, opts: opts})
	groupErr := g.groupErr
	g.mu.Unlock()
	err := g.fakeProcs.Stop(ctx, bare(id), opts)
	if err == nil && id.Group != "" && groupErr != nil {
		return fmt.Errorf("stop process %d: %w", id.PID, groupErr)
	}
	return err
}

// Wait waits for the pretend process, without its group.
func (g *groupProcs) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	return g.fakeProcs.Wait(ctx, bare(id))
}

// Alive reports whether the pretend process runs, without its group.
func (g *groupProcs) Alive(id proc.Identity) bool {
	return g.fakeProcs.Alive(bare(id))
}

// Tree lists the pretend processes of the tree, without the group of the
// identity, as the process table lists them.
func (g *groupProcs) Tree(id proc.Identity) ([]proc.Identity, error) {
	return g.fakeProcs.Tree(bare(id))
}

// setGroupErr sets what a stop of a group finds after the tree has ended.
func (g *groupProcs) setGroupErr(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.groupErr = err
}

// stopsOf returns every stop, or with grouped only the stops of an identity
// that has a group.
func (g *groupProcs) stopsOf(grouped bool) []stopCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []stopCall
	for _, call := range g.calls {
		if !grouped || call.id.Group != "" {
			out = append(out, call)
		}
	}
	return out
}

// identityOf returns the identity of an instance that the fleet holds.
func identityOf(h *harness, id string) proc.Identity {
	h.t.Helper()
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	in := h.m.findLocked(id)
	if in == nil {
		h.t.Fatalf("the fleet knows no instance %s", id)
	}
	return in.identity
}

// readyInGroup starts an engine in a group, and waits until it is ready.
func readyInGroup(t *testing.T) (*harness, *groupProcs, apitypes.Instance, proc.Identity) {
	t.Helper()
	g := &groupProcs{}
	h := newHarness(t, withGroups(g))
	started := h.start(nil)
	ready := h.untilState(started.ID, apitypes.InstanceReady)
	id := identityOf(h, started.ID)
	if id.Group == "" {
		t.Fatal("the engine has no group")
	}
	return h, g, ready, id
}

// groupRecord returns a saved record whose process has testGroup.
func groupRecord(t *testing.T, layout config.Layout, state apitypes.InstanceState) savedInstance {
	t.Helper()
	record := savedRecord(t, layout, "i-earlier22", state, 51001)
	record.Process.Group = testGroup
	return record
}

func TestEveryStartAsksForAGroup(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	specs := h.procs.specs()
	if len(specs) != 1 || !specs[0].Group {
		t.Fatalf("specs = %+v, want one start that asks for a group", specs)
	}
}

func TestAnEngineWhoseFirstProcessEndsHasItsGroupEnded(t *testing.T) {
	h, g, ready, id := readyInGroup(t)
	h.procs.exit(bare(id), 134, crashLine)
	failed := h.ended(ready.ID)
	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if strings.Contains(failure.Message, "could not confirm") {
		t.Errorf("message = %q, want no note of an unconfirmed stop", failure.Message)
	}
	stops := g.stopsOf(true)
	if len(stops) != 1 || stops[0].id != id {
		t.Fatalf("group stops = %+v, want one stop of %+v", stops, id)
	}
	want := proc.StopOptions{Helper: []string{h.self, stopHelperCommand}, FromStart: true}
	if !reflect.DeepEqual(stops[0].opts, want) {
		t.Errorf("stop options = %+v, want %+v", stops[0].opts, want)
	}
	if !strings.Contains(h.logs.String(), "the fleet ends the processes that it left") {
		t.Errorf("the log lacks the line of the stop; the log:\n%s", h.logs.String())
	}
	if folders := h.instanceFolders(); len(folders) != 0 {
		t.Errorf("instance folders = %v, want none", folders)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestAGroupThatCannotBeEndedKeepsThePlaceTaken(t *testing.T) {
	h, g, ready, id := readyInGroup(t)
	g.setGroupErr(errLeft)
	h.procs.exit(bare(id), 134, crashLine)
	failed := h.ended(ready.ID)
	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("state = %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if !strings.Contains(failure.Message, "Spork could not confirm") || !strings.Contains(failure.Message, errLeft.Error()) {
		t.Errorf("message = %q, want the note of the unconfirmed stop with %q", failure.Message, errLeft.Error())
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeBusy)
	if coded.Detail["instance"] != ready.ID {
		t.Errorf("busy detail = %v, want the instance %s", coded.Detail["instance"], ready.ID)
	}
	saved := h.savedState().Instances
	if len(saved) != 1 || !saved[0].StopUnconfirmed || saved[0].Process != id {
		t.Errorf("saved = %+v, want one unconfirmed record with the identity %+v", saved, id)
	}
	if n := len(h.instanceFolders()); n != 1 {
		t.Errorf("instance folders = %d, want 1", n)
	}
}

func TestARetriedStopEndsTheLeftProcesses(t *testing.T) {
	h, g, ready, id := readyInGroup(t)
	g.setGroupErr(errLeft)
	h.procs.exit(bare(id), 134, crashLine)
	h.ended(ready.ID)
	g.setGroupErr(nil)
	if err := h.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	failure := wantFailure(t, h.get(ready.ID), apitypes.FailureEngineExited, engine.ExitCrash)
	if !strings.HasSuffix(failure.Message, endConfirmedNote) {
		t.Errorf("message = %q, want the end with %q", failure.Message, endConfirmedNote)
	}
	stops := g.stopsOf(true)
	if len(stops) != 2 || stops[1].id != id {
		t.Errorf("group stops = %+v, want two stops and the second of %+v", stops, id)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestAGroupThatCannotBeCheckedFreesThePlace(t *testing.T) {
	h, g, ready, id := readyInGroup(t)
	g.setGroupErr(proc.ErrGroupNotFound)
	h.procs.exit(bare(id), 134, crashLine)
	failed := h.ended(ready.ID)
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if strings.Contains(failure.Message, "could not confirm") {
		t.Errorf("message = %q, want no note of an unconfirmed stop", failure.Message)
	}
	if !strings.Contains(h.logs.String(), "the fleet cannot check for processes that an engine started") {
		t.Errorf("the log lacks the warning; the log:\n%s", h.logs.String())
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestAStopOfAGroupThatCannotBeCheckedEndsTheInstance(t *testing.T) {
	h, g, ready, _ := readyInGroup(t)
	g.setGroupErr(proc.ErrGroupNotFound)
	if err := h.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got := h.ended(ready.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("state = %s, failure = %+v, want stopped with no failure", got.State, got.Failure)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestTheGroupSurvivesTheStateFile(t *testing.T) {
	h, _, ready, id := readyInGroup(t)
	saved := h.savedState().Instances
	if len(saved) != 1 || saved[0].Process != id {
		t.Fatalf("saved = %+v, want one record with the identity %+v of %s", saved, id, ready.ID)
	}
	if !strings.Contains(h.stateText(), id.Group) {
		t.Errorf("the state file lacks the group %s", id.Group)
	}
}

func TestTakeOverComparesTheProcessWithoutItsGroup(t *testing.T) {
	g := &groupProcs{}
	first := newHarness(t, withGroups(g))
	ready, _ := readyThenClosed(first)
	id := identityOf(first, ready.ID)
	second := first.restart(withGroups(g))
	got := second.get(ready.ID)
	if got.State != apitypes.InstanceReady || got.Failure != nil {
		t.Fatalf("state = %s, failure = %+v, want the engine taken over ready; the log:\n%s",
			got.State, got.Failure, second.logs.String())
	}
	if identityOf(second, ready.ID) != id {
		t.Errorf("identity = %+v, want %+v", identityOf(second, ready.ID), id)
	}
	if err := second.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stops := g.stopsOf(true)
	if len(stops) != 1 || stops[0].id != id {
		t.Errorf("group stops = %+v, want one stop of %+v", stops, id)
	}
}

func TestARestoredInstanceWhoseFirstProcessEndedHasItsGroupEnded(t *testing.T) {
	layout := newLayout(t)
	record := groupRecord(t, layout, apitypes.InstanceReady)
	writeState(t, layout, record)
	g := &groupProcs{}
	h := newHarnessIn(t, layout, withGroups(g))
	got := h.get("i-earlier22")
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if failure.Message != "The engine ended while the Spork daemon did not run." {
		t.Errorf("message = %q", failure.Message)
	}
	stops := g.stopsOf(true)
	if len(stops) != 1 || stops[0].id != record.Process {
		t.Errorf("group stops = %+v, want one stop of %+v", stops, record.Process)
	}
	if folders := h.instanceFolders(); len(folders) != 0 {
		t.Errorf("instance folders = %v, want none", folders)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestARestoredInstanceWhoseGroupCannotBeReachedSaysSo(t *testing.T) {
	layout := newLayout(t)
	record := groupRecord(t, layout, apitypes.InstanceReady)
	writeState(t, layout, record)
	g := &groupProcs{groupErr: proc.ErrGroupNotFound}
	h := newHarnessIn(t, layout, withGroups(g))
	got := h.get("i-earlier22")
	failure := wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if want := "The engine ended while the Spork daemon did not run. " + groupUncheckedNote; failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestARestoredInstanceWhoseGroupIsNotEmptyKeepsThePlace(t *testing.T) {
	layout := newLayout(t)
	record := groupRecord(t, layout, apitypes.InstanceReady)
	writeState(t, layout, record)
	g := &groupProcs{groupErr: errLeft}
	h := newHarnessIn(t, layout, withGroups(g))
	got := h.get("i-earlier22")
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	if !strings.Contains(failure.Message, errLeft.Error()) {
		t.Errorf("message = %q, want %q", failure.Message, errLeft.Error())
	}
	if saved := h.savedState().Instances; len(saved) != 1 || !saved[0].StopUnconfirmed {
		t.Errorf("saved = %+v, want one unconfirmed record", saved)
	}
	if n := len(h.instanceFolders()); n != 1 {
		t.Errorf("instance folders = %d, want 1", n)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	wantCode(t, err, apitypes.CodeBusy)
}

func TestARestoredUnconfirmedInstanceHasItsGroupEnded(t *testing.T) {
	layout := newLayout(t)
	record := groupRecord(t, layout, apitypes.InstanceStopped)
	record.Instance.Failure = &apitypes.InstanceFailure{
		Class:   string(engine.ExitUnknown),
		Code:    apitypes.FailureStopFailed,
		Message: "Not confirmed.",
		LogTail: []string{},
	}
	record.StopUnconfirmed = true
	stoppedAt := testStart()
	record.Instance.StoppedAt = &stoppedAt
	writeState(t, layout, record)
	g := &groupProcs{}
	h := newHarnessIn(t, layout, withGroups(g))
	wantFailure(t, h.get("i-earlier22"), apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	stops := g.stopsOf(true)
	if len(stops) != 1 || stops[0].id != record.Process {
		t.Errorf("group stops = %+v, want one stop of %+v", stops, record.Process)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].StopUnconfirmed {
		t.Errorf("saved = %+v, want the record without the unconfirmed mark", saved)
	}
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
}

func TestARecordWithoutAGroupStopsAsBefore(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceLoading, 51001)
	writeState(t, layout, record)
	data, err := os.ReadFile(filepath.Join(layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	if strings.Contains(string(data), `"group"`) {
		t.Errorf("the state file has a group field for a record without a group: %s", data)
	}
	g := &groupProcs{}
	h := newHarnessIn(t, layout, withGroups(g, record.Process))
	wantFailure(t, h.get("i-earlier22"), apitypes.FailureDaemonRestarted, engine.ExitUnknown)
	all := g.stopsOf(false)
	if len(all) != 1 || all[0].id != record.Process {
		t.Errorf("stops = %+v, want one stop of %+v", all, record.Process)
	}
}

func TestARecordWithoutAGroupWhoseProcessEndedGetsNoStop(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	writeState(t, layout, record)
	g := &groupProcs{}
	h := newHarnessIn(t, layout, withGroups(g))
	wantFailure(t, h.get("i-earlier22"), apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if n := len(g.stopsOf(false)); n != 0 {
		t.Errorf("stops = %d, want none", n)
	}
}
