package proc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// ErrGroupNotFound is the error of Stop when the group of a process cannot
// be reached: no group of that name is in use, or, on Linux, the Manager does
// not hold the first process any more. Nothing can then say which processes
// the group holds, so none is ended.
var ErrGroupNotFound = errors.New("proc: the group of the process cannot be checked")

// errGroupGone is what a system returns from openGroup when the group cannot
// be reached. Stop reports it as ErrGroupNotFound.
var errGroupGone = errors.New("proc: the group cannot be reached")

// errBadGroup is the error of Stop and Wait for a group name that is not of
// the form that winsys.ValidJobName accepts. The name is not used for any
// call then.
var errBadGroup = errors.New("proc: the group name is not of the form of a spork group")

// groupLeftError says that processes of a group still run after a stop. The
// count is the number of processes that the group holds.
type groupLeftError struct {
	count int
	// cause is the error of the last attempt to end a member, or nil when
	// no member refused the end.
	cause error
}

func (e groupLeftError) Error() string {
	msg := fmt.Sprintf("%d processes of the group still run", e.count)
	if e.cause != nil {
		return msg + ": " + e.cause.Error()
	}
	return msg
}

func (e groupLeftError) Unwrap() error { return e.cause }

// groupHandle is an open group. On Windows it is the job object, and its
// members are the processes of the job. On Linux it is the process group of
// the first process, which the Manager holds.
type groupHandle interface {
	// members lists the IDs of the processes of the group now. An ID is a
	// hint: a process can end, and the ID can go to another process before
	// the caller opens it.
	members() ([]int, error)
	// open opens the process pid for one check and one end. The error is
	// errGone when no process has the ID.
	open(pid int) (groupMember, error)
	// active counts the processes of the group that run.
	active() (int, error)
	// close releases the handle. It does not end any process.
	close()
}

// groupMember is one process, opened for one proof and one end. Each method
// reads the same handle, so the answers are about one process.
type groupMember interface {
	// created returns the creation stamp of the process.
	created() (int64, error)
	// inGroup reports whether the process is a member of the group.
	inGroup() (bool, error)
	// ended reports whether the process has ended.
	ended() (bool, error)
	// terminate ends the process.
	terminate() error
	// close releases the handle.
	close()
}

// memberOutcome is what Stop found for one listed process of a group.
type memberOutcome int

const (
	// memberGone: the process is gone, or it is not a member, so there is
	// nothing to end.
	memberGone memberOutcome = iota
	// memberEnded: the process was ended now.
	memberEnded
	// memberLeft: the process runs, and no proof holds, or the end failed.
	memberLeft
)

// launched is the result of a start in a group.
type launched struct {
	process *os.Process
	// tied reports that the process could not leave a job of the caller.
	tied bool
	// group is the name of the group that the process joined. It is empty
	// when the process joined none.
	group string
	// keep says that the Manager must not collect the process until its
	// group has ended. Linux needs it to keep the PID of the leader.
	keep bool
	// hold keeps the group name in use after the process has ended. Nil
	// when there is nothing to keep.
	hold io.Closer
	// cause is the error that dropped the group, when group is empty for a
	// start that asked for one.
	cause error
}

// launchGroupFunc starts the process of spec in a group under the name. An
// empty name is a start without a group.
type launchGroupFunc func(spec Spec, files []*os.File, name string) (launched, error)

// newGroupName returns a new group name: the form of winsys.ValidJobName with
// 128 bits from src. A name that another process has is not reused, because
// the name cannot be predicted.
func newGroupName(src io.Reader) (string, error) {
	var raw [16]byte
	if _, err := io.ReadFull(src, raw[:]); err != nil {
		return "", fmt.Errorf("read the group name: %w", err)
	}
	name := "spork-group-" + hex.EncodeToString(raw[:])
	if !winsys.ValidJobName(name) {
		return "", errBadGroup
	}
	return name, nil
}

// checkGroupName returns errBadGroup for a name of another form. A caller
// checks the name before it asks the system for anything.
func checkGroupName(name string) error {
	if !winsys.ValidJobName(name) {
		return errBadGroup
	}
	return nil
}

// holdsLeader reports whether this Manager still holds the entry of the
// first process of a group that it started. Only such an entry proves that the
// process ID and the process group belong to the group.
func (m *Manager) holdsLeader(leader Identity) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.children[leader]
	return c != nil && c.keep && !c.collected
}

// holdGroup keeps the group name in use, when this Manager did not start the
// first process. It is called before a wait on a saved identity with a group,
// so that the group stays reachable when the first process ends.
func (m *Manager) holdGroup(ctx context.Context, name string) {
	if checkGroupName(name) != nil {
		return
	}
	m.mu.Lock()
	_, held := m.holds[name]
	m.mu.Unlock()
	if held {
		return
	}
	hold, err := m.sys.holdGroup(name)
	if err != nil {
		m.log.DebugContext(ctx, "cannot keep the group in use", "error", err)
		return
	}
	if hold == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, held := m.holds[name]; held {
		_ = hold.Close()
		return
	}
	m.holds[name] = hold
}

