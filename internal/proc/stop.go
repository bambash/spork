package proc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// pollInterval is the time between two looks at the processes while
	// Stop waits.
	pollInterval = 50 * time.Millisecond
	// defaultEndWait is how long Stop waits for the processes to be gone
	// after it ended them. A process with much memory needs time to give
	// it back.
	defaultEndWait = 30 * time.Second
	// stuckWait is how long Stop still waits when the system refused to end
	// every process that is left. Such a process can end by itself: the
	// console host of a tree, for example, leaves when the tree is gone.
	stuckWait = 2 * time.Second
	// waitSlice is the longest time that Wait takes to see that its context
	// has ended or, where it cannot wait on the process itself, that the
	// process has ended.
	waitSlice = 100 * time.Millisecond
)

// Stop stops the process id and every process that descends from it.
//
// Stop asks first, when id is a root: a process that Start made. Such a
// process leads a process group of its own, and the request goes to that
// group. On Windows Stop runs opts.Helper, which sends a break event to the
// console process group of id. On other systems it sends a terminate signal
// to the process group of id. Then it waits for opts.Grace. Then it ends
// every process of the tree that still runs, the root first, and waits until
// all are gone. It compares the identity of each process again at the moment
// it ends it. When the request cannot be sent, because no helper is set or
// the helper or the system failed, Stop does not wait for opts.Grace: no
// process waits for a request that never came, so Stop ends the tree at
// once.
//
// Stop asks no other process. A request can name a process group only, and
// a process inside a tree leads no group. For the ID of such a process,
// Windows sends the break event to every process on its console, so the
// request would reach processes outside the tree of id. Stop ends such a
// tree at once, whatever opts.Grace says. A Manager knows the processes that
// it started. For a root that an earlier run of the program started, the
// caller sets opts.FromStart.
//
// Stop returns nil when id is gone already. It returns ErrIdentityMismatch,
// and stops nothing, when the process ID belongs to another process: one
// with another creation stamp, or one that the system does not let the
// caller look at. It also stops nothing when the tree holds the calling
// process. When ctx ends, Stop returns the error of ctx and ends no more
// processes. To end the tree at once, call Stop with no grace time.
//
// A process is gone only when the system says so. When the system cannot
// say at the start whether id runs, for example because it has no handle
// left, Stop returns that error and stops nothing: nothing confirms that the
// ID still belongs to the process. When the system later cannot say whether
// a process of the tree still runs, Stop goes on as for a running process,
// and returns an error when its waiting time is over.
//
// An identity with a Group names a process that a start made in a group. Stop
// then also ends the processes of that group, after the tree of the root. It
// ends a process of the group only when the system confirms that the process
// belongs to the group at the moment of the end, and that it is not older than
// the root. A process that fails this check is left alone, and Stop returns an
// error that gives the count of processes left. When the group of the root
// cannot be reached, Stop returns ErrGroupNotFound. A group that is not empty
// keeps its name in use, so a later call to Stop can end its processes.
//
// The first process has its grace time, as for a process without a group. The
// members of its group do not: a member gets no stop request. On Windows a
// member has no channel for a polite request, because the request goes to a
// console group that the first process named. On Linux the group gets the hard
// signal at once, because the leader entry cannot be held for the length of a
// grace time. A group whose first process has already ended gets no request and
// no grace time, for the same reasons.
//
// Without a group, Stop finds the tree through its root. When the root has
// ended before the call, Stop cannot tell which processes the root left
// behind, and it ends none of them. A caller that must end them too keeps the
// result of an earlier Tree call and calls Stop for each process in it. None
// of them is a root, so Stop ends each one without a request.
func (m *Manager) Stop(ctx context.Context, id Identity, opts StopOptions) error {
	if err := m.stop(ctx, id, opts); err != nil {
		return fmt.Errorf("stop process %d: %w", id.PID, err)
	}
	return nil
}

func (m *Manager) stop(ctx context.Context, id Identity, opts StopOptions) error {
	if id.PID <= 0 {
		return nil
	}
	if id.Group != "" {
		return m.stopWithGroup(ctx, id, opts)
	}
	return m.stopTree(ctx, id, opts)
}

