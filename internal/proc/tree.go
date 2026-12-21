package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// procEntry is one row of the process table.
type procEntry struct {
	pid    int
	parent int
	// name is the file name of the program, without a folder.
	name string
}

// system is what the package needs from the operating system. Each supported
// system has an implementation. Tests use a fake, so that they can decide
// what the process table holds.
type system interface {
	// self returns the ID of the calling process.
	self() int
	// processes lists the processes that run now, each with the ID of the
	// process that created it and the name of its program.
	processes() ([]procEntry, error)
	// created returns the creation stamp of the running process pid. The
	// error is errGone when no process has the ID, or the process has
	// ended. The error is errRefused when a process has the ID and the
	// system does not let the caller look at it. Any other error means
	// that the system could not say.
	created(pid int) (int64, error)
	// ask sends the stop request to the process id and to its process
	// group. It does nothing when id is gone. The error is errNoHelper
	// when the system needs a helper command and helper is empty.
	ask(ctx context.Context, id Identity, helper []string) error
	// kill ends the process id at once. It does nothing when id is gone.
	kill(id Identity) error
	// killGroup ends the process group that id leads, on a system that has
	// such groups and when the group is safe to end as a whole.
	killGroup(id Identity) error
	// wait blocks until the process id has ended. known is false when the
	// system cannot give the exit code.
	wait(ctx context.Context, id Identity) (code int, known bool, err error)
	// openGroup opens the group that a start with Spec.Group made, under the
	// saved name. leader is the first process of the group, and held
	// reports that this Manager still holds the leader. The error is
	// errGroupGone when the group cannot be reached.
	openGroup(name string, leader Identity, held bool) (groupHandle, error)
	// holdGroup keeps the group of the name in use after its first process
	// has ended, so that a later stop can still reach it. The result is nil
	// when the system has nothing to keep.
	holdGroup(name string) (io.Closer, error)
}

// Alive reports whether the process id runs. The process ID and the creation
// stamp must both match: a newer process that has the same ID is not id.
//
// A process is gone only when the system says so. When the system cannot
// say, for example because it has no handle left, Alive reports true.
//
// A process that the system does not let the caller look at is not id.
// Start, Self, Tree and Processes give out only the identity of a process
// that their caller could look at. So Alive reports false for the identity
// of an ended process whose ID has gone to a process of someone else, for
// example to a service.
//
// That rule needs a caller with the rights of the program that recorded the
// identity. For a caller that runs as another user, or with fewer rights,
// Alive can report false for a process that runs.
func (m *Manager) Alive(id Identity) bool {
	running, _ := m.look(id)
	return running
}

// Self returns the identity of the calling process. A program records itself
// with it, for example in a file that tells where the program listens.
// Another process then calls Alive with the recorded identity, to check that
// the program still runs before it trusts the record.
//
// Self only reads. It reads the creation stamp the way Alive does, so Alive
// reports true for the result for as long as the calling process runs.
func (m *Manager) Self() (Identity, error) {
	pid := m.sys.self()
	created, err := m.sys.created(pid)
	if err != nil {
		return Identity{}, fmt.Errorf("read the identity of the calling process: %w", err)
	}
	return Identity{PID: pid, Created: created}, nil
}

// look reports whether the process id runs. Only three answers make a
// process gone: the system has no running process with the ID, the process
// with the ID has another creation stamp, or the system does not let the
// caller look at the process with the ID. When the system cannot say, look
// reports true together with the error of the system.
func (m *Manager) look(id Identity) (running bool, err error) {
	if id.PID <= 0 {
		return false, nil
	}
	created, err := m.sys.created(id.PID)
	switch {
	case errors.Is(err, errGone):
		return false, nil
	case errors.Is(err, errRefused):
		// Another process has the ID: see errRefused.
		return false, nil
	case err != nil:
		return true, err
	}
	return created == id.Created, nil
}

// verified reports whether the system has confirmed that the process id
// runs. A look that failed confirms nothing.
func (m *Manager) verified(id Identity) bool {
	running, err := m.look(id)
	return running && err == nil
}

