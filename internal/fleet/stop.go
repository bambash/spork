package fleet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

const (
	// removeTries is how often the fleet tries to remove a file of an
	// instance. A process that was just stopped can hold its files for a
	// moment on Windows.
	removeTries = 5
	// removePause is the time between two tries.
	removePause = 200 * time.Millisecond
)

// RequestStop starts the stop of an instance and returns at once, with the
// instance in the state stopping. The watcher of the instance ends the
// process tree, and the end arrives as an event.
//
// For an instance whose stop is under way, RequestStop changes nothing and
// returns the instance as it is. So does it for an instance that has ended,
// with one exception: when an earlier stop could not confirm the end of the
// process, RequestStop tries the stop again in the background. The state
// does not change for that; a confirmed end arrives as an event.
func (m *Manager) RequestStop(id string) (apitypes.Instance, error) {
	_, snap, _, err := m.requestStop(id, "")
	return snap, err
}

// Stop stops an instance and returns when its whole process tree is gone.
// It returns nil at once for an instance that has ended.
//
// When ctx ends first, Stop returns the error of ctx, and the stop goes on.
// When Spork cannot confirm that the processes have ended, Stop returns that
// error, and the instance is marked with the failure code stop_failed. A
// later call tries the stop again.
func (m *Manager) Stop(ctx context.Context, id string) error {
	return m.stopFor(ctx, id, "")
}

// StopAll stops every instance that has not ended, and returns when the
// process tree of each one is gone. It returns the first error, and it goes
// on with the others. The daemon calls it when a stop asked for the unload
// of every engine.
func (m *Manager) StopAll(ctx context.Context) error {
	m.mu.Lock()
	var ids []string
	for _, in := range m.list {
		if isActive(in.snap.State) {
			ids = append(ids, in.snap.ID)
		}
	}
	m.mu.Unlock()
	var err error
	for _, id := range ids {
		if stopErr := m.Stop(ctx, id); stopErr != nil && err == nil {
			err = stopErr
		}
	}
	return err
}

// stopFor is Stop with the stop reason that the snapshot gets when this call
// asks for the stop: one of the apitypes.StopReason constants, or empty.
func (m *Manager) stopFor(ctx context.Context, id, reason string) error {
	in, _, wait, err := m.requestStop(id, reason)
	if err != nil {
		return err
	}
	select {
	case <-wait:
	case <-ctx.Done():
		return fmt.Errorf("stop the instance %s: %w", id, ctx.Err())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case in.stopErr != nil:
		return fmt.Errorf("stop the instance %s: %w", id, in.stopErr)
	case isActive(in.snap.State):
		// The watcher returned because the Manager closes. The engine goes
		// on: see Close.
		return fmt.Errorf("stop the instance %s: %w", id, ErrClosed)
	}
	return nil
}

// requestStop marks the instance as stopping and wakes its watcher, or
// starts a stop that tries again. wait is closed when the stop is over.
// reason becomes the stop reason of the snapshot when this call asks for the
// stop; a stop that was asked for before keeps its reason.
func (m *Manager) requestStop(id, reason string) (in *instance, snap apitypes.Instance, wait <-chan struct{}, err error) {
	now := m.clock.Now()
	m.mu.Lock()
	in = m.findLocked(id)
	switch {
	case in == nil:
		m.mu.Unlock()
		return nil, apitypes.Instance{}, nil, errInstanceNotFound(id)
	case !isActive(in.snap.State) && in.stopErr != nil:
		if m.closed {
			m.mu.Unlock()
			return nil, apitypes.Instance{}, nil, ErrClosed
		}
		if in.retrying == nil {
			in.retrying = make(chan struct{})
			m.work.Add(1)
			go m.retryStop(in, in.retrying)
			// The page learns at once that a try runs. The event leaves
			// after the lock is released.
			in.setRetrying(true)
			m.queueLocked(in, now, false)
		}
		snap, wait = cloneSnapshot(in.snap), in.retrying
		m.mu.Unlock()
		m.flush()
		return in, snap, wait, nil
	case !isActive(in.snap.State) || in.stopAsked:
		snap = cloneSnapshot(in.snap)
		m.mu.Unlock()
		return in, snap, in.done, nil
	case m.closed:
		m.mu.Unlock()
		return nil, apitypes.Instance{}, nil, ErrClosed
	}
	in.snap.StopReason = reason
	m.markStopLocked(in, now)
	snap = cloneSnapshot(in.snap)
	// Close must not return before the save below, as in SetPolicy.
	m.work.Add(1)
	m.mu.Unlock()
	defer m.work.Done()

	m.log.Info("a stop of an instance was asked for", "instance", id)
	// The state file says stopping before the watcher asks the process to
	// stop. A daemon that ends during the stop then leaves a record that the
	// next daemon stops, and not a ready engine that it takes over. A save
	// reads the newest state, so a watcher that ran first would also make
	// the file skip stopping.
	m.commit()
	in.wake()
	return in, snap, in.done, nil
}