// stopWithGroup stops the tree of id, and then the group of id. The group is
// ended also when the first process has ended already, or when its ID has
// gone to another process: the group has its own proof. A group that is not
// empty is reported, and the group keeps its name in use for a later stop.
func (m *Manager) stopWithGroup(ctx context.Context, id Identity, opts StopOptions) error {
	if err := checkGroupName(id.Group); err != nil {
		// The name is damaged, so no job is opened by it. The tree of the
		// first process is still stopped by its own proof, as it is for an
		// identity without a group. The group cannot be checked.
		if err := m.stopTree(ctx, id, opts); err != nil && !errors.Is(err, ErrIdentityMismatch) {
			return err
		}
		m.log.WarnContext(ctx, "the group of a process is not of the form of a spork group, so its group cannot be checked",
			"pid", id.PID)
		return ErrGroupNotFound
	}
	if err := m.stopTree(ctx, id, opts); err != nil && !errors.Is(err, ErrIdentityMismatch) {
		return err
	}
	if m.groupEmptied(id) {
		return nil
	}
	err := m.stopGroup(ctx, id, id.Group)
	if err == nil {
		m.markEmptied(id)
	}
	if errors.Is(err, ErrGroupNotFound) || err == nil {
		m.releaseGroup(id.Group)
	}
	if err != nil {
		m.log.WarnContext(ctx, "the group of an engine is not empty; its place stays taken",
			"pid", id.PID, "error", err)
	}
	return err
}

// stopTree stops the process id and its tree, as Stop does for a process
// without a group.
func (m *Manager) stopTree(ctx context.Context, id Identity, opts StopOptions) error {
	created, err := m.sys.created(id.PID)
	switch {
	case errors.Is(err, errGone):
		return nil
	case errors.Is(err, errRefused):
		// Another process has the ID: see errRefused.
		return ErrIdentityMismatch
	case err != nil:
		return err
	case created != id.Created:
		return ErrIdentityMismatch
	case id.PID == m.sys.self():
		return errStopSelf
	}

	// Record the tree before the request. A process whose parent ends
	// first stays in this list, and no later look would find it.
	known := m.learn(ctx, []Identity{id})
	for _, process := range known {
		// A tree that holds the caller is not a tree that the caller
		// started. Touch none of it.
		if process.PID == m.sys.self() {
			return errStopSelf
		}
	}

	if opts.Grace > 0 {
		if !opts.FromStart && !m.started(id) {
			m.log.InfoContext(ctx, "the process is not known as a root from Start, so it is ended without a stop request",
				"pid", id.PID, "grace", opts.Grace)
		} else if gone, err := m.request(ctx, id, known, opts); err != nil || gone {
			return err
		}
	}
	return m.end(ctx, id, known)
}

// started reports whether this Manager started the process id.
func (m *Manager) started(id Identity) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.children[id] != nil
}

// request asks the tree of the root id to stop, and waits until no process
// of known runs or the grace time is over. It reports whether all are gone.
// When the request cannot be sent, it returns at once, and the caller ends
// the tree.
func (m *Manager) request(ctx context.Context, id Identity, known []Identity, opts StopOptions) (gone bool, err error) {
	deadline := m.clock.now().Add(opts.Grace)
	if !m.ask(ctx, id, opts) {
		m.log.InfoContext(ctx, "no stop request reached the process tree, so it is ended now without the grace time",
			"pid", id.PID, "grace", opts.Grace)
		return false, nil
	}
	gone, err = m.waitGone(ctx, known, deadline)
	if err != nil || gone {
		return gone, err
	}
	m.log.InfoContext(ctx, "the process tree did not stop in the grace time and is ended now",
		"pid", id.PID, "grace", opts.Grace)
	return false, nil
}

// ask sends the stop request and reports whether it was sent. A request
// that cannot be sent is not an error of Stop. Every error of the system
// counts as not sent, also when the context ended.
func (m *Manager) ask(ctx context.Context, id Identity, opts StopOptions) (sent bool) {
	// The request is part of the grace time and must not take longer.
	askCtx, cancel := context.WithTimeout(ctx, opts.Grace)
	defer cancel()
	err := m.sys.ask(askCtx, id, opts.Helper)
	switch {
	case err == nil:
		m.log.DebugContext(ctx, "asked the process tree to stop", "pid", id.PID)
		return true
	case errors.Is(err, errNoHelper):
		m.log.DebugContext(ctx, "no stop helper is set, so nothing asks the process tree to stop", "pid", id.PID)
	default:
		m.log.WarnContext(ctx, "the stop request failed", "pid", id.PID, "error", err)
	}
	return false
}

