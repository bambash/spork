package fleet

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

const (
	// faultPause is the pause between two questions to an engine that may
	// have failed.
	faultPause = time.Second
	// faultWindow is how long the fleet asks after an engine reported an
	// error. An engine that ends first frees its memory, and serves no
	// request meanwhile.
	faultWindow = time.Minute
	// faultAskLimit bounds one question.
	faultAskLimit = 5 * time.Second
	// maxFaultLine is the longest log line that is read. A longer one is no
	// sign of a fault.
	maxFaultLine = 64 << 10
)

// faultLog reads the whole lines that were added to a log since the last read.
type faultLog struct {
	path   string
	offset int64
	skip   bool // the rest of a line over maxFaultLine is passed over
}

// next calls emit for each whole line that was added since the last read. A
// line that is still written has no newline yet, so it waits for the next read.
func (l *faultLog) next(emit func(line string)) error {
	file, err := os.Open(l.path)
	if err != nil {
		return fmt.Errorf("read the engine log: %w", err)
	}
	defer file.Close()
	if _, err := file.Seek(l.offset, io.SeekStart); err != nil {
		return fmt.Errorf("read the engine log: %w", err)
	}
	r := bufio.NewReaderSize(file, maxFaultLine)
	for {
		part, err := r.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			l.offset += int64(len(part))
			l.skip = true
			continue
		case errors.Is(err, io.EOF):
			// The engine still writes this line. The next read gets it whole.
			return nil
		case err != nil:
			return fmt.Errorf("read the engine log: %w", err)
		}
		l.offset += int64(len(part))
		if l.skip {
			l.skip = false
			continue
		}
		emit(strings.TrimRight(string(part), "\r\n"))
	}
}

// faultState is what the signs and the answers say about one engine.
type faultState struct {
	phase  apitypes.EngineFaultPhase
	count  int
	reason string
	// down is true from a failure until the engine serves again.
	down bool
	// until is the end of the time in which a reported error is checked.
	until time.Time
}

// fell counts a failure, unless the engine is already down.
func (s *faultState) fell(phase apitypes.EngineFaultPhase) {
	if !s.down {
		s.count++
	}
	s.down, s.phase, s.until = true, phase, time.Time{}
}

// sign applies the reading of one log line.
func (s *faultState) sign(sign engine.FaultSign, now time.Time) {
	switch sign.Kind {
	case engine.FaultSuspected:
		if !s.down {
			s.reason, s.until = sign.Reason, now.Add(faultWindow)
		}
	case engine.FaultEnded, engine.FaultRestarting:
		if !s.down && !now.Before(s.until) {
			s.reason = "" // no error line came just before: the old reason is not of this failure
		}
		phase := apitypes.EngineFaultStopped
		if sign.Kind == engine.FaultRestarting {
			phase = apitypes.EngineFaultStarting
		}
		s.fell(phase)
		if s.reason == "" {
			s.reason = sign.Reason
		}
	case engine.FaultOver:
		s.down, s.until = false, time.Time{}
		if s.count > 0 {
			s.phase = apitypes.EngineFaultServing
		}
	}
}

// answered takes the state that the engine reports itself.
func (s *faultState) answered(state engine.State) {
	switch state {
	case engine.StateReady:
		if s.down {
			s.down, s.phase = false, apitypes.EngineFaultServing
		}
	case engine.StateStarting:
		s.fell(apitypes.EngineFaultStopped)
	case engine.StateLoading:
		s.fell(apitypes.EngineFaultStarting)
	}
}

// followFaults notices an engine that fails inside a request while its server
// goes on. It reads the log after each begin and end of a request, and asks
// the engine only after a sign of a failure. The log has one file per start,
// so it reads from the start of the file: a daemon that took the engine over
// then counts the same failures again.
func (m *Manager) followFaults(in *instance, reader engine.FaultReader) {
	defer m.work.Done()
	log := faultLog{path: in.logFile}
	var state faultState
	// The count of the state file. A daemon that takes the engine over
	// replays the log, and the log shows only the failures that have a line:
	// a failure that ended through a health answer has none. So the count
	// does not fall below the stored one.
	m.mu.Lock()
	var stored apitypes.InstanceEngineFault
	if f := in.snap.EngineFault; f != nil {
		stored = *f
	}
	m.mu.Unlock()
	first := true
	for in.wakeCtx.Err() == nil {
		now := m.clock.Now()
		if err := log.next(func(line string) {
			state.sign(reader.ReadFault(maskText(in.Key, line)), now)
		}); err != nil {
			m.log.Debug("the fleet cannot read the log of an engine", "instance", in.id)
		}
		if first {
			first = false
			if stored.Count > state.count {
				state.count = stored.Count
				if state.phase == "" {
					// A stored phase that is not serving is asked again: the
					// answer of the engine then sets the phase.
					state.phase = stored.Phase
					state.down = stored.Phase != apitypes.EngineFaultServing
				}
			}
		}
		if state.down || now.Before(state.until) {
			ctx, cancel := context.WithTimeout(in.wakeCtx, faultAskLimit)
			got, err := reader.Health(ctx, in.Endpoint)
			cancel()
			// No answer says nothing: a busy server can be slow.
			if err == nil {
				state.answered(got)
			}
		}
		m.noteFault(in, state, now)
		// A starting engine is polled while no request is in flight too: its
		// load ends by itself, and no request may come to show it. A stopped
		// engine is polled only for a request, because nothing else starts it.
		loading := state.down && state.phase == apitypes.EngineFaultStarting
		if now.Before(state.until) || loading || (state.down && m.inFlight(in.id) > 0) {
			_ = m.clock.Sleep(in.wakeCtx, faultPause)
			continue
		}
		// Nothing starts a stopped engine but a request, so the fleet waits
		// for the next one.
		select {
		case <-in.nudge:
		case <-in.wakeCtx.Done():
		}
	}
}

// noteFault puts the state of the engine into the snapshot, when it has a
// failure to show and the record changed. The caller holds no lock.
func (m *Manager) noteFault(in *instance, state faultState, now time.Time) {
	if state.count == 0 {
		return
	}
	next := &apitypes.InstanceEngineFault{
		Phase:   state.phase,
		Count:   state.count,
		LastAt:  now.UTC(),
		Message: state.reason,
	}
	if state.count >= 2 {
		if a, ok := m.adviseSafely(in, advisor.Input{
			GOOS:    runtime.GOOS,
			Engine:  in.engineID,
			Failure: advisor.FailureEngineFault,
		}); ok {
			next.Advice = adviceOf(a)
		}
	}

	m.mu.Lock()
	if m.closed || in.stopAsked || in.snap.State != apitypes.InstanceReady {
		m.mu.Unlock()
		return
	}
	old := in.snap.EngineFault
	if old != nil && old.Count >= next.Count {
		// A count that does not grow keeps the numbers that were noted before.
		next.Count, next.LastAt, next.Message, next.Advice = old.Count, old.LastAt, old.Message, old.Advice
		if old.Phase == next.Phase {
			m.mu.Unlock()
			return
		}
	}
	changed := old == nil || old.Count != next.Count || old.Phase != next.Phase
	in.snap.EngineFault = next
	m.queueLocked(in, now, true)
	m.mu.Unlock()
	m.commit()
	if changed {
		m.log.Warn("the engine of a loaded model failed inside a request",
			"instance", in.id, "phase", string(next.Phase), "count", next.Count)
	}
}
