package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

// The tests of the recorded processes (D95). The pretend table lists the
// processes that a pretend engine started with addChild. A record names them,
// and the fleet ends them only when it can prove them.

// errStubborn is the error of a stop that a pretend process refuses.
var errStubborn = errors.New("the process refuses to end")

// noTreeProcs is a process manager that lists no tree: it has the methods of
// Processes only. Its methods delegate to the table it wraps.
type noTreeProcs struct {
	table Processes
}

func (n noTreeProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	return n.table.Start(ctx, spec)
}

func (n noTreeProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	return n.table.Stop(ctx, id, opts)
}

func (n noTreeProcs) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	return n.table.Wait(ctx, id)
}

func (n noTreeProcs) Alive(id proc.Identity) bool { return n.table.Alive(id) }

func (n noTreeProcs) Processes() ([]proc.Info, error) { return n.table.Processes() }

// childID returns the identity of a pretend child with the process ID.
func childID(pid int) proc.Identity {
	return proc.Identity{PID: pid, Created: int64(pid) + 5000}
}

// adoptIDs makes the processes run in the table of a new fleet. The table is
// the fake one, so the change must come before a group is added.
func adoptIDs(ids ...proc.Identity) func(*Deps) {
	return func(d *Deps) {
		for _, id := range ids {
			d.Procs.(*fakeProcs).adopt(id)
		}
	}
}

// readyWithChildren starts an engine, adds the pretend children to its
// process before it is ready, and waits until it is ready.
func readyWithChildren(t *testing.T, h *harness, children ...proc.Identity) apitypes.Instance {
	t.Helper()
	started := h.start(nil)
	engineID := identityOf(h, started.ID)
	for _, child := range children {
		h.procs.addChild(engineID, child)
	}
	return h.untilState(started.ID, apitypes.InstanceReady)
}

// savedReady waits until the state file holds the instance as ready, and
// returns its record. The event of ready can leave before the file is written.
func savedReady(h *harness, id string) savedInstance {
	h.t.Helper()
	// A read can meet the write of the file, so a read that fails is tried again.
	h.eventually("the ready state in the state file", func() bool {
		var state stateFile
		if err := json.Unmarshal([]byte(h.readStateOrEmpty()), &state); err != nil {
			return false
		}
		return len(state.Instances) == 1 && state.Instances[0].Instance.ID == id &&
			state.Instances[0].Instance.State == apitypes.InstanceReady
	})
	return h.savedState().Instances[0]
}

// readStateOrEmpty returns the text of the state file, or an empty text when
// the file cannot be read now.
func (h *harness) readStateOrEmpty() string {
	data, err := os.ReadFile(h.statePath())
	if err != nil {
		return ""
	}
	return string(data)
}

// recordWithTree returns a record of an earlier daemon that names the
// processes in its tree. Its first process does not run.
func recordWithTree(t *testing.T, layout config.Layout, state apitypes.InstanceState, tree ...proc.Identity) savedInstance {
	t.Helper()
	record := savedRecord(t, layout, "i-earlier22", state, 51001)
	record.Tree = tree
	return record
}

// containsIdentity reports whether the list holds the identity.
func containsIdentity(list []proc.Identity, id proc.Identity) bool {
	for _, item := range list {
		if item == id {
			return true
		}
	}
	return false
}

func TestTheTreeIsRecordedWhenTheModelIsReady(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	engineID := identityOf(h, started.ID)
	child := childID(31001)
	h.procs.addChild(engineID, child)
	h.untilState(started.ID, apitypes.InstanceReady)

	tree := savedReady(h, started.ID).Tree
	if len(tree) != 1 || tree[0] != child {
		t.Fatalf("the tree in the state file = %+v, want the child %+v", tree, child)
	}
	for _, id := range tree {
		if id.PID == engineID.PID {
			t.Errorf("the tree holds the first process %+v", id)
		}
	}
}

func TestTheTreeIsReadAgainWhenTheDaemonCloses(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	engineID := identityOf(h, started.ID)
	h.untilState(started.ID, apitypes.InstanceReady)
	if tree := h.savedState().Instances[0].Tree; len(tree) != 0 {
		t.Fatalf("the tree before the child = %+v, want none", tree)
	}

	// A child that starts after ready is found by the read of Close.
	child := childID(31001)
	h.procs.addChild(engineID, child)
	h.close()

	tree := h.savedState().Instances[0].Tree
	if len(tree) != 1 || tree[0] != child {
		t.Fatalf("the tree after Close = %+v, want the child %+v", tree, child)
	}
}

