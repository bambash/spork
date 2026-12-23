package fleet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

const (
	// firstPause is the pause after the first question to the engine. The
	// pause doubles after each question, up to maxPause.
	firstPause = 200 * time.Millisecond
	maxPause   = 2 * time.Second
	// eventInterval is the shortest time between two events of one instance
	// that carry no change of the state: four events a second at most.
	eventInterval = 250 * time.Millisecond
	// failedLoadWait is how long the watcher waits for an engine to end by
	// itself after it reported a failed load. Such an engine usually ends a
	// moment later, and its own exit code says more about the failure than
	// the code of a process that Spork ended.
	failedLoadWait = 3 * time.Second
)

// cause is why the watcher stopped asking the engine how far it is.
type cause int

const (
	// causeWoken: the process has ended, somebody asked for the stop, or
	// the Manager closes.
	causeWoken cause = iota
	// causeReady: the engine serves requests.
	causeReady
	// causeTimeout: the readiness timeout of the plan is over.
	causeTimeout
	// causeLoadFailed: the engine reported that the load failed.
	causeLoadFailed
)

// exit is how an engine process ended.
type exit struct {
	// code is the exit code. It means something only when known is true.
	code  int
	known bool
}

// watch follows one instance from its start to its end. It is the one
// goroutine that asks the engine, sees its process end, and stops it, so no
// two goroutines ever act on one engine process.
func (m *Manager) watch(in *instance) {
	defer m.work.Done()
	defer close(in.done)

	exited := make(chan exit, 1)
	// The count of the watcher is held here, so this one more goroutine
	// cannot start after Close has stopped waiting.
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		m.awaitExit(in, exited)
	}()

	// An engine that the fleet took over is ready already, and its load
	// time was over long ago.
	why := causeReady
	if !in.attached {
		why = m.awaitReady(in)
	}
	switch why {
	case causeReady:
		if reader, ok := in.adapter.(engine.FaultReader); ok {
			// The watcher holds a count of m.work, so Close still waits.
			m.work.Add(1)
			go m.followFaults(in, reader)
		}
		// After ready, the watcher waits: for the process to end, for a
		// stop, for the end of the Manager, or for the idle time of the
		// policy (see serve).
		m.serve(in)
	case causeLoadFailed:
		_ = m.clock.Sleep(in.wakeCtx, failedLoadWait)
	case causeWoken, causeTimeout:
	}

	// One of these holds now: the process has ended, somebody asked for the
	// stop, the load is over with no success, or the Manager closes.
	select {
	case ended := <-exited:
		m.finish(in, why, &ended, m.endLeft(in))
		return
	default:
	}
	m.mu.Lock()
	asked := in.stopAsked
	m.mu.Unlock()
	if m.ctx.Err() != nil && !asked {
		// The Manager closes, nobody asked for the stop, and the engine goes
		// on: see Close.
		return
	}
	err := m.stopEngine(in)
	switch {
	case err == nil:
	case errors.Is(err, proc.ErrIdentityMismatch):
		// The process ID belongs to another process now, so the engine has
		// ended. That other process is not ours to stop.
		err = nil
	case m.groupNotChecked(in, err):
		err = nil
	case m.ctx.Err() != nil:
		// The Manager closed, and the hard end failed too. The state file
		// still names the instance, and the next daemon ends its process.
		return
	}
	m.finish(in, why, nil, err)
}

// stopEngine stops the process tree of the instance. The stop runs under the
// context of the Manager and not under the one of a caller: the caller of
// RequestStop does not wait for it.
//
// While the Manager closes, the grace time fits in the time that Close has
// left (see closeGrace). When Close runs out of time, it cancels the context
// of the Manager, and the stop under way returns with no process ended.
// stopEngine then ends the tree at once, under a context of its own with the
// limit closeReserve, so the engine does not outlive the daemon.
func (m *Manager) stopEngine(in *instance) error {
	opts := proc.StopOptions{
		Grace:     m.closeGrace(in),
		Helper:    m.helper,
		FromStart: in.fromStart,
	}
	err := m.procs.Stop(m.ctx, in.identity, opts)
	if err == nil || m.ctx.Err() == nil {
		return err
	}
	m.log.Warn("the fleet closes before the engine has stopped, so it ends the engine now",
		"instance", in.id, "pid", in.identity.PID)
	ctx, cancel := context.WithTimeout(context.Background(), closeReserve)
	defer cancel()
	opts.Grace = 0
	return m.procs.Stop(ctx, in.identity, opts)
}