// errNotProven is the error of a stop of a recorded process that the record
// does not prove. No process got a signal.
var errNotProven = errors.New("the record does not prove that the process is the engine")

// stopRecorded stops the first process of a record of an earlier daemon, and
// its group. It is the only way to stop such a process. It signals nothing
// unless stampProves holds, and proc.Stop compares the identity again at the
// moment of the end.
//
// The earlier daemon started the process, so this process manager does not
// know it as its own. FromStart tells it that the identity is a root from
// Start: without it the engine would be ended at once and never asked to stop.
func (m *Manager) stopRecorded(ctx context.Context, in *instance) error {
	if !m.stampProves(in) {
		return errNotProven
	}
	return m.procs.Stop(ctx, in.identity, proc.StopOptions{
		Grace:     in.stopRule.Grace,
		Helper:    m.helper,
		FromStart: in.fromStart,
	})
}

// retryStop stops the process of an instance again, after an earlier stop
// could not confirm its end. It closes done when it is over.
func (m *Manager) retryStop(in *instance, done chan struct{}) {
	defer m.work.Done()
	m.log.Info("the fleet tries again to stop an engine whose end it could not confirm",
		"instance", in.id, "pid", in.identity.PID)
	var err error
	if in.restored {
		err = m.stopRecorded(m.ctx, in)
	} else {
		// This daemon started the process, or proved it when it took the engine
		// over, and has watched it since.
		err = m.procs.Stop(m.ctx, in.identity, proc.StopOptions{
			Grace:     in.stopRule.Grace,
			Helper:    m.helper,
			FromStart: in.fromStart,
		})
	}
	if errors.Is(err, proc.ErrIdentityMismatch) || m.groupNotChecked(in, err) {
		// The process ID belongs to another process now, so the engine has
		// ended. Or proc stopped the tree, and no stop can check the group.
		err = nil
	}
	pid := in.identity.PID
	if err == nil && in.restored {
		// The first process of a restored instance does not lead to the
		// processes that it left. Only the record names them.
		end := m.endTree(m.ctx, in)
		pid, err = end.pid, end.err
	}
	if err == nil {
		m.removeFiles(in)
	}
	// The texts read the process table, so they are built with no lock held.
	note, text := "", ""
	if err != nil {
		note, text = m.stopFailure(in, pid, err)
	}
	// The result is in the instance and in the state file before done
	// closes, so a caller of Stop reads it. The try is over in the instance
	// before its event leaves, so a DELETE that follows the event starts a
	// new try. A newer try has its own channel, and this one leaves it alone.
	defer func() {
		m.mu.Lock()
		if in.retrying == done {
			in.retrying = nil
		}
		close(done)
		m.mu.Unlock()
	}()
	now := m.clock.Now()
	m.mu.Lock()
	if err != nil && m.ctx.Err() != nil {
		// The Manager closed in the middle of the stop. The reason of the
		// first failed stop stays. The page reads that the try is over.
		in.setRetrying(false)
		m.mu.Unlock()
		return
	}
	if err != nil {
		in.setUnconfirmed(err, text)
		in.setStopNote(note)
		in.retrying = nil
		m.queueLocked(in, now, true)
		m.mu.Unlock()
		m.log.Warn("the fleet could not stop an engine again; the process may still run",
			"instance", in.id, "pid", in.identity.PID, "error", maskText(in.Key, err.Error()))
		m.commit()
		return
	}
	in.setUnconfirmed(nil, "")
	in.retrying = nil
	confirmEndLocked(in, "", "")
	m.trimLocked()
	m.queueLocked(in, now, true)
	m.mu.Unlock()
	m.log.Info("stopped an engine whose end the fleet could not confirm before", "instance", in.id)
	m.commit()
}