func TestTheTreeKeepsARecordedProcessWhoseParentEnded(t *testing.T) {
	h := newHarness(t)
	running, ended := childID(31001), childID(31002)
	started := readyWithChildren(t, h, running, ended)
	engineID := identityOf(h, started.ID)
	h.procs.set(func(p *fakeProcs) {
		// The children leave the list of the engine, and one of them ends.
		delete(p.children, engineID)
		p.procs[ended].end(fake.ExitOK)
	})
	h.close()

	tree := h.savedState().Instances[0].Tree
	if len(tree) != 1 || tree[0] != running {
		t.Fatalf("the tree after Close = %+v, want only the running child %+v", tree, running)
	}
}

func TestTheTreeIsReadAtATakeOver(t *testing.T) {
	first := newHarness(t)
	child := childID(31001)
	started := readyWithChildren(t, first, child)
	first.close()

	// A record of an older build has no tree. The new daemon takes the
	// engine over and records its tree.
	state := first.savedState()
	for i := range state.Instances {
		state.Instances[i].Tree = nil
	}
	writeState(t, first.layout, state.Instances...)

	second := buildHarness(t, first.layout, first.clock, first.procs)
	if got := second.get(started.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the instance after the restart = %s, want ready", got.State)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	tree := second.savedState().Instances[0].Tree
	if len(tree) != 1 || tree[0] != child {
		t.Errorf("the tree after the take-over = %+v, want the child %+v", tree, child)
	}
}

func TestTheTreeIsBounded(t *testing.T) {
	h := newHarness(t)
	var children []proc.Identity
	for i := range maxTree + 6 {
		children = append(children, childID(31001+i))
	}
	started := readyWithChildren(t, h, children...)

	if tree := savedReady(h, started.ID).Tree; len(tree) != maxTree {
		t.Errorf("the tree holds %d processes, want %d", len(tree), maxTree)
	}
	if !strings.Contains(h.logs.String(), "limit=64") {
		t.Errorf("the log = %q, want the bound of the tree", h.logs.String())
	}

	// A record of the state file keeps the same bound, and no group.
	saved := make([]proc.Identity, maxTree+6)
	for i := range saved {
		saved[i] = proc.Identity{PID: 31001 + i, Created: int64(31001+i) + 5000, Group: testGroup}
	}
	tree := restoredTree(saved)
	if len(tree) != maxTree {
		t.Fatalf("restoredTree holds %d processes, want %d", len(tree), maxTree)
	}
	for _, id := range tree {
		if id.Group != "" {
			t.Errorf("restoredTree kept the group of %+v", id)
		}
	}
	if saved[0].Group != testGroup {
		t.Error("restoredTree changed the record it was given")
	}
}

func TestAnUnreadableTreeKeepsTheInstanceReady(t *testing.T) {
	h := newHarness(t)
	h.procs.set(func(p *fakeProcs) { p.treeErr = errors.New("the table cannot list the tree") })
	readyWithChildren(t, h, childID(31001))

	if !strings.Contains(h.logs.String(), "the fleet cannot read the process tree") {
		t.Errorf("the log = %q, want a warning about the tree", h.logs.String())
	}
	if strings.Contains(h.stateText(), `"tree"`) {
		t.Error("the state file holds a tree that could not be read")
	}
}

func TestAProcessManagerThatListsNoTreeRecordsNone(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.Procs = noTreeProcs{table: d.Procs} })
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	if strings.Contains(h.stateText(), `"tree"`) {
		t.Error("the state file holds a tree, but the process manager lists none")
	}
}