// endLeft ends what is left of the group of an engine whose first process has
// ended by itself, and returns why the fleet cannot confirm that the group is
// empty, or nil. A worker can outlive the first process and keep its memory.
// The stop has no grace time: proc asks no member of a group to stop. While
// the Manager closes, it runs again under closeReserve, as in stopEngine.
func (m *Manager) endLeft(in *instance) error {
	if in.identity.Group == "" {
		return nil
	}
	m.log.Info("the first process of an engine has ended; the fleet ends the processes that it left",
		"instance", in.id, "pid", in.identity.PID)
	opts := proc.StopOptions{Helper: m.helper, FromStart: in.fromStart}
	err := m.procs.Stop(m.ctx, in.identity, opts)
	if err != nil && m.ctx.Err() != nil {
		ctx, cancel := context.WithTimeout(context.Background(), closeReserve)
		err = m.procs.Stop(ctx, in.identity, opts)
		cancel()
	}
	if err == nil || errors.Is(err, proc.ErrIdentityMismatch) || m.groupNotChecked(in, err) {
		return nil
	}
	return err
}

// groupNotChecked reports whether err says only that the group of the engine
// cannot be checked, and logs it. proc returns proc.ErrGroupNotFound after it
// has stopped the tree, and no later stop can check that group either. So the
// engine counts as ended: a place that no check can free blocks every load.
func (m *Manager) groupNotChecked(in *instance, err error) bool {
	if !errors.Is(err, proc.ErrGroupNotFound) {
		return false
	}
	m.log.Warn("the fleet cannot check for processes that an engine started; it counts the engine as ended",
		"instance", in.id, "pid", in.identity.PID)
	return true
}

// closeGrace returns the grace time of a stop of the instance: the one of
// its stop rule. While the Manager closes with a deadline, it is at most the
// time left until that deadline less closeReserve, and not less than zero.
func (m *Manager) closeGrace(in *instance) time.Duration {
	grace := in.stopRule.Grace
	now := m.clock.Now()
	m.mu.Lock()
	closed, by := m.closed, m.closeBy
	m.mu.Unlock()
	if !closed || by.IsZero() {
		return grace
	}
	left := max(by.Sub(now)-closeReserve, 0)
	if grace <= left {
		return grace
	}
	m.log.Info("the fleet closes, so the stop of the engine gets only the time that is left",
		"instance", in.id, "grace", left, "stop_rule_grace", grace)
	return left
}

// awaitExit waits for the engine process to end. It then puts the exit into
// the channel and wakes the watcher. It returns with no exit when the
// Manager closes first.
func (m *Manager) awaitExit(in *instance, exited chan<- exit) {
	warned := false
	for {
		code, known, err := m.procs.Wait(m.ctx, in.identity)
		if err == nil {
			exited <- exit{code: code, known: known}
			in.wake()
			return
		}
		if m.ctx.Err() != nil {
			return
		}
		// The system cannot wait for the process. Look at it now and then.
		if !warned {
			warned = true
			m.log.Warn("the fleet cannot wait for an engine process; it looks at the process every few seconds",
				"instance", in.id, "pid", in.identity.PID, "error", err.Error())
		}
		if !m.procs.Alive(in.identity) {
			exited <- exit{}
			in.wake()
			return
		}
		if m.clock.Sleep(m.ctx, maxPause) != nil {
			return
		}
	}
}

// awaitReady asks the engine how far its load is, with a growing pause,
// until the engine is ready, the load is over with no success, or the
// watcher is woken.
//
// The time limit is the readiness timeout of the plan, as it is. A manager
// that gives up before the engine's own timeout ends a healthy load.
func (m *Manager) awaitReady(in *instance) cause {
	deadline := in.started.Add(in.readyTimeout)
	pause := firstPause
	for {
		if in.wakeCtx.Err() != nil {
			return causeWoken
		}
		readiness, err := in.adapter.Ready(in.wakeCtx, in.Endpoint)
		switch {
		case in.wakeCtx.Err() != nil:
			return causeWoken
		case err != nil:
			// The engine gave an answer that the adapter cannot read. The
			// next answer can be a good one.
			m.log.Debug("the engine gave no answer that the adapter can read",
				"instance", in.id, "error", maskText(in.Key, err.Error()))
		default:
			switch m.record(in, readiness) {
			case engine.StateReady:
				return causeReady
			case engine.StateFailed:
				return causeLoadFailed
			case engine.StateStarting, engine.StateLoading:
			}
		}
		left := deadline.Sub(m.clock.Now())
		if left <= 0 {
			return causeTimeout
		}
		if m.clock.Sleep(in.wakeCtx, min(pause, left)) != nil {
			return causeWoken
		}
		pause = min(2*pause, maxPause)
	}
}

