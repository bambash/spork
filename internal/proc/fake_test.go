package proc

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"
)

// errShortage stands for an error of a look that says nothing about the
// process: the system could not look, for example for want of a handle.
var errShortage = errors.New("the system has no handle left")

// fakeClock is a clock that a test owns. A sleep takes no real time: it
// moves the clock forward and then runs the events that are due.
type fakeClock struct {
	mu     sync.Mutex
	time   time.Time
	events []fakeEvent
}

type fakeEvent struct {
	at  time.Time
	run func()
}

func newFakeClock() *fakeClock {
	return &fakeClock{time: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.time
}

func (c *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.time = c.time.Add(d)
	now := c.time
	var due []fakeEvent
	c.events = slices.DeleteFunc(c.events, func(e fakeEvent) bool {
		if e.at.After(now) {
			return false
		}
		due = append(due, e)
		return true
	})
	c.mu.Unlock()
	for _, e := range due {
		e.run()
	}
	return ctx.Err()
}

// after runs fn when the clock has moved forward by d.
func (c *fakeClock) after(d time.Duration, fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, fakeEvent{at: c.time.Add(d), run: fn})
}

// fakeProc is a process in the table of a fakeSystem.
type fakeProc struct {
	parent  int
	created int64
	// name is the program name of the process.
	name string
	// lookErr is the error of a look at the process. The process is in the
	// table all the same. errRefused makes a process that the system does
	// not let the caller look at. Any other error means that the system
	// cannot say whether the process runs.
	lookErr error
	// leaves is how long after a stop request the process ends by itself.
	// Zero means that it ignores the request.
	leaves time.Duration
	// killErr is the error of an attempt to end the process. A process
	// with such an error stays.
	killErr error
	// deaf is set for a process that stays although the system took the
	// order to end it.
	deaf bool
	// group is the name of the group that the process is a member of.
	group string
}

// fakeSystem is a process table that a test fills. It records what the code
// under test did to the processes.
type fakeSystem struct {
	mu    sync.Mutex
	clock *fakeClock
	procs map[int]*fakeProc
	// selfPID is the ID of the calling process in this table.
	selfPID int
	// askErr is the error of the stop request.
	askErr error
	// listErr is the error of a snapshot of the table.
	listErr error
	// beforeSnapshot runs before each snapshot of the table, with the
	// number of the snapshot, from 1. A test uses it to change the table
	// between two snapshots.
	beforeSnapshot func(n int)
	// beforeLook runs before each look at a process, with the process ID.
	// A test uses it to change the table between two looks.
	beforeLook func(pid int)

	// groups holds the group names that the system still has.
	groups map[string]bool
	// extraListed holds IDs that the member list of a group adds to the
	// processes of the group, as a stale ID would.
	extraListed []int

	snapshots   int
	asked       []Identity
	helpers     [][]string
	killed      []Identity
	groupKilled []Identity
	openedGroup int
	holds       []string
	// afterKill runs after each end of a group member, outside the lock. A
	// test uses it to start a process while the group is being stopped.
	afterKill func()
}

func newFakeSystem(clk *fakeClock) *fakeSystem {
	return &fakeSystem{clock: clk, procs: make(map[int]*fakeProc), selfPID: 1, groups: make(map[string]bool)}
}

// openGroup opens the fake group of the name. The group is reached only when
// the test holds the leader and the system still has the name.
func (s *fakeSystem) openGroup(name string, leader Identity, held bool) (groupHandle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openedGroup++
	if !held || !s.groups[name] {
		return nil, errGroupGone
	}
	return fakeGroup{sys: s, name: name}, nil
}