// Processes lists the processes that run on the machine. It only reads. A
// caller uses it to find a program by its name, for example an engine that
// another tool started.
//
// The list leaves out a process that the system does not let the caller look
// at, and a process that started or ended during the call. Each call reads
// the process table twice, so do not call it in a tight loop.
func (m *Manager) Processes() ([]Info, error) {
	// A row of the table holds no creation stamp, and the system can give
	// the ID of a row to a new process at any moment. A row counts only
	// when its ID has the same creation stamp before and after the snapshot
	// that holds the row. Then one process had the ID for the whole
	// snapshot, and the row describes that process.
	first, err := m.sys.processes()
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	before := make(map[int]int64, len(first))
	for _, entry := range first {
		if created, err := m.sys.created(entry.pid); err == nil {
			before[entry.pid] = created
		}
	}

	second, err := m.sys.processes()
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	infos := make([]Info, 0, len(second))
	for _, entry := range second {
		was, ok := before[entry.pid]
		if !ok {
			continue
		}
		created, err := m.sys.created(entry.pid)
		if err != nil || created != was {
			continue
		}
		infos = append(infos, Info{
			ID:        Identity{PID: entry.pid, Created: created},
			ParentPID: entry.parent,
			Name:      entry.name,
		})
	}
	return infos, nil
}

// Tree returns the process id and every process that descends from it: the
// processes it started, the processes those started, and so on. The process
// id is first, and a parent comes before the processes it started. The result
// is empty when id does not run.
//
// A process whose parent has ended is not found, because nothing safe links
// it to the tree any more.
//
// Tree returns an error when the system cannot say whether id runs.
func (m *Manager) Tree(id Identity) ([]Identity, error) {
	running, err := m.look(id)
	if err != nil {
		return nil, fmt.Errorf("list the process tree of %d: %w", id.PID, err)
	}
	if !running {
		return nil, nil
	}
	found, err := m.descendants([]Identity{id})
	if err != nil {
		return nil, fmt.Errorf("list the process tree of %d: %w", id.PID, err)
	}
	return append([]Identity{id}, found...), nil
}

// descendants returns the processes that the processes in roots started,
// directly or through other processes, parents first. The roots themselves
// are not in the result. A root has descendants here only when the system
// confirms that it runs.
//
// The process table changes at any moment, and the system gives the ID of an
// ended process to a new one. So a row "process C has parent P" counts only
// when all of this holds:
//
//   - C has the same creation stamp before and after the snapshot that holds
//     the row. Then the row describes this C and not an earlier owner of
//     the ID.
//   - P is the same process after that snapshot. Then P held its ID from its
//     creation until the snapshot.
//   - C is not older than P. Then P held the ID when C was created, so P
//     created C.
func (m *Manager) descendants(roots []Identity) ([]Identity, error) {
	// The first snapshot only finds the candidates, by process ID alone.
	first, err := m.sys.processes()
	if err != nil {
		return nil, err
	}
	startedBy := make(map[int][]int, len(first))
	for _, entry := range first {
		startedBy[entry.parent] = append(startedBy[entry.parent], entry.pid)
	}
	seen := make(map[int]bool, len(roots))
	queue := make([]int, 0, len(roots))
	for _, root := range roots {
		seen[root.PID] = true
		queue = append(queue, root.PID)
	}
	var candidates []int
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, pid := range startedBy[parent] {
			// A reused ID can make the links form a circle.
			if seen[pid] {
				continue
			}
			seen[pid] = true
			candidates = append(candidates, pid)
			queue = append(queue, pid)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	before := make(map[int]int64, len(candidates))
	for _, pid := range candidates {
		if created, err := m.sys.created(pid); err == nil {
			before[pid] = created
		}
	}

	// The second snapshot gives the rows that count.
	second, err := m.sys.processes()
	if err != nil {
		return nil, err
	}
	startedBy = make(map[int][]int, len(second))
	for _, entry := range second {
		startedBy[entry.parent] = append(startedBy[entry.parent], entry.pid)
	}

	stable := make(map[int]int64, len(before))
	for _, pid := range candidates {
		was, ok := before[pid]
		if !ok {
			continue
		}
		if created, err := m.sys.created(pid); err == nil && created == was {
			stable[pid] = created
		}
	}

	taken := make(map[int]bool, len(roots))
	var parents []Identity
	for _, root := range roots {
		taken[root.PID] = true
		if m.verified(root) {
			parents = append(parents, root)
		}
	}
	var found []Identity
	for len(parents) > 0 {
		parent := parents[0]
		parents = parents[1:]
		for _, pid := range startedBy[parent.PID] {
			created, ok := stable[pid]
			if !ok || taken[pid] || created < parent.Created {
				continue
			}
			taken[pid] = true
			next := Identity{PID: pid, Created: created}
			found = append(found, next)
			parents = append(parents, next)
		}
	}
	return found, nil
}
