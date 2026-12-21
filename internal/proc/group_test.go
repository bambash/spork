package proc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// testGroup is the name of the group in the fake tables. It has the form of a
// group name.
const testGroup = "spork-group-000102030405060708090a0b0c0d0e0f"

// groupFixture returns a Manager on a fake table where the group of the first
// process 10 (created at 100) exists. The first process is adopted as a
// process that this Manager started and still holds.
func groupFixture(t *testing.T) (*Manager, *fakeSystem, Identity) {
	t.Helper()
	m, sys, _ := fakeManager(t)
	sys.groups[testGroup] = true
	leader := sys.add(10, 1, 100)
	sys.set(10, func(p *fakeProc) { p.group = testGroup })
	leader.Group = testGroup
	adoptGrouped(m, leader)
	return m, sys, leader
}

// adoptGrouped makes m hold the entry of a first process of a group. The
// process never ends in these tests, so the entry is never collected.
func adoptGrouped(m *Manager, id Identity) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.children[id] = &child{id: id, done: make(chan struct{}), keep: true}
}

// addMember puts a process of the group into the table.
func addMember(sys *fakeSystem, pid, parent int, created int64) {
	sys.add(pid, parent, created)
	sys.set(pid, func(p *fakeProc) { p.group = testGroup })
}

func TestStopOfAGroupEndsWhatTheFirstProcessLeft(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	addMember(sys, 12, 11, 300)
	sys.remove(10)

	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{11, 12}) {
		t.Errorf("killed = %v; want the child and the grandchild", got)
	}
	if sys.has(Identity{PID: 11, Created: 200}) || sys.has(Identity{PID: 12, Created: 300}) {
		t.Error("a member of the group still runs after Stop")
	}
}

func TestStopOfAGroupLeavesTheNewOwnerOfTheFirstPIDAlone(t *testing.T) {
	m, sys, leader := groupFixture(t)
	// The first PID has a new owner with another stamp. It is not a member.
	sys.set(10, func(p *fakeProc) { p.created = 999; p.group = "" })
	addMember(sys, 11, 10, 200)

	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{11}) {
		t.Errorf("killed = %v; want only the member 11", got)
	}
	if !sys.has(Identity{PID: 10, Created: 999}) {
		t.Error("the new owner of the first PID was ended")
	}
}

func TestStopOfAGroupLeavesAMemberOlderThanTheFirstProcessAlone(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 1, 50) // created before the first process at 100
	sys.remove(10)

	err := m.Stop(context.Background(), leader, StopOptions{})
	var left groupLeftError
	if !errors.As(err, &left) || left.count != 1 {
		t.Fatalf("Stop = %v; want a groupLeftError with count 1", err)
	}
	if got := sys.killedPIDs(); len(got) != 0 {
		t.Errorf("killed = %v; want no end for the older member", got)
	}
}

func TestStopOfAGroupReportsTheProcessesThatAreLeft(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.set(11, func(p *fakeProc) { p.killErr = errors.New("the system refused the end") })
	sys.remove(10)

	err := m.Stop(context.Background(), leader, StopOptions{})
	if err == nil {
		t.Fatal("Stop = nil; want the processes that are left")
	}
	if !strings.Contains(err.Error(), "1 processes of the group still run") ||
		!strings.Contains(err.Error(), "the system refused the end") {
		t.Errorf("Stop = %q; want the count and the cause", err)
	}
}

func TestStopOfAGroupThatCannotBeFoundSaysSo(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)
	delete(sys.groups, testGroup)

	err := m.Stop(context.Background(), leader, StopOptions{})
	if !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("Stop = %v; want ErrGroupNotFound", err)
	}
	if got := sys.killedPIDs(); len(got) != 0 {
		t.Errorf("killed = %v; want none", got)
	}
}

func TestStopOfAGroupWithoutAHeldLeaderSaysSo(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)
	m.mu.Lock()
	delete(m.children, leader)
	m.mu.Unlock()

	if err := m.Stop(context.Background(), leader, StopOptions{}); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("Stop = %v; want ErrGroupNotFound, because nothing holds the first process", err)
	}
	if got := sys.killedPIDs(); len(got) != 0 {
		t.Errorf("killed = %v; want none", got)
	}
}

