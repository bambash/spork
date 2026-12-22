package fleet

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/bambash/spork/internal/proc"
)

const (
	// maxTree is the largest number of processes that a record holds besides
	// the first one. It bounds the state file and the time of a start.
	maxTree = 64
	// treeStopTime bounds the stop of all recorded processes of one instance.
	// It runs while the daemon starts.
	treeStopTime = time.Minute
	// treeEndedNote ends the message of an engine whose recorded processes the
	// fleet ended.
	treeEndedNote = "Spork ended the processes that the engine left running."
	// othersUncheckedNote takes the place of groupUncheckedNote after
	// treeEndedNote: a process that no record names may still run.
	othersUncheckedNote = "Spork could not check for other processes that the engine started."
)

// treeReader is the part of a process manager that lists the tree of a
// process. A process manager without it records no tree.
type treeReader interface {
	// Tree returns the process and every process that descends from it, the
	// process itself first. It is empty when the process does not run.
	Tree(id proc.Identity) ([]proc.Identity, error)
}

var _ treeReader = (*proc.Manager)(nil)

// treeEnd is the result of endTree.
type treeEnd struct {
	// ended says that at least one recorded process ran and has ended now.
	ended bool
	// pid and err name the first recorded process whose end is not confirmed.
	pid int
	err error
}

// stampProves reports whether a process ID and a creation stamp of the record
// name one process now. A stamp on Linux counts from the start of the system,
// so it needs an equal boot ID. A system that needs no boot ID has a date as
// its stamp. An unknown boot ID proves nothing.
func (m *Manager) stampProves(in *instance) bool {
	if m.bootless {
		return in.boot == ""
	}
	return m.sameBoot(in)
}

// recordTree reads the processes that descend from the first process of the
// engine, and keeps them in the instance for the state file. It reports
// whether the list changed. The caller saves. A failed read keeps the list.
func (m *Manager) recordTree(in *instance) bool {
	reader, ok := m.procs.(treeReader)
	if !ok {
		return false
	}
	tree, err := reader.Tree(in.identity)
	if err != nil {
		m.log.Warn("the fleet cannot read the process tree of an engine; the state file keeps the processes that it had",
			"instance", in.id, "pid", in.identity.PID, "error", err.Error())
		return false
	}
	if len(tree) == 0 {
		return false // The first process has ended.
	}
	m.mu.Lock()
	old := in.tree
	m.mu.Unlock()
	next := make([]proc.Identity, 0, len(tree))
	for _, id := range tree {
		if id.Same(in.identity) || !properIdentity(id) {
			continue
		}
		id.Group = ""
		next = append(next, id)
	}
	if m.stampProves(in) {
		// The parent of such a process has ended, so no tree holds it.
		for _, id := range old {
			if !slices.Contains(next, id) && m.procs.Alive(id) {
				next = append(next, id)
			}
		}
	}
	if len(next) > maxTree {
		m.log.Warn("an engine has more processes than the state file keeps",
			"instance", in.id, "processes", len(next), "limit", maxTree)
		next = next[:maxTree]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Equal(in.tree, next) {
		return false
	}
	in.tree = next
	return true
}

// endTree ends the recorded processes of an engine whose first process has
// ended. It signals a process only when stampProves holds, and proc.Stop
// compares the identity again at the moment of the end. Every other process
// is left alone: a process that goes on is a smaller fault than the end of a
// process of another program.
func (m *Manager) endTree(ctx context.Context, in *instance) treeEnd {
	m.mu.Lock()
	tree := in.tree
	m.mu.Unlock()
	log := m.log.With("instance", in.id)
	if !m.stampProves(in) {
		var pids []int
		for _, id := range tree {
			if m.procs.Alive(id) {
				pids = append(pids, id.PID)
			}
		}
		if len(pids) > 0 {
			log.Warn("the fleet cannot prove the recorded processes of an engine without an equal boot ID; it leaves them alone",
				"recorded_pids", pids)
		}
		return treeEnd{}
	}
	ctx, cancel := context.WithTimeout(ctx, treeStopTime)
	defer cancel()
	var out treeEnd
	failed := make(map[proc.Identity]error)
	for _, id := range tree {
		running := m.procs.Alive(id)
		// No recorded process is a root from Start, so none is asked.
		err := m.procs.Stop(ctx, id, proc.StopOptions{})
		switch {
		case errors.Is(err, proc.ErrIdentityMismatch):
			log.Info("another process has the ID of a recorded process of an engine; the fleet leaves it alone",
				"recorded_pid", id.PID)
		case err != nil:
			failed[id] = err
		case running:
			out.ended = true
			log.Info("ended a recorded process that an engine left running", "recorded_pid", id.PID)
		}
	}
	// A process can end once the others are gone, as a console host does.
	for _, id := range tree {
		err := failed[id]
		switch {
		case err == nil:
		case !m.procs.Alive(id):
			out.ended = true
		default:
			log.Warn("the fleet could not end a recorded process of an engine; the process may still run",
				"recorded_pid", id.PID, "error", err.Error())
			if out.err == nil {
				out.pid, out.err = id.PID, err
			}
		}
	}
	return out
}

// withEndNotes adds to the message of a restored instance what the fleet did
// with the processes that its engine left.
func withEndNotes(message string, ended, unchecked bool) string {
	switch {
	case ended && unchecked:
		return message + " " + treeEndedNote + " " + othersUncheckedNote
	case ended:
		return message + " " + treeEndedNote
	case unchecked:
		return message + " " + groupUncheckedNote
	}
	return message
}

// properIdentity reports whether id can name a process that a stop may end.
// A process ID of 1 or less is the system or a stop helper, and a zero
// creation stamp names no process that runs.
func properIdentity(id proc.Identity) bool {
	return id.PID > 1 && id.Created != 0
}

// restoredTree bounds the processes of a record. A recorded process has no
// group of its own, so a group in the file is dropped. An identity that
// is not proper is dropped first, so it takes no place of the bound.
func restoredTree(saved []proc.Identity) []proc.Identity {
	tree := make([]proc.Identity, 0, min(len(saved), maxTree))
	for _, id := range saved {
		if len(tree) == maxTree {
			break
		}
		if !properIdentity(id) {
			continue
		}
		id.Group = ""
		tree = append(tree, id)
	}
	return tree
}
