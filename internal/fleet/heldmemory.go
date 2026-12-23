package fleet

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

const (
	// heldInterval is the time between two reads of a ready engine. One read of
	// the counters of Windows took 1.5 seconds on an RTX Spark.
	heldInterval = 60 * time.Second
	// heldStep is the smallest change that counts. The page shows a tenth of a GB.
	heldStep = 64 << 20
	// heldSlack is how far the engine may be above the GPU use of the whole
	// machine before the reading counts as wrong. The two are read at different moments.
	heldSlack = 1 << 30
)

// followHeld reads the memory of a ready engine now and every heldInterval,
// until the returned function is called. A read runs in its own goroutine: it
// can take long, and the watcher must see the end of the engine at once. With
// no reader it starts nothing, and the returned function does nothing.
func (m *Manager) followHeld(in *instance) (stop func()) {
	if m.heldMemory == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(in.wakeCtx)
	// The watcher that calls followHeld is counted, so this goroutine cannot
	// start after Close has stopped waiting.
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		// warned is true once a failed read has been logged at Warn. The later
		// ones go to Debug.
		var warned bool
		for {
			m.readHeld(ctx, in, &warned)
			if m.clock.Sleep(ctx, heldInterval) != nil {
				return
			}
		}
	}()
	return cancel
}

// readHeld reads the memory of the processes of the engine once, and puts the
// numbers in the snapshot when they changed. A failed read or an implausible
// GPU number leaves the number absent. The caller holds no lock.
func (m *Manager) readHeld(ctx context.Context, in *instance, warned *bool) {
	ids, err := m.heldProcesses(in)
	var gpu, ram *int64
	if err == nil && len(ids) > 0 {
		gpu, ram, err = m.heldMemory(ids)
	}
	// A part that the read returns is a reading: the reader leaves a part out
	// only when it has none. So a read that failed in one part keeps the other.
	if err != nil {
		m.warnHeld(in, warned, "the fleet cannot read the memory of an engine; the instance shows no number for the part that failed",
			"error", err.Error())
	}
	if gpu != nil && m.heldAbove(*gpu) {
		m.warnHeld(in, warned, "the GPU memory of an engine is above the GPU use of the whole machine; the instance shows no GPU number",
			"gpu_bytes", *gpu)
		gpu = nil
	}

	m.mu.Lock()
	if ctx.Err() != nil || in.stopAsked || m.closed || in.snap.State != apitypes.InstanceReady {
		m.mu.Unlock()
		return
	}
	if !heldChanged(in.snap.GPUMemoryBytes, gpu) && !heldChanged(in.snap.RAMBytes, ram) {
		m.mu.Unlock()
		return
	}
	in.snap.GPUMemoryBytes = clonePtr(gpu)
	in.snap.RAMBytes = clonePtr(ram)
	m.queueLocked(in, m.clock.Now(), false)
	m.mu.Unlock()
	m.flush()
}

// heldProcesses returns the processes of the engine that a read names: the
// first process and the tree that the process manager lists for it. It also
// keeps the recorded processes that are still alive, as recordTree does, but
// it does not record anything. It returns no processes when the first process
// does not run.
func (m *Manager) heldProcesses(in *instance) ([]proc.Identity, error) {
	reader, ok := m.procs.(treeReader)
	if !ok {
		return nil, nil
	}
	tree, err := reader.Tree(in.identity)
	if err != nil {
		return nil, fmt.Errorf("list the processes of the engine: %w", err)
	}
	if len(tree) == 0 {
		return nil, nil
	}
	var ids []proc.Identity
	for _, id := range tree {
		if !properIdentity(id) || containsSame(ids, id) {
			continue
		}
		id.Group = ""
		ids = append(ids, id)
	}
	m.mu.Lock()
	recorded := slices.Clone(in.tree)
	m.mu.Unlock()
	if m.stampProves(in) {
		for _, id := range recorded {
			if !containsSame(ids, id) && m.procs.Alive(id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// containsSame reports whether ids holds a process that is the same as id.
func containsSame(ids []proc.Identity, id proc.Identity) bool {
	for _, other := range ids {
		if other.Same(id) {
			return true
		}
	}
	return false
}

// heldAbove reports whether the GPU number is above the GPU memory in use on
// the whole machine by more than heldSlack. The check uses the newest sample
// that holds the GPU use, and only when that sample is no older than
// fitStaleAfter. Without such a sample it reports false: the number stays.
func (m *Manager) heldAbove(gpu int64) bool {
	if m.fitSamples == nil {
		return false
	}
	var newest apitypes.Vitals
	found := false
	for _, s := range m.fitSamples() {
		if s.GPU.MemoryUsedBytes == nil {
			continue
		}
		if !found || s.At.After(newest.At) {
			newest, found = s, true
		}
	}
	if !found || m.clock.Now().Sub(newest.At) > fitStaleAfter {
		return false
	}
	return gpu > *newest.GPU.MemoryUsedBytes+heldSlack
}

// warnHeld logs a failed or implausible read. The first one of an instance is
// at Warn, and the later ones at Debug, so that a failing read does not fill
// the log.
func (m *Manager) warnHeld(in *instance, warned *bool, msg string, args ...any) {
	args = append([]any{"instance", in.id}, args...)
	if *warned {
		m.log.Debug(msg, args...)
		return
	}
	*warned = true
	m.log.Warn(msg, args...)
}

// heldChanged reports whether a number of the snapshot must change to next.
// A number that appears or disappears always changes. Two numbers differ when
// they are heldStep or more apart.
func heldChanged(old, next *int64) bool {
	if (old == nil) != (next == nil) {
		return true
	}
	if old == nil {
		return false
	}
	diff := *next - *old
	if diff < 0 {
		diff = -diff
	}
	return diff >= heldStep
}