// record takes one answer of the engine into the snapshot, and sends the
// event of the change. It returns the state that the answer names, or
// "starting" for an answer that changes nothing.
//
// The state only moves forward. An engine that does not answer for a
// moment reads as "starting", and that answer changes nothing in an
// instance that loads.
func (m *Manager) record(in *instance, readiness engine.Readiness) engine.State {
	now := m.clock.Now()
	detail := maskText(in.Key, readiness.Detail)
	if readiness.State == engine.StateReady {
		// The save of the state ready below also writes the tree.
		m.recordTree(in)
	}

	m.mu.Lock()
	if in.stopAsked {
		// A stop is on its way. The watcher is woken, and the state is not
		// the watcher's to change any more.
		m.mu.Unlock()
		return engine.StateStarting
	}
	current := in.snap.State
	if readiness.State == engine.StateStarting && current != apitypes.InstanceStarting {
		m.mu.Unlock()
		return engine.StateStarting
	}

	if progress, known := readiness.Progress.Get(); known && !math.IsNaN(progress) {
		progress = min(max(progress, 0), 1)
		if in.snap.Progress == nil || *in.snap.Progress != progress {
			in.snap.Progress = &progress
			in.changed = true
		}
	} else if in.snap.Progress != nil {
		in.snap.Progress = nil
		in.changed = true
	}
	if in.snap.Detail != detail {
		in.snap.Detail = detail
		in.changed = true
	}
	if readiness.ContextLength > 0 && in.snap.ContextLength != readiness.ContextLength {
		in.snap.ContextLength = readiness.ContextLength
		in.changed = true
	}
	// The switch is known only with the answer that says ready. The adapter
	// asks for it once per load, and the answer that comes after is not
	// polled again.
	if readiness.State == engine.StateReady && in.snap.ThinkingSwitch != readiness.ThinkingOff {
		in.snap.ThinkingSwitch = readiness.ThinkingOff
		in.changed = true
	}

	next := current
	switch readiness.State {
	case engine.StateLoading:
		if current == apitypes.InstanceStarting {
			next = apitypes.InstanceLoading
		}
	case engine.StateReady:
		next = apitypes.InstanceReady
		// A load that became ready clears the mark of a failed load of the
		// model.
		delete(m.marks, Want{Model: in.snap.Model, Recipe: in.snap.Recipe})
		readyAt := now.UTC()
		seconds := math.Round(now.Sub(in.started).Seconds()*1000) / 1000
		in.snap.ReadyAt = &readyAt
		in.snap.LoadSeconds = &seconds
	case engine.StateStarting, engine.StateFailed:
		// A failed load keeps its state until the process is gone: the
		// watcher ends the process and then marks the instance as failed.
	}
	stateChanged := next != current
	in.snap.State = next
	// A change of the state goes out at once. A change of the progress
	// alone waits until the last event is old enough, and then goes out
	// with the next answer.
	if stateChanged || (in.changed && now.Sub(in.lastEvent) >= eventInterval) {
		m.queueLocked(in, now, stateChanged)
	}
	m.mu.Unlock()

	if stateChanged {
		m.log.Info("an instance changed its state", "instance", in.id, "state", string(next))
		m.commit()
	} else {
		m.flush()
	}
	return readiness.State
}