func TestAnEndedInstanceKeepsNoTree(t *testing.T) {
	h := newHarness(t)
	started := readyWithChildren(t, h, childID(31001))
	if err := h.m.Stop(h.t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if tree := h.savedState().Instances[0].Tree; len(tree) != 0 {
		t.Errorf("the tree of the ended instance = %+v, want none", tree)
	}
}

func TestANewFleetEndsTheRecordedProcesses(t *testing.T) {
	cases := []struct {
		name      string
		savedBoot string
		nowBoot   string
		grouped   bool
	}{
		{name: "no boot ID needed"},
		{name: "equal boot IDs", savedBoot: "boot-a", nowBoot: "boot-a"},
		{name: "no boot ID needed, with a group", grouped: true},
		{name: "equal boot IDs, with a group", savedBoot: "boot-a", nowBoot: "boot-a", grouped: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			c1, c2 := childID(31001), childID(31002)
			record := recordWithTree(t, layout, apitypes.InstanceReady, c1, c2)
			record.Boot = tc.savedBoot
			if tc.grouped {
				record.Process.Group = testGroup
			}
			writeState(t, layout, record)

			var changes []func(*Deps)
			if tc.grouped {
				g := &groupProcs{groupErr: proc.ErrGroupNotFound}
				changes = append(changes, withGroups(g, c1, c2))
			} else {
				changes = append(changes, adoptIDs(c1, c2))
			}
			if tc.nowBoot != "" {
				changes = append(changes, onBoot(tc.nowBoot))
			}
			h := newHarnessIn(t, layout, changes...)

			got := h.get(record.Instance.ID)
			if got.State != apitypes.InstanceStopped {
				t.Fatalf("state = %s, want stopped", got.State)
			}
			wantMessage := "The engine ended while the Spork daemon did not run. " + treeEndedNote
			if tc.grouped {
				wantMessage += " " + othersUncheckedNote
			}
			failure := wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
			if failure.Message != wantMessage {
				t.Errorf("message = %q, want %q", failure.Message, wantMessage)
			}

			if h.procs.Alive(c1) || h.procs.Alive(c2) {
				t.Error("a recorded process still runs")
			}
			childStops := 0
			for _, call := range h.procs.stops() {
				if call.id != c1 && call.id != c2 {
					continue
				}
				childStops++
				if !reflect.DeepEqual(call.opts, proc.StopOptions{}) {
					t.Errorf("stop of %+v with options %+v, want none", call.id, call.opts)
				}
			}
			if childStops != 2 {
				t.Errorf("%d stops of the recorded processes, want 2", childStops)
			}
			if tree := h.savedState().Instances[0].Tree; len(tree) != 0 {
				t.Errorf("the tree of the ended instance = %+v, want none", tree)
			}
			if names := h.instanceFolders(); len(names) != 0 {
				t.Errorf("the folder of the instances holds %q, want nothing", names)
			}
			h.untilState(h.start(nil).ID, apitypes.InstanceReady)
		})
	}
}

func TestANewFleetLeavesTheNewOwnerOfARecordedIDAlone(t *testing.T) {
	cases := []struct {
		name      string
		savedBoot string
		nowBoot   string
		noBoot    bool
	}{
		{name: "no boot ID needed"},
		{name: "equal boot IDs", savedBoot: "boot-a", nowBoot: "boot-a"},
		{name: "no boot ID can be read", noBoot: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			recorded := childID(31001)
			record := recordWithTree(t, layout, apitypes.InstanceReady, recorded)
			record.Boot = tc.savedBoot
			writeState(t, layout, record)

			// Another program has the process ID now, with another stamp.
			owner := proc.Identity{PID: recorded.PID, Created: 99999}
			changes := []func(*Deps){adoptIDs(owner)}
			switch {
			case tc.noBoot:
				changes = append(changes, noBootID)
			case tc.nowBoot != "":
				changes = append(changes, onBoot(tc.nowBoot))
			}
			h := newHarnessIn(t, layout, changes...)

			if !h.procs.Alive(owner) {
				t.Error("the new owner of the process ID does not run after the restart")
			}
			// The table records every stop it is asked for. With a proof, the
			// stop of the recorded identity meets another process and ends
			// nothing. Without a proof, the fleet asks for no stop at all.
			stopped := 0
			for _, call := range h.procs.stops() {
				if call.id == recorded {
					stopped++
				}
			}
			if tc.noBoot {
				if stopped != 0 {
					t.Errorf("%d stops of the recorded identity, want none without a proof", stopped)
				}
			} else if !strings.Contains(h.logs.String(), "another process has the ID of a recorded process") {
				t.Errorf("the log = %q, want the new owner left alone", h.logs.String())
			}
			h.untilState(h.start(nil).ID, apitypes.InstanceReady)
		})
	}
}

