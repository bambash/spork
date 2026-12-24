package daemon

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
)

// errSearchFault is the error of a search that panicked. The log holds the
// type of the fault, never a value.
var errSearchFault = errors.New("the search for the engine copy failed")

// engineSearch is one running search for the copy of an engine. in and err
// are set before done is closed, and no caller reads them before that.
type engineSearch struct {
	done chan struct{}
	in   fleet.Install
	err  error
}

// joinSearch returns the running search of the engine, or starts one. It
// starts no search after life has ended. The caller does not hold mu.
func (f *foundInstalls) joinSearch(id engine.ID) (*engineSearch, error) {
	f.searchMu.Lock()
	defer f.searchMu.Unlock()
	if s, ok := f.searches[id]; ok {
		return s, nil
	}
	if err := f.life.Err(); err != nil {
		return nil, fmt.Errorf("find a copy of the engine %q: %w", id, err)
	}
	s := &engineSearch{done: make(chan struct{})}
	f.searches[id] = s
	f.running.Add(1)
	go f.runSearch(id, s)
	return s, nil
}

// runSearch is the goroutine of one search. It leaves the map before it gives
// mu back, so a caller that comes after a change of the folders never joins a
// search of the old ones. A panic in the search gives its callers an error,
// and the engine can be searched again at the next call.
func (f *foundInstalls) runSearch(id engine.ID, s *engineSearch) {
	defer f.running.Done()
	defer close(s.done)
	f.mu.Lock()
	defer f.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			// The stack tells where the fault is. The value does not go in the log:
			// it can hold a path or a name of the model.
			f.log.Error("the search for an engine copy failed", "engine", id, "fault", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
			s.in, s.err = fleet.Install{}, fmt.Errorf("find a copy of the engine %q: %w", id, errSearchFault)
		}
		// Delete before mu is unlocked. A call after setDirs returned must not find
		// a search of the old folders: it would join it, because done is still open.
		f.searchMu.Lock()
		delete(f.searches, id)
		f.searchMu.Unlock()
	}()
	s.in, s.err = f.findLocked(f.life, id)
}

// close ends the searches that run and waits for them. When no search runs,
// it returns at once. Otherwise the wait ends when both ctx and closeGrace have
// ended, and then it returns an error if a search still runs. A search sees the
// end of life between its probes, so it ends within about one probe.
func (f *foundInstalls) close(ctx context.Context) error {
	// end is called under searchMu, so no search starts after the wait below
	// begins.
	f.searchMu.Lock()
	f.end()
	running := len(f.searches) > 0
	f.searchMu.Unlock()
	if !running {
		return nil
	}
	idle := make(chan struct{})
	go func() {
		f.running.Wait()
		close(idle)
	}()
	grace := time.NewTimer(closeGrace)
	defer grace.Stop()
	ctxDone := ctx.Done()
	graceDone := grace.C
	for ctxDone != nil || graceDone != nil {
		select {
		case <-idle:
			return nil
		case <-ctxDone:
			ctxDone = nil
		case <-graceDone:
			graceDone = nil
		}
	}
	select {
	case <-idle:
		return nil
	default:
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait for the search for an engine copy: %w", err)
	}
	return errors.New("wait for the search for an engine copy: the search did not end in time")
}