// groupEmptied reports whether a stop has proven that the group of id is
// empty.
func (m *Manager) groupEmptied(id Identity) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.children[id]
	return c != nil && c.emptied
}

// markEmptied records the proof that the group of id is empty.
func (m *Manager) markEmptied(id Identity) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.children[id]; c != nil {
		c.emptied = true
	}
}

// releaseGroup closes the hold of a group whose processes are all gone.
func (m *Manager) releaseGroup(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if hold := m.holds[name]; hold != nil {
		_ = hold.Close()
		delete(m.holds, name)
	}
}

// stopGroup ends the processes of the group of leader that still run. It
// ends a process only when a proof holds at the moment of the end (see
// endMember). It returns nil when the group is empty, ErrGroupNotFound when
// the group cannot be reached, and a groupLeftError when processes that
// no proof covers still run at the end of the wait.
func (m *Manager) stopGroup(ctx context.Context, leader Identity, name string) error {
	if err := checkGroupName(name); err != nil {
		return err
	}
	g, err := m.sys.openGroup(name, leader, m.holdsLeader(leader))
	switch {
	case errors.Is(err, errGroupGone):
		return ErrGroupNotFound
	case err != nil:
		return fmt.Errorf("open the group: %w", err)
	}
	defer g.close()

	deadline := m.clock.now().Add(m.endWait)
	var stuckSince time.Time
	for {
		active, err := g.active()
		if err != nil {
			return fmt.Errorf("count the processes of the group: %w", err)
		}
		if active == 0 {
			m.collectChild(leader)
			return nil
		}
		// A context that ended leaves the group as it is: nothing is proven
		// empty, and a later stop goes on.
		if err := ctx.Err(); err != nil {
			return groupLeftError{count: active, cause: err}
		}
		acted, left, cause := m.endMembers(ctx, g, leader)
		now := m.clock.now()
		if left > 0 && acted == 0 {
			if stuckSince.IsZero() {
				stuckSince = now
			}
			if now.Sub(stuckSince) >= stuckWait {
				return groupLeftError{count: active, cause: cause}
			}
		} else {
			stuckSince = time.Time{}
		}
		if !now.Before(deadline) {
			return groupLeftError{count: active, cause: cause}
		}
		if err := m.clock.sleep(ctx, pollInterval); err != nil {
			return groupLeftError{count: active, cause: err}
		}
	}
}

// endMembers makes one pass over the listed members of the group. It returns
// how many processes it ended, how many it left alone or could not end, and
// the last error.
func (m *Manager) endMembers(ctx context.Context, g groupHandle, leader Identity) (acted, left int, cause error) {
	ids, err := g.members()
	if err != nil {
		return 0, 1, fmt.Errorf("list the processes of the group: %w", err)
	}
	for _, pid := range ids {
		// The calling process is never ended, also when it is a member.
		if pid == m.sys.self() {
			left++
			continue
		}
		outcome, err := m.endMember(ctx, g, leader, pid)
		if err != nil {
			cause = err
		}
		switch outcome {
		case memberEnded:
			acted++
		case memberLeft:
			left++
		}
	}
	return acted, left, cause
}

// endMember ends the process pid of the group when the proof holds on the
// handle that ends it. The proof has four parts, checked in this order on
// one handle:
//
//   - The process is a member of the group.
//   - The process has not ended.
//   - The creation stamp is not older than the first process of the group.
//     Only a process that the first process could start can be younger.
//   - Then the process is ended through the same handle.
//
// A listed ID alone is never proof. A process that fails a part is left
// alone, and the caller counts it.
func (m *Manager) endMember(ctx context.Context, g groupHandle, leader Identity, pid int) (memberOutcome, error) {
	member, err := g.open(pid)
	switch {
	case errors.Is(err, errGone):
		return memberGone, nil
	case errors.Is(err, errRefused):
		m.log.WarnContext(ctx, "a process of the group is left alone", "pid", pid)
		return memberLeft, nil
	case err != nil:
		m.log.WarnContext(ctx, "cannot open a process of the group", "pid", pid, "error", err)
		return memberLeft, err
	}
	defer member.close()

	in, err := member.inGroup()
	if err != nil {
		return memberLeft, err
	}
	if !in {
		// The ID was listed for a process that has left the group or ended.
		return memberGone, nil
	}
	ended, err := member.ended()
	if err != nil {
		return memberLeft, err
	}
	if ended {
		return memberGone, nil
	}
	created, err := member.created()
	if errors.Is(err, errGone) {
		return memberGone, nil
	}
	if err != nil {
		return memberLeft, err
	}
	if created < leader.Created {
		m.log.WarnContext(ctx, "a process of the group is older than its first process and is left alone", "pid", pid)
		return memberLeft, nil
	}
	if err := member.terminate(); err != nil {
		m.log.WarnContext(ctx, "cannot end a process of the group", "pid", pid, "error", err)
		return memberLeft, err
	}
	return memberEnded, nil
}