// confirmEndLocked changes the failure of an instance whose end a stop has
// now confirmed. A failure with the code stop_failed gets the given code and
// message, or goes when code is empty: the stop was asked for, and it is
// done now. Any other failure keeps its code and says that the end is
// confirmed. The caller holds the mutex of the Manager, or is the only
// goroutine that knows the instance.
func confirmEndLocked(in *instance, code, message string) {
	failure := in.snap.Failure
	switch {
	case failure == nil:
	case failure.Code == apitypes.FailureStopFailed && code == "":
		in.snap.Failure = nil
	case failure.Code == apitypes.FailureStopFailed:
		failure.Code = code
		failure.Message = message
	default:
		failure.Message = joinSentences(withoutStopNote(failure.Message), endConfirmedNote)
	}
}

// endConfirmedNote ends the message of a failure whose stop failed first
// and worked later.
const endConfirmedNote = "A later stop confirmed that the process has ended."

// markStopLocked records that Spork asked for the stop of the instance, and
// queues the event. The caller holds the mutex. After it has released the
// mutex, it saves the state file with commit, and only then wakes the
// watcher.
func (m *Manager) markStopLocked(in *instance, now time.Time) {
	in.stopAsked = true
	in.snap.State = apitypes.InstanceStopping
	m.queueLocked(in, now, true)
}

// removeFiles removes the files that the plan wrote into the instance
// folder, the key file among them, and then the folder when it is empty.
// The fleet calls it when the engine process is gone.
//
// The paths of an instance that was read from the state file come from that
// file. So removeFiles touches only a file inside a folder that is directly
// inside the folder of the instances.
func (m *Manager) removeFiles(in *instance) {
	if in.dir == "" || filepath.Dir(in.dir) != m.layout.InstancesDir() {
		if in.dir != "" {
			m.log.Warn("the fleet leaves the files of an instance alone, because its folder is not in the folder of the instances",
				"instance", in.id)
		}
		return
	}
	for _, file := range in.files {
		rel, err := filepath.Rel(in.dir, file)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			m.log.Warn("the fleet leaves a file of an instance alone, because it is not in the instance folder",
				"instance", in.id)
			continue
		}
		if err := m.remove(file); err != nil {
			m.log.Warn("the fleet could not remove a file of an instance that has ended; the file can hold the key of that engine",
				"instance", in.id, "file", file, "error", err.Error())
		}
	}
	// The folder goes only when nothing else is in it. An engine can leave
	// files of its own there, and they are not the fleet's to remove.
	entries, err := os.ReadDir(in.dir)
	if err != nil || len(entries) > 0 {
		return
	}
	if err := m.remove(in.dir); err != nil {
		m.log.Warn("the fleet could not remove the empty folder of an instance that has ended",
			"instance", in.id, "error", err.Error())
	}
}

// remove removes one file and tries again for a short time when the system
// refuses. A file that is not there counts as removed.
func (m *Manager) remove(path string) error {
	var err error
	for try := 1; ; try++ {
		err = os.Remove(path)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if try == removeTries || m.clock.Sleep(m.ctx, removePause) != nil {
			return err
		}
	}
}