// holdGroup records the call. The name stays in use while it is in groups.
func (s *fakeSystem) holdGroup(name string) (io.Closer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds = append(s.holds, name)
	if !s.groups[name] {
		return nil, nil
	}
	return nopCloser{}, nil
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

// fakeGroup is a group of the fake table: its members are the processes with
// the group name.
type fakeGroup struct {
	sys  *fakeSystem
	name string
}

func (g fakeGroup) members() ([]int, error) {
	g.sys.mu.Lock()
	defer g.sys.mu.Unlock()
	var pids []int
	for pid, p := range g.sys.procs {
		if p.group == g.name {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	return append(pids, g.sys.extraListed...), nil
}

func (g fakeGroup) open(pid int) (groupMember, error) {
	g.sys.mu.Lock()
	defer g.sys.mu.Unlock()
	p, ok := g.sys.procs[pid]
	if !ok {
		return nil, errGone
	}
	if errors.Is(p.lookErr, errRefused) {
		return nil, errRefused
	}
	return fakeMember{sys: g.sys, pid: pid, stamp: p.created, group: g.name}, nil
}

func (g fakeGroup) active() (int, error) {
	g.sys.mu.Lock()
	defer g.sys.mu.Unlock()
	n := 0
	for _, p := range g.sys.procs {
		if p.group == g.name {
			n++
		}
	}
	return n, nil
}

func (fakeGroup) close() {}

// fakeMember reads the table on each call, as a handle would see the process
// it holds: the stamp of the open, and the group of the process now.
type fakeMember struct {
	sys   *fakeSystem
	pid   int
	stamp int64
	group string
}

func (m fakeMember) lookup() (*fakeProc, bool) {
	m.sys.mu.Lock()
	defer m.sys.mu.Unlock()
	p, ok := m.sys.procs[m.pid]
	if !ok || p.created != m.stamp {
		return nil, false
	}
	return p, true
}

func (m fakeMember) created() (int64, error) {
	if _, ok := m.lookup(); !ok {
		return 0, errGone
	}
	return m.stamp, nil
}

func (m fakeMember) inGroup() (bool, error) {
	p, ok := m.lookup()
	return ok && p.group == m.group, nil
}

func (m fakeMember) ended() (bool, error) {
	_, ok := m.lookup()
	return !ok, nil
}

func (m fakeMember) terminate() error {
	err := m.sys.kill(Identity{PID: m.pid, Created: m.stamp})
	if hook := m.sys.afterKill; hook != nil {
		hook()
	}
	return err
}

func (fakeMember) close() {}

// add puts a process into the table and returns its identity.
func (s *fakeSystem) add(pid, parent int, created int64) Identity {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.procs[pid] = &fakeProc{parent: parent, created: created}
	return Identity{PID: pid, Created: created}
}

// addNamed is add for a process with a program name.
func (s *fakeSystem) addNamed(pid, parent int, created int64, name string) Identity {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.procs[pid] = &fakeProc{parent: parent, created: created, name: name}
	return Identity{PID: pid, Created: created}
}

// set changes a process of the table.
func (s *fakeSystem) set(pid int, change func(p *fakeProc)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s.procs[pid])
}

// remove takes a process out of the table, as when it ends.
func (s *fakeSystem) remove(pid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.procs, pid)
}

func (s *fakeSystem) self() int { return s.selfPID }

func (s *fakeSystem) processes() ([]procEntry, error) {
	s.mu.Lock()
	s.snapshots++
	n, hook := s.snapshots, s.beforeSnapshot
	s.mu.Unlock()
	if hook != nil {
		hook(n)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	entries := make([]procEntry, 0, len(s.procs))
	for pid, p := range s.procs {
		entries = append(entries, procEntry{pid: pid, parent: p.parent, name: p.name})
	}
	slices.SortFunc(entries, func(a, b procEntry) int { return a.pid - b.pid })
	return entries, nil
}

func (s *fakeSystem) created(pid int) (int64, error) {
	s.mu.Lock()
	hook := s.beforeLook
	s.mu.Unlock()
	if hook != nil {
		hook(pid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.procs[pid]
	if !ok {
		return 0, errGone
	}
	if p.lookErr != nil {
		return 0, p.lookErr
	}
	return p.created, nil
}

// ask records the request. Every process of the table that leaves on a
// request then ends after its own delay.
func (s *fakeSystem) ask(_ context.Context, id Identity, helper []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id)
	s.helpers = append(s.helpers, helper)
	if s.askErr != nil {
		return s.askErr
	}
	for pid, p := range s.procs {
		if p.leaves > 0 {
			s.clock.after(p.leaves, func() { s.remove(pid) })
		}
	}
	return nil
}

func (s *fakeSystem) kill(id Identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.killed = append(s.killed, id)
	p, ok := s.procs[id.PID]
	if !ok || p.created != id.Created {
		return nil
	}
	if p.killErr != nil {
		return p.killErr
	}
	if !p.deaf {
		delete(s.procs, id.PID)
	}
	return nil
}

func (s *fakeSystem) killGroup(id Identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groupKilled = append(s.groupKilled, id)
	return nil
}

func (s *fakeSystem) wait(ctx context.Context, id Identity) (int, bool, error) {
	for {
		if !s.has(id) {
			return 0, false, nil
		}
		if err := s.clock.sleep(ctx, waitSlice); err != nil {
			return 0, false, err
		}
	}
}

// has reports whether the table holds the process id.
func (s *fakeSystem) has(id Identity) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.procs[id.PID]
	return ok && p.created == id.Created
}

// killedPIDs returns the process IDs that the code under test ended, in the
// order of the calls.
func (s *fakeSystem) killedPIDs() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	pids := make([]int, len(s.killed))
	for i, id := range s.killed {
		pids[i] = id.PID
	}
	return pids
}

// fakeManager returns a Manager on a fake process table and a fake clock.
func fakeManager(t *testing.T) (*Manager, *fakeSystem, *fakeClock) {
	t.Helper()
	clk := newFakeClock()
	sys := newFakeSystem(clk)
	return newManager(sys, clk, nil), sys, clk
}

// adopt makes m take the process id for one that it started itself.
func adopt(m *Manager, id Identity) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.children[id] = &child{id: id, done: make(chan struct{})}
}
