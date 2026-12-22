package daemon

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/proc"
)

// demoStopFailures is the number of stops that the demo reports as failed for
// each engine that starts with the failure stop or load-stop.
const demoStopFailures = 2

// demoRetryPause is how long a reported stop waits before it returns, so that
// a person sees that a try runs.
const demoRetryPause = 1500 * time.Millisecond

// errDemoStop is the error that the demo returns for a stop that it reports as
// failed.
var errDemoStop = errors.New("the demo reports this stop as failed")

// demoProcs is the process manager of the demo. It reports the first stops of
// an engine as failed when the engine starts with the failure stop or
// load-stop. It ends the real process before it reports anything, so no
// process stays behind. Only the demo builds it.
type demoProcs struct {
	*proc.Manager
	pause time.Duration

	mu sync.Mutex
	// left holds the failed stops that each engine still reports.
	left map[proc.Identity]int
}

var _ fleet.Processes = (*demoProcs)(nil)

// newDemoProcs returns the process manager of the demo. It waits pause before
// each reported stop but the first.
func newDemoProcs(m *proc.Manager, pause time.Duration) *demoProcs {
	return &demoProcs{Manager: m, pause: pause, left: map[proc.Identity]int{}}
}

// fleetProcs returns the process manager of the fleet. The demo gets its
// manager that reports a failed stop. A daemon that is not the demo gets m.
func fleetProcs(demo bool, m *proc.Manager) fleet.Processes {
	if !demo {
		return m
	}
	return newDemoProcs(m, demoRetryPause)
}

// Start starts the process. When the arguments ask for a stop that the demo
// reports as failed, it records the failed stops of the engine.
func (d *demoProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	id, err := d.Manager.Start(ctx, spec)
	if err != nil {
		return id, err
	}
	if fake.StopFails(spec.Args) {
		d.mu.Lock()
		d.left[id] = demoStopFailures
		d.mu.Unlock()
	}
	return id, nil
}

// Stop ends the process with the process manager first, so the process ends
// whatever the demo reports. Then it reports the stop as failed while failures
// are left for the engine.
func (d *demoProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	if err := d.Manager.Stop(ctx, id, opts); err != nil && !errors.Is(err, proc.ErrIdentityMismatch) {
		return err
	}
	d.mu.Lock()
	key, ok := d.entryLocked(id)
	if !ok {
		d.mu.Unlock()
		return nil
	}
	n := d.left[key]
	if n == 0 {
		delete(d.left, key)
		d.mu.Unlock()
		return nil
	}
	d.left[key] = n - 1
	d.mu.Unlock()
	if n < demoStopFailures {
		// The pause runs without the mutex.
		t := time.NewTimer(d.pause)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errDemoStop
}

// entryLocked returns the key of the record of an engine that has the same
// identity as id. The caller holds d.mu.
func (d *demoProcs) entryLocked(id proc.Identity) (proc.Identity, bool) {
	for key := range d.left {
		if key.Same(id) {
			return key, true
		}
	}
	return proc.Identity{}, false
}