func TestStopOfAGroupNeverEndsTheCallingProcess(t *testing.T) {
	m, sys, leader := groupFixture(t)
	sys.selfPID = 11
	addMember(sys, 11, 10, 200)
	addMember(sys, 12, 10, 300)
	sys.remove(10)

	err := m.Stop(context.Background(), leader, StopOptions{})
	var left groupLeftError
	if !errors.As(err, &left) {
		t.Fatalf("Stop = %v; want the calling process reported as left", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{12}) {
		t.Errorf("killed = %v; want only 12, never the calling process", got)
	}
}

func TestStopOfAGroupRefusesANameOfAnotherForm(t *testing.T) {
	for _, name := range []string{`Global\spork-group-000102030405060708090a0b0c0d0e0f`, "spork-group-x", "other"} {
		m, sys, leader := groupFixture(t)
		addMember(sys, 11, 10, 200)
		sys.remove(10)
		leader.Group = name

		if err := m.Stop(context.Background(), leader, StopOptions{}); err == nil {
			t.Errorf("Stop with the name %q = nil; want an error", name)
		}
		if sys.openedGroup != 0 {
			t.Errorf("name %q: the system was asked to open a group %d times; want none", name, sys.openedGroup)
		}
		if got := sys.killedPIDs(); len(got) != 0 {
			t.Errorf("name %q: killed = %v; want none", name, got)
		}
	}
}

func TestStopOfAGroupLeavesAListedProcessThatIsNotAMember(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	// 13 is listed, but it is not in the group: a stale ID.
	sys.add(13, 1, 400)
	sys.extraListed = []int{13}
	sys.remove(10)

	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{11}) {
		t.Errorf("killed = %v; want only the member 11", got)
	}
}

func TestStopOfAGroupThatWillNotEmptyIsReportedAndASecondStopTriesAgain(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.set(11, func(p *fakeProc) { p.deaf = true })
	sys.remove(10)

	if err := m.Stop(context.Background(), leader, StopOptions{}); err == nil {
		t.Fatal("first Stop = nil; want the deaf member reported")
	}
	sys.set(11, func(p *fakeProc) { p.deaf = false })
	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("second Stop = %v; want nil", err)
	}
	if sys.has(Identity{PID: 11, Created: 200}) {
		t.Error("the member still runs after the second Stop")
	}
}

func TestWaitHoldsTheGroupOfAnIdentityThatThisManagerDidNotStart(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.groups[testGroup] = true
	id := Identity{PID: 10, Created: 100, Group: testGroup}

	if _, _, err := m.Wait(context.Background(), id); err != nil {
		t.Fatalf("Wait = %v", err)
	}
	if len(sys.holds) != 1 || sys.holds[0] != testGroup {
		t.Errorf("holds = %v; want the group name once", sys.holds)
	}
}

func TestAGroupNameOfAnotherFormIsNotHeldByWait(t *testing.T) {
	m, sys, _ := fakeManager(t)
	id := Identity{PID: 10, Created: 100, Group: `Global\x`}
	if _, _, err := m.Wait(context.Background(), id); err != nil {
		t.Fatalf("Wait = %v", err)
	}
	if len(sys.holds) != 0 {
		t.Errorf("holds = %v; want no call for a name of another form", sys.holds)
	}
}

func TestIdentityWithAGroupKeepsItsValueInJSON(t *testing.T) {
	id := Identity{PID: 10, Created: 1 << 60, Group: testGroup}
	saved, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	var back Identity
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatal(err)
	}
	if back != id {
		t.Errorf("round trip = %+v; want %+v", back, id)
	}
	plain := Identity{PID: 10, Created: 1 << 60}
	if !id.Same(plain) || !plain.Same(id) {
		t.Error("Same ignores the group; it must compare the PID and the stamp only")
	}
	if id == plain {
		t.Error("== compares the group; an identity with a group is not equal to one without")
	}
}

func TestAnIdentityWithoutAGroupIsSavedAsBefore(t *testing.T) {
	saved, err := json.Marshal(Identity{PID: 10, Created: 5})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "group") {
		t.Errorf("saved = %s; an identity without a group has no group field", saved)
	}
}

