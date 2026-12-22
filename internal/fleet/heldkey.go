package fleet

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

const (
	// keyRetryPause is the time between two tries to read a key file that
	// could not be read.
	keyRetryPause = 2 * time.Second
	// heldKeyDetail is the text of an instance that waits for its key file.
	heldKeyDetail = "Spork cannot read the key file of this engine, so it sends the engine no requests. " +
		"The engine keeps running. Spork tries again every 2 seconds."
	// endedHeldMessage takes the place of endedAwayMessage for an engine that
	// ended while the daemon waited for its key file.
	endedHeldMessage = "The engine ended before Spork could read its key file."
	// heldStopWhy is the reason that endHeld gives endRestored. endRestored
	// reads it to log the end.
	heldStopWhy = "its stop was asked for"
)

// holdForKey makes the instance of a record that waits for its key file. The
// instance has the state starting and the text heldKeyDetail. The record
// stays as it was read, in in.record, and the state file keeps it. The
// caller starts awaitKey once the list holds the instance.
func (m *Manager) holdForKey(in *instance, saved savedInstance) {
	in.wake() // The context of restored: nothing waits on it.
	in.record = &saved
	in.snap.State = apitypes.InstanceStarting
	in.snap.Detail = heldKeyDetail
	in.wakeCtx, in.wake = context.WithCancel(m.ctx)
	in.done = make(chan struct{})
}

// awaitKey follows an instance that waits for its key file. Every
// keyRetryPause it looks whether the engine process lives and whether the key
// file reads. It sends nothing to any port while it looks: the question to
// the engine comes only from takeOver, on a private record, when the file
// reads. It ends when the instance is taken over, when its record ends, or
// when the Manager closes. The caller counts it in m.work.
func (m *Manager) awaitKey(held *instance) {
	defer m.work.Done()
	defer close(held.done)
	for {
		if m.clock.Sleep(held.wakeCtx, keyRetryPause) != nil {
			m.mu.Lock()
			asked := held.stopAsked
			m.mu.Unlock()
			if asked {
				m.endHeld(held)
			}
			return // Otherwise the Manager closes, and the engine goes on.
		}
		if m.procs.Alive(held.identity) {
			if _, err := m.readFleetKeyOnce(held.id, held.dir); errors.Is(err, errKeyNotRead) {
				continue
			}
		}
		if m.retakeHeld(held) {
			return
		}
	}
}

// retakeHeld runs takeOver on a private copy of the record of a held
// instance. It returns true when the instance has left the wait: the record
// has ended, or the engine is taken over and its watcher runs. It returns
// false when the key file still cannot be read, or when a stop was asked for
// and the wait must end first.
//
// Only this goroutine knows the copy, so takeOver changes it with no lock.
// The held instance is changed only under the mutex of the Manager, and the
// copy becomes visible only by the swap under it.
func (m *Manager) retakeHeld(held *instance) (left bool) {
	next := m.restored(*held.record)
	switch m.takeOver(next) {
	case takeHeld:
		return false
	case takeEnded:
		m.settleHeld(held, next)
		return true
	}
	// The engine is ready. The copy is complete, so the record of its tree is
	// read now, and the lock is not held.
	m.recordTree(next)
	m.mu.Lock()
	if held.stopAsked {
		// The stop wins. The next turn of the loop ends the wait, and the
		// copy is dropped with its wake.
		m.mu.Unlock()
		next.wake()
		return false
	}
	now := m.clock.Now()
	if i := slices.Index(m.list, held); i >= 0 {
		m.list[i] = next
	} else {
		m.list = append(m.list, next)
	}
	held.record = nil
	m.queueLocked(next, now, true)
	m.work.Add(1)
	m.mu.Unlock()
	m.commit()
	m.log.Info("the key file of a ready engine can be read; the fleet took the engine over",
		"instance", held.id, "pid", held.identity.PID)
	go m.watch(next)
	return true
}

// endHeld ends an instance that waits for its key file and for which a stop
// was asked. A process is stopped only when the record proves it. Without the
// proof, nothing gets a signal, and the record ends as left running (D113).
func (m *Manager) endHeld(held *instance) {
	log := m.log.With("instance", held.id, "pid", held.identity.PID)
	ran := m.procs.Alive(held.identity)
	stopFailed := false
	if m.stampProves(held) {
		err := m.stopEngine(held)
		switch {
		case errors.Is(err, proc.ErrIdentityMismatch):
			ran = false // The process ID belongs to another process now.
		case err == nil || m.groupNotChecked(held, err):
			if ran {
				log.Info("stopped an engine that waited for its key file")
			}
		default:
			stopFailed = true
			log.Warn("the fleet could not stop an engine that waits for its key file; the process may still run",
				"error", err.Error())
		}
	}
	// The record ends as an instance of a daemon that starts again does. The
	// stop of a proven process was tried above, so endRestored signals only
	// what it proves.
	next := m.restored(*held.record)
	next.stopRule.Grace = 0
	m.endRestored(next, heldStopWhy)
	// A failed stop is warned above or in endRestored. The end line is written
	// only when no stop of this engine reported an error.
	if !ran && !stopFailed && next.stopErr == nil && !isLeft(next) {
		log.Info("an engine that waited for its key file had ended before its stop")
	}
	m.settleHeld(held, next)
}

// settleHeld gives the held instance the end of the record next, and keeps the
// instance in the list. The caller of Stop reads its snapshot and its stop
// error after done closes.
func (m *Manager) settleHeld(held, next *instance) {
	if f := next.snap.Failure; f != nil && f.Code == apitypes.FailureEndedWhileAway &&
		strings.HasPrefix(f.Message, endedAwayMessage) {
		f.Message = endedHeldMessage + strings.TrimPrefix(f.Message, endedAwayMessage)
	}
	now := m.clock.Now()
	m.mu.Lock()
	next.snap.StopReason = held.snap.StopReason
	if held.stopAsked && next.stopErr == nil && !isLeft(next) {
		// A stop that was asked for and is done has no failure, as for every
		// stop.
		next.snap.Failure = nil
	}
	held.snap = next.snap
	held.tree = next.tree
	held.stopErr = next.stopErr
	held.record = nil
	m.trimLocked()
	m.queueLocked(held, now, true)
	if isLeft(held) {
		m.followLeft(held)
	}
	m.mu.Unlock()
	m.commit()
}
