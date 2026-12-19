package proc

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

// pidsOf returns the process IDs of ids, in the same order.
func pidsOf(ids []Identity) []int {
	pids := make([]int, len(ids))
	for i, id := range ids {
		pids[i] = id.PID
	}
	return pids
}

func TestAliveNeedsTheIDAndTheStamp(t *testing.T) {
	m, sys, _ := fakeManager(t)
	id := sys.add(100, 1, 5000)

	tests := []struct {
		name string
		id   Identity
		want bool
	}{
		{"the process", id, true},
		{"the same ID with a later stamp", Identity{PID: 100, Created: 5001}, false},
		{"the same ID with an earlier stamp", Identity{PID: 100, Created: 4999}, false},
		{"the same ID with no stamp", Identity{PID: 100}, false},
		{"the same stamp with another ID", Identity{PID: 101, Created: 5000}, false},
		{"the zero value", Identity{}, false},
		{"a negative ID", Identity{PID: -100, Created: 5000}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.Alive(tt.id); got != tt.want {
				t.Errorf("Alive(%+v) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}

	sys.remove(100)
	if m.Alive(id) {
		t.Error("Alive = true for a process that has ended")
	}
}

func TestSelfIsTheIdentityOfTheCallingProcess(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.selfPID = 300
	want := sys.add(300, 1, 7000)
	sys.add(310, 300, 7100)

	got, err := m.Self()
	if err != nil {
		t.Fatalf("Self: %v", err)
	}
	if got != want {
		t.Errorf("Self = %+v, want %+v", got, want)
	}
	if !m.Alive(got) {
		t.Error("Alive = false for the identity of the calling process")
	}
	if sys.snapshots != 0 || len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Self did more than one look: %d snapshots, asked %v, ended %v, ended the groups %v",
			sys.snapshots, sys.asked, sys.killed, sys.groupKilled)
	}
}

// An identity without a creation stamp from the system would name no
// process, or the wrong one. Self gives none.
func TestSelfReportsThatTheSystemGivesNoStamp(t *testing.T) {
	tests := []struct {
		name    string
		lookErr error
	}{
		{"the system cannot say", errShortage},
		{"the system refuses the look", errRefused},
		{"the table has no such process", errGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, sys, _ := fakeManager(t)
			sys.selfPID = 300
			// A look at an ID that the table does not hold gives errGone.
			if !errors.Is(tt.lookErr, errGone) {
				sys.add(300, 1, 7000)
				sys.set(300, func(p *fakeProc) { p.lookErr = tt.lookErr })
			}

			got, err := m.Self()
			if !errors.Is(err, tt.lookErr) {
				t.Errorf("Self: error = %v, want %v", err, tt.lookErr)
			}
			if got != (Identity{}) {
				t.Errorf("Self = %+v together with an error, want the zero value", got)
			}
		})
	}
}

// A process is gone only when the system says so.
func TestAliveCountsAProcessAsRunningWhenTheSystemCannotSay(t *testing.T) {
	m, sys, _ := fakeManager(t)
	id := sys.add(100, 1, 5000)
	sys.set(100, func(p *fakeProc) { p.lookErr = errShortage })

	// The system gives no creation stamp, so it cannot rule out any stamp.
	for _, unseen := range []Identity{id, {PID: 100, Created: 4999}} {
		if !m.Alive(unseen) {
			t.Errorf("Alive(%+v) = false, but nothing says that the process is gone", unseen)
		}
	}
	if m.Alive(Identity{PID: 300, Created: 5000}) {
		t.Error("Alive = true for an ID that no process has")
	}

	sys.remove(100)
	if m.Alive(id) {
		t.Error("Alive = true for a process that the system reports as gone")
	}
}

// The caller can always look at a process that Start made. So a process that
// refuses the look is another process, and a saved identity with its ID
// names a process that has ended.
func TestAliveIsFalseForAnIDOfAProcessThatRefusesALook(t *testing.T) {
	m, sys, _ := fakeManager(t)
	// The ID belongs to a process of someone else, such as a service.
	stranger := sys.add(100, 1, 9000)
	sys.set(100, func(p *fakeProc) { p.lookErr = errRefused })

	// No creation stamp makes such a process ours, not even its own.
	for _, saved := range []Identity{{PID: 100, Created: 5000}, {PID: 100}, stranger} {
		if m.Alive(saved) {
			t.Errorf("Alive(%+v) = true for the ID of a process that refuses a look", saved)
		}
	}
	if !sys.has(stranger) {
		t.Error("the process that refuses a look is gone from the table")
	}
}

func TestTreeReportsThatTheSystemCannotSayWhetherTheRootRuns(t *testing.T) {
	m, sys, _ := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	sys.set(100, func(p *fakeProc) { p.lookErr = errShortage })

	tree, err := m.Tree(root)
	if !errors.Is(err, errShortage) {
		t.Errorf("Tree: error = %v, want it to wrap %q", err, errShortage)
	}
	if len(tree) != 0 {
		t.Errorf("Tree = %v together with an error, want no processes", tree)
	}
}

// The process of the identity has ended, and its ID belongs to a process
// that refuses a look. That process and what it started are no tree of ours.
func TestTreeOfAnIDOfAProcessThatRefusesALookIsEmpty(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.add(100, 1, 9000)
	sys.add(101, 100, 9010)
	sys.set(100, func(p *fakeProc) { p.lookErr = errRefused })

	for _, saved := range []Identity{{PID: 100, Created: 10}, {PID: 100, Created: 9000}} {
		tree, err := m.Tree(saved)
		if err != nil || len(tree) != 0 {
			t.Errorf("Tree(%+v) = %v, %v; want no processes and no error", saved, tree, err)
		}
	}
}

// The tree holds only processes whose identity the system has confirmed. A
// process that started under a parent without a confirmed identity is not in
// the tree either.
func TestTreeLeavesOutAProcessWithoutAConfirmedIdentity(t *testing.T) {
	for _, lookErr := range []error{errShortage, errRefused} {
		m, sys, _ := fakeManager(t)
		root := sys.add(100, 1, 10)
		unseen := sys.add(101, 100, 20)
		sys.add(102, 101, 30)
		sys.add(103, 100, 40)
		sys.set(101, func(p *fakeProc) { p.lookErr = lookErr })

		tree, err := m.Tree(root)
		if err != nil {
			t.Fatalf("the look fails with %q: Tree: %v", lookErr, err)
		}
		if got, want := pidsOf(tree), []int{100, 103}; !slices.Equal(got, want) {
			t.Errorf("the look fails with %q: Tree = %v, want %v", lookErr, got, want)
		}

		// A look that failed confirms nothing, so it gives no descendants.
		found, err := m.descendants([]Identity{unseen})
		if err != nil || len(found) != 0 {
			t.Errorf("the look fails with %q: descendants of the process = %v, %v; want none", lookErr, found, err)
		}
	}
}

func TestTreeListsParentsBeforeTheProcessesTheyStarted(t *testing.T) {
	m, sys, _ := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(104, 100, 20)
	sys.add(102, 100, 30)
	sys.add(103, 104, 40)
	sys.add(101, 103, 50)
	// Processes that do not descend from the root.
	sys.add(50, 1, 5)
	sys.add(200, 50, 60)
	sys.add(201, 200, 70)

	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if got, want := pidsOf(tree), []int{100, 102, 104, 103, 101}; !slices.Equal(got, want) {
		t.Errorf("Tree = %v, want %v", got, want)
	}
	for _, id := range tree {
		if !sys.has(id) {
			t.Errorf("Tree gave %+v, which is not a process of the table", id)
		}
	}

	// The tree of a process in the middle starts there.
	middle, _ := find(tree, 104)
	tree, err = m.Tree(middle)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if got, want := pidsOf(tree), []int{104, 103, 101}; !slices.Equal(got, want) {
		t.Errorf("Tree of the middle process = %v, want %v", got, want)
	}
}

func TestTreeOfAProcessThatIsNotOursIsEmpty(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.add(100, 1, 10)
	sys.add(101, 100, 20)

	for _, id := range []Identity{
		{PID: 100, Created: 11},
		{PID: 100},
		{PID: 300, Created: 10},
		{},
	} {
		tree, err := m.Tree(id)
		if err != nil || len(tree) != 0 {
			t.Errorf("Tree(%+v) = %v, %v; want no processes", id, tree, err)
		}
	}
	if sys.snapshots != 0 {
		t.Errorf("Tree read the process table %d times for processes that do not run", sys.snapshots)
	}
}

// A system that does not update the parent ID of a process lists an old
// process as the child of whatever process got the ID of its parent later.
func TestTreeLeavesOutAProcessOlderThanItsParent(t *testing.T) {
	m, sys, _ := fakeManager(t)
	// Process 100 is new. Its ID belonged to the parent of 101 before.
	root := sys.add(100, 1, 500)
	sys.add(101, 100, 400)
	// 102 descends from 101, so it is not in the tree either.
	sys.add(102, 101, 600)
	// A real child, and one made in the same tick of the clock as the root.
	sys.add(103, 100, 501)
	sys.add(104, 100, 500)

	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if got, want := pidsOf(tree), []int{100, 103, 104}; !slices.Equal(got, want) {
		t.Errorf("Tree = %v, want %v", got, want)
	}
}

func TestTreeLeavesOutAnIDThatChangedHandsDuringTheLook(t *testing.T) {
	tests := []struct {
		name string
		// change runs between the two snapshots of the table.
		change func(sys *fakeSystem)
		want   []int
	}{
		{
			name: "the ID went to a process outside the tree",
			change: func(sys *fakeSystem) {
				sys.remove(101)
				sys.add(101, 1, 900)
			},
			want: []int{100, 102},
		},
		{
			name: "the ID went to another process with the same parent ID",
			change: func(sys *fakeSystem) {
				sys.remove(101)
				sys.add(101, 100, 900)
			},
			// This look cannot tell which process the first snapshot saw.
			// The next look finds the new process.
			want: []int{100, 102},
		},
		{
			name: "the process ended",
			change: func(sys *fakeSystem) {
				sys.remove(101)
			},
			want: []int{100, 102},
		},
		{
			name: "the root ended",
			change: func(sys *fakeSystem) {
				sys.remove(100)
			},
			// Nothing links the processes to the root any more.
			want: []int{100},
		},
		{
			name: "the ID of the root went to another process",
			change: func(sys *fakeSystem) {
				sys.remove(100)
				sys.add(100, 1, 900)
			},
			want: []int{100},
		},
		{
			name: "nothing changed",
			change: func(*fakeSystem) {
			},
			want: []int{100, 101, 102, 103},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, sys, _ := fakeManager(t)
			root := sys.add(100, 1, 10)
			sys.add(101, 100, 20)
			sys.add(102, 100, 30)
			sys.add(103, 101, 40)
			sys.beforeSnapshot = func(n int) {
				if n == 2 {
					tt.change(sys)
				}
			}

			tree, err := m.Tree(root)
			if err != nil {
				t.Fatalf("Tree: %v", err)
			}
			if got := pidsOf(tree); !slices.Equal(got, tt.want) {
				t.Errorf("Tree = %v, want %v", got, tt.want)
			}
			if len(tree) > 0 && tree[0] != root {
				t.Errorf("Tree starts with %+v, want the root %+v", tree[0], root)
			}
		})
	}
}

