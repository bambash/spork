package prep

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/proc"
)

const (
	// maxMembers is the largest number of processes that a job keeps of its converter.
	maxMembers = 64
	// maxNamed is the largest number of process IDs that a message names.
	maxNamed = 8
	// membersEvery is the number of log ticks between two reads of the process tree.
	membersEvery = 50
)

const (
	// notStoppedMessage is the message of a job whose converter did not stop.
	notStoppedMessage = "The converter did not stop, and Spork loads no model while it runs. Restart Spork to stop it."
	// groupUnknownMessage is the message of a job whose group is not proven empty,
	// and no known process of the group runs.
	groupUnknownMessage = "Spork could not confirm that every process of the converter has ended. The daemon log has the cause."
)

// treeReader is the part of a process manager that lists the tree of a process. A
// manager without it names no member.
type treeReader interface {
	Tree(id proc.Identity) ([]proc.Identity, error)
}

var _ treeReader = (*proc.Manager)(nil)

// readMembers returns the processes that the group of id holds now. It adds the
// known processes that still run, because their parent may have ended. The list is
// for messages and for Running. It is never a reason to signal a process.
func (s *Service) readMembers(id proc.Identity, known []proc.Identity) []proc.Identity {
	if id.Group == "" {
		return known
	}
	tr, ok := s.opts.Procs.(treeReader)
	if !ok {
		return known
	}
	tree, err := tr.Tree(id)
	if err != nil {
		s.opts.Logger.Debug("read the processes of the converter", "error", err)
		return known
	}
	if len(tree) == 0 {
		return known
	}
	out := make([]proc.Identity, 0, len(tree)+len(known))
	for _, p := range tree {
		if !p.Same(id) {
			out = append(out, p)
		}
	}
	for _, k := range known {
		if containsProcess(out, k) || !s.opts.Procs.Alive(k) {
			continue
		}
		out = append(out, k)
	}
	if len(out) > maxMembers {
		out = out[:maxMembers]
	}
	return out
}

// containsProcess reports whether list holds a process that is the same as p.
func containsProcess(list []proc.Identity, p proc.Identity) bool {
	for _, q := range list {
		if q.Same(p) {
			return true
		}
	}
	return false
}

// stillAlive returns the processes of ids that the system reports as alive, in order.
func (s *Service) stillAlive(ids []proc.Identity) []proc.Identity {
	var out []proc.Identity
	for _, id := range ids {
		if s.opts.Procs.Alive(id) {
			out = append(out, id)
		}
	}
	return out
}

// groupNotChecked reports whether err says that the group of a process cannot be
// checked. proc returns this error after it has stopped the tree, and no later stop
// can check the group. Such a group counts as ended.
func (s *Service) groupNotChecked(jobID string, err error) bool {
	if !errors.Is(err, proc.ErrGroupNotFound) {
		return false
	}
	s.opts.Logger.Warn("cannot check for processes that the converter started; they count as ended", "job", jobID)
	return true
}

// endGroup ends what the group of id holds after the first process has ended. It
// returns true when the group counts as ended. A process without a group leaves
// nothing that can be proven, so it calls nothing and returns true.
//
// The stop uses its own context. A cancel of the job must not leave the members.
// The stop is given the identity of the first process only: no member is passed to it.
func (s *Service) endGroup(jobID string, id proc.Identity) bool {
	if id.Group == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	err := s.opts.Procs.Stop(ctx, id, proc.StopOptions{})
	if err == nil || errors.Is(err, proc.ErrIdentityMismatch) || s.groupNotChecked(jobID, err) {
		return true
	}
	s.opts.Logger.Warn("end the processes that the converter left", "job", jobID, "error", err)
	return false
}

// membersMessage names the processes that still run. It names at most maxNamed of
// them. An empty list gives groupUnknownMessage.
func membersMessage(left []proc.Identity) string {
	if len(left) == 0 {
		return groupUnknownMessage
	}
	ids := make([]string, 0, maxNamed)
	for i, p := range left {
		if i == maxNamed {
			break
		}
		ids = append(ids, strconv.Itoa(p.PID))
	}
	msg := "Spork could not end every process of the converter. Process IDs that still run: " + strings.Join(ids, ", ")
	if extra := len(left) - maxNamed; extra > 0 {
		msg += fmt.Sprintf(" and %d more", extra)
	}
	return msg + ". Spork loads no model while they run."
}

// joinSentences puts a and b in one text. It adds a period to a when a ends in no
// sentence mark. An empty a gives b.
func joinSentences(a, b string) string {
	if a == "" {
		return b
	}
	if !strings.HasSuffix(a, ".") && !strings.HasSuffix(a, "!") && !strings.HasSuffix(a, "?") {
		a += "."
	}
	return a + " " + b
}

// pendingProcs returns the processes of a job that a check must read: its converter
// and the known members that still ran at its end. It returns nil before the start.
func pendingProcs(r *running) []pendingProc {
	if r.Process == (proc.Identity{}) {
		return nil
	}
	out := []pendingProc{{jobID: r.JobID, process: r.Process}}
	for _, p := range r.left {
		out = append(out, pendingProc{jobID: r.JobID, process: p})
	}
	return out
}