func TestRecordedProcessesAreLeftAloneWithoutAProof(t *testing.T) {
	cases := []struct {
		name      string
		savedBoot string
		now       string
	}{
		{name: "saved boot ID, now unreadable", savedBoot: "boot-a", now: "unreadable"},
		{name: "no saved boot ID, now a boot ID", now: "boot-a"},
		{name: "no saved boot ID, now unreadable", now: "unreadable"},
		{name: "saved boot ID, now not needed", savedBoot: "boot-a", now: "not needed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			c1, c2 := childID(31001), childID(31002)
			record := recordWithTree(t, layout, apitypes.InstanceReady, c1, c2)
			record.Boot = tc.savedBoot
			writeState(t, layout, record)

			changes := []func(*Deps){adoptIDs(c1, c2)}
			switch tc.now {
			case "unreadable":
				changes = append(changes, noBootID)
			case "boot-a":
				changes = append(changes, onBoot("boot-a"))
			}
			h := newHarnessIn(t, layout, changes...)

			if n := len(h.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if !h.procs.Alive(c1) || !h.procs.Alive(c2) {
				t.Error("a recorded process was ended without a proof")
			}
			if !strings.Contains(h.logs.String(), "without an equal boot ID") {
				t.Errorf("the log = %q, want the warning about the proof", h.logs.String())
			}
		})
	}
}

func TestARestartOfTheSystemLeavesTheRecordedProcessesAlone(t *testing.T) {
	layout := newLayout(t)
	c1, c2 := childID(31001), childID(31002)
	record := recordWithTree(t, layout, apitypes.InstanceReady, c1, c2)
	record.Boot = "boot-a"
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adoptIDs(c1, c2), onBoot("boot-b"))
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if !h.procs.Alive(c1) || !h.procs.Alive(c2) {
		t.Error("a recorded process was ended after a restart of the system")
	}

	// The restart above never reaches endTree, so the proof is asked here
	// directly: a record of boot-a on a fleet of boot-b.
	in := &instance{id: "i-direct", identity: childID(51001), boot: "boot-a", tree: []proc.Identity{c1, c2}}
	end := h.m.endTree(context.Background(), in)
	if end.ended || end.err != nil {
		t.Errorf("endTree = %+v, want nothing ended and no error", end)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("endTree made %d stops, want none across two different boot IDs", n)
	}
	if !h.procs.Alive(c1) || !h.procs.Alive(c2) {
		t.Error("endTree ended a recorded process across two different boot IDs")
	}
	if !strings.Contains(h.logs.String(), "without an equal boot ID") {
		t.Errorf("the log = %q, want the warning about the proof", h.logs.String())
	}
}

// TestARecordedProcessWithoutAProperIdentityIsDropped checks that a record
// never names the system's first process or an identity without a creation
// stamp. The load drops such an entry, and a read of the tree never records one.
func TestARecordedProcessWithoutAProperIdentityIsDropped(t *testing.T) {
	layout := newLayout(t)
	proper := childID(31003)
	improper := []proc.Identity{
		{PID: 0, Created: 5000},
		{PID: 1, Created: 5001},
		{PID: -5, Created: 5002},
		{PID: 31004, Created: 0},
	}
	record := recordWithTree(t, layout, apitypes.InstanceReady, append(improper, proper)...)
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adoptIDs(proper))
	id := record.Instance.ID
	h.m.mu.Lock()
	in := h.m.findLocked(id)
	var tree []proc.Identity
	if in != nil {
		tree = slices.Clone(in.tree)
	}
	h.m.mu.Unlock()
	if !slices.Equal(tree, []proc.Identity{proper}) {
		t.Errorf("the loaded tree = %+v, want only the proper identity %+v", tree, proper)
	}
	for _, call := range h.procs.stops() {
		if call.id != proper {
			t.Errorf("stop of %+v, want stops of the proper identity only", call.id)
		}
	}

	// A ready engine whose tree holds improper identities records the proper
	// one alone.
	h2 := newHarness(t)
	started := h2.start(nil)
	engineID := identityOf(h2, started.ID)
	for _, bad := range improper {
		h2.procs.addChild(engineID, bad)
	}
	h2.procs.addChild(engineID, proper)
	h2.untilState(started.ID, apitypes.InstanceReady)
	if got := savedReady(h2, started.ID).Tree; !slices.Equal(got, []proc.Identity{proper}) {
		t.Errorf("the recorded tree = %+v, want only the proper identity %+v", got, proper)
	}
}