func TestTreeEndsWhenTheParentLinksFormACircle(t *testing.T) {
	m, sys, _ := fakeManager(t)
	// Reused IDs can make each of two processes the parent of the other.
	root := sys.add(100, 101, 10)
	sys.add(101, 100, 20)
	sys.add(102, 102, 30)

	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if got, want := pidsOf(tree), []int{100, 101}; !slices.Equal(got, want) {
		t.Errorf("Tree = %v, want %v", got, want)
	}
}

func TestTreeReportsThatTheTableCannotBeRead(t *testing.T) {
	m, sys, _ := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	sys.listErr = errors.New("the table is closed")

	tree, err := m.Tree(root)
	if !errors.Is(err, sys.listErr) {
		t.Errorf("Tree: error = %v, want it to wrap %q", err, sys.listErr)
	}
	if len(tree) != 0 {
		t.Errorf("Tree = %v together with an error, want no processes", tree)
	}
}

func TestProcessesListsEveryProcessItCanLookAt(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.addNamed(100, 1, 10, "engine.exe")
	sys.addNamed(101, 100, 20, "engine-worker.exe")
	// The parent of this process has ended.
	sys.addNamed(50, 7, 5, "other.exe")
	// The system does not let the caller look at this process.
	sys.addNamed(60, 1, 6, "service.exe")
	sys.set(60, func(p *fakeProc) { p.lookErr = errRefused })
	// The system cannot say what this process is.
	sys.addNamed(70, 1, 7, "unseen.exe")
	sys.set(70, func(p *fakeProc) { p.lookErr = errShortage })

	got, err := m.Processes()
	if err != nil {
		t.Fatalf("Processes: %v", err)
	}
	want := []Info{
		{ID: Identity{PID: 50, Created: 5}, ParentPID: 7, Name: "other.exe"},
		{ID: Identity{PID: 100, Created: 10}, ParentPID: 1, Name: "engine.exe"},
		{ID: Identity{PID: 101, Created: 20}, ParentPID: 100, Name: "engine-worker.exe"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Processes = %+v, want %+v", got, want)
	}
	if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Processes touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
	}
}