func TestNewGroupNameIsOfTheFormAndFromTheSource(t *testing.T) {
	src := bytes.NewReader([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	name, err := newGroupName(src)
	if err != nil {
		t.Fatalf("newGroupName = %v", err)
	}
	if name != testGroup {
		t.Errorf("name = %q; want %q", name, testGroup)
	}
	if _, err := newGroupName(bytes.NewReader([]byte{1, 2})); err == nil {
		t.Error("a short source gives a name; want an error")
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestAListedIDThatIsReusedBeforeTheOpenIsNotEnded checks the proof on the
// handle: a process ID that was listed for the group, and that goes to another
// process before it is opened, is not a member of the group, and it is left
// alone.
func TestAListedIDThatIsReusedBeforeTheOpenIsNotEnded(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)

	g, err := sys.openGroup(testGroup, leader, true)
	if err != nil {
		t.Fatalf("openGroup = %v", err)
	}
	defer g.close()
	pids, err := g.members()
	if err != nil || !equalInts(pids, []int{11}) {
		t.Fatalf("members = %v, %v; want 11", pids, err)
	}
	// The ID goes to a process outside the group before the open.
	sys.remove(11)
	sys.add(11, 1, 500)

	outcome, err := m.endMember(context.Background(), g, leader, 11)
	if err != nil || outcome != memberGone {
		t.Fatalf("endMember = %v, %v; want memberGone and no error", outcome, err)
	}
	if got := sys.killedPIDs(); len(got) != 0 {
		t.Errorf("killed = %v; want none", got)
	}
}

// logBuffer collects the messages of a Manager.
type logBuffer struct {
	bytes.Buffer
}

// TestStopWithABadGroupNameStopsTheFirstProcessAndOpensNoGroup checks that a
// damaged group name does not keep a running first process alive: the tree is
// stopped by the proof of the identity, and no job is opened by the name.
func TestStopWithABadGroupNameStopsTheFirstProcessAndOpensNoGroup(t *testing.T) {
	clk := newFakeClock()
	sys := newFakeSystem(clk)
	var logs logBuffer
	m := newManager(sys, clk, slog.New(slog.NewTextHandler(&logs, nil)))
	leader := sys.add(10, 1, 100)
	adoptGrouped(m, leader)
	leader.Group = `Global\spork-group-000102030405060708090a0b0c0d0e0f`
	sys.set(10, func(p *fakeProc) { p.group = testGroup })
	sys.groups[testGroup] = true
	// 11 is a member of the group, not a child of the first process.
	addMember(sys, 11, 1, 200)

	err := m.Stop(context.Background(), leader, StopOptions{})
	if !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("Stop = %v; want ErrGroupNotFound", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{10}) {
		t.Errorf("killed = %v; want the first process 10, and no member", got)
	}
	if sys.openedGroup != 0 {
		t.Errorf("the system opened a group %d times; want none for a bad name", sys.openedGroup)
	}
	if n := strings.Count(logs.String(), "not of the form of a spork group"); n != 1 {
		t.Errorf("the warning was logged %d times; want once. Log:\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), "Global") {
		t.Error("the log holds the group name")
	}
}

// TestAGroupCollectedBeforeTheEvictionReleasesItsHold checks that the eviction
// of a child closes the hold of its group name and forgets the child.
func TestAGroupCollectedBeforeTheEvictionReleasesItsHold(t *testing.T) {
	m, _, _ := fakeManager(t)
	id := Identity{PID: 10, Created: 100, Group: testGroup}
	done := make(chan struct{})
	close(done)
	m.children[id] = &child{id: id, done: done}
	hold := &recordingCloser{}
	m.holds[testGroup] = hold

	m.mu.Lock()
	m.evictLocked(id)
	m.mu.Unlock()

	if !hold.closed {
		t.Error("the hold of the group name was not closed")
	}
	if _, ok := m.holds[testGroup]; ok {
		t.Error("the hold is still in the map")
	}
	if m.children[id] != nil {
		t.Error("the child is still in the map")
	}
}

type recordingCloser struct{ closed bool }

func (r *recordingCloser) Close() error {
	r.closed = true
	return nil
}

// TestAStopWithACancelledContextReturnsAndReportsNotProven checks that a stop
// whose context has ended returns at once, and reports that the group is not
// proven empty.
func TestAStopWithACancelledContextReturnsAndReportsNotProven(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.set(11, func(p *fakeProc) { p.deaf = true })
	sys.remove(10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := m.Stop(ctx, leader, StopOptions{})
	var left groupLeftError
	if !errors.As(err, &left) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Stop = %v; want a groupLeftError with the cancelled context", err)
	}
	if left.count != 1 {
		t.Errorf("count = %d; want 1", left.count)
	}
}

// TestTwoStopsOfOneGroupAtOnceEndItsMembers checks that two stops that run at
// the same time both return nil, and end the member once.
func TestTwoStopsOfOneGroupAtOnceEndItsMembers(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)

	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- m.Stop(context.Background(), leader, StopOptions{}) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("concurrent Stop = %v; want nil", err)
		}
	}
	if sys.has(Identity{PID: 11, Created: 200}) {
		t.Error("the member still runs")
	}
}

// TestAMemberThatStartsAChildIsEndedByTheNextRound checks that a child that a
// member starts during the stop is ended in a later round, within the bound.
func TestAMemberThatStartsAChildIsEndedByTheNextRound(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)
	started := false
	sys.afterKill = func() {
		if started {
			return
		}
		started = true
		addMember(sys, 14, 11, 400)
	}

	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	if got := sys.killedPIDs(); !equalInts(got, []int{11, 14}) {
		t.Errorf("killed = %v; want the member and the child it started", got)
	}
}

// TestARepeatedStopAfterTheGroupWasEmptiedReturnsNil checks that a stop of an
// identity whose group was proven empty returns nil, and asks the system for
// nothing.
func TestARepeatedStopAfterTheGroupWasEmptiedReturnsNil(t *testing.T) {
	m, sys, leader := groupFixture(t)
	addMember(sys, 11, 10, 200)
	sys.remove(10)

	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("first Stop = %v", err)
	}
	opened := sys.openedGroup
	if err := m.Stop(context.Background(), leader, StopOptions{}); err != nil {
		t.Fatalf("repeated Stop = %v; want nil", err)
	}
	if sys.openedGroup != opened {
		t.Errorf("the repeated stop opened the group again")
	}
}
