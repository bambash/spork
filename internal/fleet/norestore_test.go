package fleet

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// With NoRestore the fleet starts empty: it reads no state file, it neither
// takes over nor stops the engine that the file names, and it leaves the
// folder of the instance and the state file as they are.
func TestNoRestoreLeavesTheSavedFleetAlone(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)
	state := first.stateText()
	folders := first.instanceFolders()
	asked := first.procs.questions()

	second := first.restart(func(d *Deps) { d.NoRestore = true })
	if list := second.m.List(); len(list) != 0 {
		t.Errorf("the fleet holds %+v, want nothing", list)
	}
	if _, ok := second.m.Get(ready.ID); ok {
		t.Errorf("the fleet knows the instance %s of the state file", ready.ID)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
	if second.procs.running() != 1 {
		t.Error("the engine of the state file does not run")
	}
	if n := second.procs.questions(); n != asked {
		t.Errorf("the fleet asked the port %d times, want no question", n-asked)
	}
	if len(second.m.Serving()) != 0 {
		t.Error("the fleet serves the engine of the state file")
	}
	second.close()
	if got := second.stateText(); got != state {
		t.Errorf("the state file changed:\n%s\nwant\n%s", got, state)
	}
	if got := second.instanceFolders(); !slices.Equal(got, folders) {
		t.Errorf("the folder of the instances holds %q, want %q", got, folders)
	}
}

// With NoRestore the content of a state file that can be read is not used, but
// a change of the fleet saves it: the save is not refused, and the file holds
// the new state.
func TestNoRestoreSavesOverAReadableStateFile(t *testing.T) {
	first := newHarness(t)
	readyThenClosed(first)

	second := first.restart(func(d *Deps) { d.NoRestore = true })
	started := second.start(nil)
	second.close()
	saved := second.savedState()
	if len(saved.Instances) != 1 || saved.Instances[0].Instance.ID != started.ID {
		t.Errorf("the state file holds %+v after the change, want only the new instance %s", saved.Instances, started.ID)
	}
}

// With NoRestore a state file that exists and cannot be read still refuses the
// start, and the file stays as it is. The read is the same as without NoRestore.
func TestNoRestoreRefusesAStateFileThatCannotBeRead(t *testing.T) {
	h, deps, before, _ := unreadableFleet(t)
	deps.NoRestore = true

	m, err := New(deps)
	if m != nil {
		t.Error("New returned a fleet for a state file that cannot be read")
	}
	if !errors.Is(err, ErrStateNotRead) {
		t.Fatalf("New error = %v, want ErrStateNotRead", err)
	}
	if after, err := os.ReadFile(h.statePath()); err != nil || string(after) != string(before) {
		t.Errorf("the state file = %q, %v; want it unchanged", after, err)
	}
}