// A row of the table and a creation stamp come from two reads. Processes
// must not join the row of one process with the stamp of another.
func TestProcessesLeavesOutWhatChangedDuringTheCall(t *testing.T) {
	end := func(sys *fakeSystem) { sys.remove(101) }
	newOwner := func(sys *fakeSystem) {
		sys.remove(101)
		sys.addNamed(101, 1, 900, "newcomer.exe")
	}
	tests := []struct {
		name string
		// betweenSnapshots runs between the two snapshots of the table.
		betweenSnapshots func(sys *fakeSystem)
		// afterSnapshots runs after the second snapshot, before the last
		// look at process 101.
		afterSnapshots func(sys *fakeSystem)
		want           []int
	}{
		{name: "nothing changed", want: []int{100, 101, 102}},
		{name: "a process ended between the snapshots", betweenSnapshots: end, want: []int{100, 102}},
		{name: "a process ended after the snapshots", afterSnapshots: end, want: []int{100, 102}},
		{name: "an ID changed hands between the snapshots", betweenSnapshots: newOwner, want: []int{100, 102}},
		{name: "an ID changed hands after the snapshots", afterSnapshots: newOwner, want: []int{100, 102}},
		{
			// The next call lists it.
			name:             "a process started between the snapshots",
			betweenSnapshots: func(sys *fakeSystem) { sys.addNamed(103, 100, 40, "late.exe") },
			want:             []int{100, 101, 102},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, sys, _ := fakeManager(t)
			sys.addNamed(100, 1, 10, "engine.exe")
			sys.addNamed(101, 100, 20, "engine-worker.exe")
			sys.addNamed(102, 100, 30, "engine-worker.exe")
			sys.beforeSnapshot = func(n int) {
				if n == 2 && tt.betweenSnapshots != nil {
					tt.betweenSnapshots(sys)
				}
			}
			looks := 0
			sys.beforeLook = func(pid int) {
				if pid != 101 {
					return
				}
				// The second look at a process comes after the second
				// snapshot.
				if looks++; looks == 2 && tt.afterSnapshots != nil {
					tt.afterSnapshots(sys)
				}
			}

			infos, err := m.Processes()
			if err != nil {
				t.Fatalf("Processes: %v", err)
			}
			var got []int
			for _, info := range infos {
				got = append(got, info.ID.PID)
				if info.Name == "newcomer.exe" || info.ID.Created == 900 {
					t.Errorf("Processes lists %+v, which it saw in one of its two looks only", info)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Processes lists the IDs %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProcessesReportsThatTheTableCannotBeRead(t *testing.T) {
	for _, failing := range []int{1, 2} {
		m, sys, _ := fakeManager(t)
		sys.add(100, 1, 10)
		broken := errors.New("the table is closed")
		sys.beforeSnapshot = func(n int) {
			if n == failing {
				sys.listErr = broken
			}
		}

		infos, err := m.Processes()
		if !errors.Is(err, broken) {
			t.Errorf("snapshot %d fails: error = %v, want it to wrap %q", failing, err, broken)
		}
		if len(infos) != 0 {
			t.Errorf("snapshot %d fails: Processes = %+v together with an error", failing, infos)
		}
	}
}

// Info is what the package tells about processes that Spork did not start. A
// new field needs a decision: a command line or an environment can hold a
// secret.
func TestInfoHoldsTheIdentityTheParentAndTheName(t *testing.T) {
	typ := reflect.TypeFor[Info]()
	var got []string
	for i := range typ.NumField() {
		got = append(got, typ.Field(i).Name)
	}
	if want := []string{"ID", "ParentPID", "Name"}; !slices.Equal(got, want) {
		t.Errorf("fields of Info = %v, want %v", got, want)
	}
}