func TestARecordedProcessThatCannotBeEndedKeepsThePlace(t *testing.T) {
	layout := newLayout(t)
	c1, c2 := childID(31001), childID(31002)
	record := recordWithTree(t, layout, apitypes.InstanceReady, c1, c2)
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adoptIDs(c1, c2), func(d *Deps) {
		d.Procs.(*fakeProcs).stopErrOf[c1] = errStubborn
	})
	got := h.get(record.Instance.ID)
	if got.State != apitypes.InstanceStopped {
		t.Fatalf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	if !strings.Contains(failure.Message, fmt.Sprint(c1.PID)) {
		t.Errorf("message = %q, want the PID %d of the process that did not end", failure.Message, c1.PID)
	}
	saved := h.savedState().Instances[0]
	if !saved.StopUnconfirmed {
		t.Error("the state file does not keep the unconfirmed end")
	}
	if !containsIdentity(saved.Tree, c1) {
		t.Errorf("the tree in the state file = %+v, want the process %+v", saved.Tree, c1)
	}
	_, err := h.m.Start(h.t.Context(), StartRequest{Model: demoModel})
	wantCode(t, err, apitypes.CodeBusy)

	h.procs.set(func(p *fakeProcs) { delete(p.stopErrOf, c1) })
	if err := h.m.Stop(h.t.Context(), got.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if h.procs.Alive(c1) {
		t.Error("the recorded process still runs after the stop")
	}
	if ended := h.ended(got.ID); ended.Failure != nil {
		t.Errorf("the failure after the stop = %+v, want none", ended.Failure)
	}
	h.untilState(h.start(nil).ID, apitypes.InstanceReady)
}

func TestAnUnconfirmedRecordHasItsRecordedProcessesEnded(t *testing.T) {
	layout := newLayout(t)
	c1, c2 := childID(31001), childID(31002)
	record := recordWithTree(t, layout, apitypes.InstanceStopped, c1, c2)
	record.StopUnconfirmed = true
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adoptIDs(c1, c2))
	if h.procs.Alive(c1) || h.procs.Alive(c2) {
		t.Error("a recorded process of the unconfirmed record still runs")
	}
	if h.savedState().Instances[0].StopUnconfirmed {
		t.Error("the state file keeps the mark of the unconfirmed end")
	}
}

func TestAnUnconfirmedRecordKeepsItsMarkWhileAProcessRuns(t *testing.T) {
	layout := newLayout(t)
	c1, c2 := childID(31001), childID(31002)
	record := recordWithTree(t, layout, apitypes.InstanceStopped, c1, c2)
	record.StopUnconfirmed = true
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adoptIDs(c1, c2), func(d *Deps) {
		d.Procs.(*fakeProcs).stopErrOf[c1] = errStubborn
	})
	saved := h.savedState().Instances[0]
	if !saved.StopUnconfirmed || !containsIdentity(saved.Tree, c1) {
		t.Errorf("the state file = %+v, want the mark and the tree kept", saved)
	}
}

func TestATakenOverEngineKeepsItsProcesses(t *testing.T) {
	first := newHarness(t)
	child := childID(31001)
	ready := readyWithChildren(t, first, child)

	second := first.restart()
	if got := second.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the instance after the restart = %s, want ready", got.State)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none: the first process runs", n)
	}
	if !second.procs.Alive(child) {
		t.Error("the child of the taken-over engine does not run")
	}
}

func TestAStateFileWithoutATreeLoads(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-earlier22", apitypes.InstanceReady, 51001)
	writeState(t, layout, record)
	raw, err := os.ReadFile(filepath.Join(layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"tree"`) {
		t.Fatal("the state file of the test holds a tree")
	}

	h := newHarnessIn(t, layout)
	got := h.get(record.Instance.ID)
	failure := wantFailure(t, got, apitypes.FailureEndedWhileAway, engine.ExitUnknown)
	if failure.Message != "The engine ended while the Spork daemon did not run." {
		t.Errorf("message = %q, want the message without a note", failure.Message)
	}
	entries, err := os.ReadDir(layout.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "fleet.unreadable-") {
			t.Errorf("the state file was moved aside: %s", entry.Name())
		}
	}
}