// finish marks the instance as ended and tells everybody. ended is the exit
// of a process that ended by itself, or nil for a process that Spork ended.
// stopErr is why Spork could not confirm the end of the process, or nil.
//
// A stop that somebody asked for wins: an instance in the state stopping
// ends as stopped, also when its load failed or its time ran out first. A
// stop can be asked for while finish runs, so the second lock section looks
// at it again.
//
// A failed instance whose engine gave no detail takes its detail from the
// end of the engine log, as failureDetail says.
//
// A load on demand that failed before its model was ready marks the model
// (see marksLoad), and the model that its swap stopped starts again (see
// bringBack).
func (m *Manager) finish(in *instance, why cause, ended *exit, stopErr error) {
	now := m.clock.Now()

	m.mu.Lock()
	asked := in.stopAsked
	detail := in.snap.Detail
	wasReady := in.snap.ReadyAt != nil
	m.mu.Unlock()

	// stopFailure is the failure of an instance that ends as stopped after a
	// stop that Spork could not confirm. It is nil when the stop worked.
	var stopFailure *apitypes.InstanceFailure
	note := ""
	text := ""
	if stopErr != nil {
		// The texts read the process table, so they are built with no lock held.
		note, text = m.stopFailure(in, in.identity.PID, stopErr)
		stopFailure = m.failure(in, apitypes.FailureStopFailed, nil, note)
		m.log.Warn("the fleet could not stop an engine; the process may still run",
			"instance", in.id, "pid", in.identity.PID, "error", maskText(in.Key, stopErr.Error()))
	}

	state := apitypes.InstanceFailed
	var failure *apitypes.InstanceFailure
	switch {
	case asked:
		state = apitypes.InstanceStopped
		failure = stopFailure
	case why == causeLoadFailed:
		failure = m.failure(in, apitypes.FailureLoadFailed, ended, loadFailedMessage(detail))
	case ended == nil && why == causeTimeout:
		failure = m.failure(in, apitypes.FailureReadyTimeout, nil,
			fmt.Sprintf("The model was not ready after %s, which is the time that this engine gets for a load. Spork ended the engine.",
				in.readyTimeout.Round(time.Second)))
	default:
		failure = m.failure(in, apitypes.FailureEngineExited, ended, exitedMessage(ended, wasReady))
	}
	if stopErr != nil && state == apitypes.InstanceFailed {
		failure.Message = joinSentences(failure.Message, note)
	}
	if stopErr == nil {
		// The engine can read its key file at any time while it runs, so
		// the files go only now that the process is gone.
		m.removeFiles(in)
	}

	stoppedAt := now.UTC()
	m.mu.Lock()
	if in.stopAsked && state == apitypes.InstanceFailed {
		// The stop was asked for after the first look, and the instance is
		// in the state stopping now.
		state = apitypes.InstanceStopped
		failure = stopFailure
	}
	in.snap.State = state
	in.snap.StoppedAt = &stoppedAt
	if fault := in.snap.EngineFault; fault != nil {
		// The engine does not run after the end. The other numbers stay, so a
		// person can read them after the end.
		stopped := *fault
		stopped.Phase = apitypes.EngineFaultStopped
		in.snap.EngineFault = &stopped
	}
	in.snap.Failure = failure
	if state == apitypes.InstanceFailed && in.snap.Detail == "" && failure != nil {
		// The engine said nothing about its end. Its log often does.
		in.snap.Detail = failureDetail(in.Key, failure.LogTail)
	}
	in.setUnconfirmed(stopErr, text)
	// A load that failed before its model was ready: a load on demand marks
	// the model, and the model that its swap stopped comes back, unless
	// another start took the place since.
	var comeback *comebackTarget
	if state == apitypes.InstanceFailed && !wasReady {
		if in.onDemand && marksLoad(failure) {
			m.markLocked(Want{Model: in.snap.Model, Recipe: in.snap.Recipe}, loadMark{basis: in.basis, failure: *loadErrorOf(in.snap)})
		}
		if in.comeback != nil && in.seq == m.startSeq && !m.closed {
			comeback = in.comeback
		}
	}
	m.trimLocked()
	m.queueLocked(in, now, true)
	m.mu.Unlock()

	attrs := []any{"instance", in.id, "state", string(state)}
	if failure != nil {
		attrs = append(attrs, "code", failure.Code, "class", failure.Class)
	}
	m.log.Info("an instance has ended", attrs...)
	m.commit()
	if comeback != nil {
		// The failure is out already, so the gateway request that caused
		// the swap gets its answer while the model comes back.
		m.bringBack(comeback, in.seq)
	}
}

// failure builds the failure of an instance: the class of the exit, the
// code, the message and the end of the log.
//
// The class comes from the adapter only for a process that ended by itself
// with a known exit code. The exit code of a process that Spork ended says
// nothing about the engine.
func (m *Manager) failure(in *instance, code string, ended *exit, message string) *apitypes.InstanceFailure {
	tail, err := readTail(in.logFile, failureLogLines)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.log.Warn("the fleet could not read the end of an engine log", "instance", in.id, "error", err.Error())
	}
	// The mask comes first: no line leaves this function with the key.
	tail = maskLines(in.Key, tail)
	class := engine.ExitUnknown
	if ended != nil && ended.known {
		class = in.adapter.ClassifyExit(ended.code, joinLines(tail))
	}
	return &apitypes.InstanceFailure{
		Class:   string(class),
		Code:    code,
		Message: message,
		LogTail: tail,
		Advice:  m.adviceOfFailure(in, code, class, ended, tail),
	}
}

// joinLines returns the lines as one text, as an adapter reads a log.
func joinLines(lines []string) string {
	size := 0
	for _, line := range lines {
		size += len(line) + 1
	}
	text := make([]byte, 0, size)
	for _, line := range lines {
		text = append(text, line...)
		text = append(text, '\n')
	}
	return string(text)
}

func loadFailedMessage(detail string) string {
	if detail == "" {
		return "The engine reported that the load failed, and gave no reason."
	}
	return "The engine reported that the load failed: " + detail
}

func exitedMessage(ended *exit, wasReady bool) string {
	when := "before the model was ready"
	if wasReady {
		when = "while it served the model"
	}
	if ended == nil || !ended.known {
		return "The engine process ended " + when + ". Its exit code is not known."
	}
	return fmt.Sprintf("The engine process ended %s, with the exit code %d.", when, ended.code)
}