// learn adds to known the processes that the running processes of known have
// started and that known does not hold yet.
func (m *Manager) learn(ctx context.Context, known []Identity) []Identity {
	roots, _ := m.running(known)
	found, err := m.descendants(roots)
	if err != nil {
		// Go on with the processes that are known.
		m.log.WarnContext(ctx, "cannot read the process table", "error", err)
		return known
	}
	have := make(map[Identity]bool, len(known))
	for _, id := range known {
		have[id] = true
	}
	for _, id := range found {
		if !have[id] {
			known = append(known, id)
		}
	}
	return known
}

// running returns the processes of ids that run, in the same order. A
// process counts as running until the system says that it is gone. unseen is
// the error of the first process that the system could not look at.
func (m *Manager) running(ids []Identity) (left []Identity, unseen error) {
	for _, id := range ids {
		running, err := m.look(id)
		if !running {
			continue
		}
		left = append(left, id)
		if unseen == nil {
			unseen = err
		}
	}
	return left, unseen
}

// waitGone waits until no process of ids runs, or until the deadline. It
// reports whether all are gone.
func (m *Manager) waitGone(ctx context.Context, ids []Identity, deadline time.Time) (bool, error) {
	for {
		if running, _ := m.running(ids); len(running) == 0 {
			return true, nil
		}
		left := deadline.Sub(m.clock.now())
		if left <= 0 {
			return false, nil
		}
		if err := m.clock.sleep(ctx, min(left, pollInterval)); err != nil {
			return false, err
		}
	}
}

// end ends every running process of known, and every process they start
// meanwhile, and waits until all are gone.
func (m *Manager) end(ctx context.Context, root Identity, known []Identity) error {
	deadline := m.clock.now().Add(m.endWait)
	tried := make(map[Identity]bool)
	failed := make(map[Identity]error)
	groupEnded := false
	var stuckSince time.Time
	for {
		// A process can start others until it is gone. Look again each time.
		known = m.learn(ctx, known)
		left, unseen := m.running(known)
		if len(left) == 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		if !groupEnded {
			groupEnded = true
			if err := m.sys.killGroup(root); err != nil {
				m.log.WarnContext(ctx, "cannot end the process group", "pid", root.PID, "error", err)
			}
		}
		// known holds parents before the processes they started. Ending in
		// this order takes away the parent that could start a process again.
		stuck := true
		for _, id := range left {
			if !tried[id] {
				tried[id] = true
				if err := m.kill(id); err != nil {
					failed[id] = err
					m.log.WarnContext(ctx, "cannot end the process", "pid", id.PID, "error", err)
				}
			}
			if failed[id] == nil {
				stuck = false
			}
		}

		now := m.clock.now()
		switch {
		case !stuck:
			stuckSince = time.Time{}
		case stuckSince.IsZero():
			stuckSince = now
		case now.Sub(stuckSince) >= stuckWait:
			return stillRunning(left, failed, unseen)
		}
		if !now.Before(deadline) {
			return stillRunning(left, failed, unseen)
		}
		if err := m.clock.sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

// kill ends one process of a tree. The calling process is never ended, also
// when a later look at the tree finds it there.
func (m *Manager) kill(id Identity) error {
	if id.PID == m.sys.self() {
		return errStopSelf
	}
	return m.sys.kill(id)
}

// stillRunning is the error of Stop for the processes that are left. failed
// holds the processes that the system refused to end. unseen is the error of
// a process that the system could not look at.
func stillRunning(left []Identity, failed map[Identity]error, unseen error) error {
	pids := make([]string, len(left))
	var cause error
	for i, id := range left {
		pids[i] = strconv.Itoa(id.PID)
		if cause == nil {
			cause = failed[id]
		}
	}
	list := strings.Join(pids, ", ")
	switch {
	case cause != nil:
		return fmt.Errorf("these processes still run: %s: %w", list, cause)
	case unseen != nil:
		return fmt.Errorf("cannot tell that these processes have ended: %s: %w", list, unseen)
	}
	return fmt.Errorf("these processes still run after the hard end: %s", list)
}
