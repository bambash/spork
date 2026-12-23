package fleet

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// hmGiB returns a number of bytes for n GiB. The values are invented.
func hmGiB(n float64) *int64 {
	v := int64(n * (1 << 30))
	return &v
}

// hmAnswer is one answer of a fake reader. A nil number has no reading.
type hmAnswer struct {
	gpu, ram *int64
	err      error
}

// hmFake is a fake HeldMemory. Each call takes the next answer, and the
// last one repeats. A call waits for block, when block is set, and the test
// closes it.
type hmFake struct {
	readings []hmAnswer
	block    chan struct{}

	mu    sync.Mutex
	calls int
	seen  [][]proc.Identity
}

// read is the HeldMemory of the fleet.
func (r *hmFake) read(ids []proc.Identity) (*int64, *int64, error) {
	r.mu.Lock()
	r.calls++
	r.seen = append(r.seen, slices.Clone(ids))
	n := r.calls
	block := r.block
	r.mu.Unlock()
	if block != nil {
		<-block
	}
	answer := r.readings[min(n, len(r.readings))-1]
	return answer.gpu, answer.ram, answer.err
}

// count returns the number of calls so far.
func (r *hmFake) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// lastIDs returns the processes of the last call.
func (r *hmFake) lastIDs() []proc.Identity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[len(r.seen)-1]
}

func withHMFake(r *hmFake) func(*Deps) {
	return func(d *Deps) { d.HeldMemory = r.read }
}

// withVitals gives the fleet the samples of a test. The samples are invented.
func withHMVitals(samples []apitypes.Vitals) func(*Deps) {
	return func(d *Deps) {
		d.Samples = func() []apitypes.Vitals { return samples }
	}
}

// waitReads lets the test wait until the reader has been called n times and
// the watcher of the held memory sleeps again. The sleep comes after the read,
// so the read is over then.
func waitHMReads(h *harness, r *hmFake, n int) {
	h.t.Helper()
	h.eventually("read of the memory", func() bool {
		_, asleep := h.clock.state()
		return r.count() >= n && asleep == 1
	})
}

// waitHMSleep lets the test wait until the watcher sleeps until its next read.
// A clock that moves before that sleep starts would never wake it.
func waitHMSleep(h *harness) {
	h.t.Helper()
	h.eventually("the watcher to sleep until the next read", func() bool {
		_, asleep := h.clock.state()
		return asleep == 1
	})
}

// numbersOf returns the memory numbers of an instance.
func hmNumbersOf(in apitypes.Instance) (gpu, ram *int64) {
	return in.GPUMemoryBytes, in.RAMBytes
}

func TestAReadyInstanceGetsBothNumbersAndAnEvent(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(55.1), ram: hmGiB(2.5)}}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	waitHMReads(h, r, 1)
	gpu, ram := hmNumbersOf(h.get(ready.ID))
	if gpu == nil || *gpu != *hmGiB(55.1) {
		t.Errorf("GPUMemoryBytes = %v, want %d", gpu, *hmGiB(55.1))
	}
	if ram == nil || *ram != *hmGiB(2.5) {
		t.Errorf("RAMBytes = %v, want %d", ram, *hmGiB(2.5))
	}
	carried := false
	for _, e := range h.events.all(ready.ID) {
		if e.GPUMemoryBytes != nil && *e.GPUMemoryBytes == *hmGiB(55.1) {
			carried = true
		}
	}
	if !carried {
		t.Error("no event carries the GPU number")
	}
}

func TestTheReaderGetsTheFirstProcessAndItsChildOnly(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(1)}}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	h.m.mu.Lock()
	engine := h.m.findLocked(ready.ID).identity
	h.m.mu.Unlock()
	child := proc.Identity{PID: 7001, Created: 9001}
	h.procs.addChild(engine, child)
	waitHMSleep(h)
	h.elapse(heldInterval)
	waitHMReads(h, r, 2)
	ids := r.lastIDs()
	if len(ids) != 2 || !ids[0].Same(engine) || !ids[1].Same(child) {
		t.Errorf("the reader got %+v, want the engine %+v and its child %+v", ids, engine, child)
	}
}

func TestALaterFailedReadClearsTheNumber(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{
		{gpu: hmGiB(50), ram: hmGiB(1)},
		{err: errors.New("the counters did not answer")},
	}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	h.eventually("the first number", func() bool { return h.get(ready.ID).GPUMemoryBytes != nil })
	waitHMSleep(h)
	h.elapse(heldInterval)
	waitHMReads(h, r, 2)
	gpu, ram := hmNumbersOf(h.get(ready.ID))
	if gpu != nil || ram != nil {
		t.Errorf("after the failed read: GPU %v, RAM %v, want both absent", gpu, ram)
	}
}

func TestAChangeBelowTheStepSendsNoEvent(t *testing.T) {
	base := hmGiB(50)
	r := &hmFake{readings: []hmAnswer{
		{gpu: base},
		{gpu: func() *int64 { v := *base + heldStep/2; return &v }()},
		{gpu: func() *int64 { v := *base + heldStep; return &v }()},
	}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	// The event of the first number is out once the watcher sleeps.
	waitHMReads(h, r, 1)
	before := len(h.events.all(ready.ID))

	h.elapse(heldInterval)
	waitHMReads(h, r, 2)
	if got := *h.get(ready.ID).GPUMemoryBytes; got != *base {
		t.Errorf("GPU after a change below the step = %d, want %d", got, *base)
	}
	if got := len(h.events.all(ready.ID)); got != before {
		t.Errorf("events after a change below the step = %d, want %d", got, before)
	}

	waitHMSleep(h)
	h.elapse(heldInterval)
	waitHMReads(h, r, 3)
	if got := *h.get(ready.ID).GPUMemoryBytes; got != *base+heldStep {
		t.Errorf("GPU after a change of the step = %d, want %d", got, *base+heldStep)
	}
	if got := len(h.events.all(ready.ID)); got == before {
		t.Error("no event for a change of the step")
	}
}

// A GPU number above the GPU use of the whole machine is null. A number within
// the slack stays: the two are read at different moments.
func TestAGPUNumberAboveTheMachinesUseIsNull(t *testing.T) {
	used := hmGiB(10)
	samples := []apitypes.Vitals{{At: testStart(), GPU: apitypes.VitalsGPU{MemoryUsedBytes: used}}}
	cases := []struct {
		name    string
		gpu     int64
		wantNil bool
	}{
		{name: "above the use plus the slack", gpu: *used + heldSlack + 1, wantNil: true},
		{name: "within the slack", gpu: *used + heldSlack, wantNil: false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			r := &hmFake{readings: []hmAnswer{{gpu: &tt.gpu, ram: hmGiB(1)}}}
			h := newHarness(t, withHMFake(r), withHMVitals(samples))
			ready := h.readyDemo()
			waitHMReads(h, r, 1)
			gpu := h.get(ready.ID).GPUMemoryBytes
			if (gpu == nil) != tt.wantNil {
				t.Errorf("GPUMemoryBytes = %v, want nil: %v", gpu, tt.wantNil)
			}
		})
	}
}

// The state file keeps no number. A daemon that takes the engine over reads
// again, and its first read gives the number.
func TestTheStateFileHoldsNoNumberAndARestartReadsAgain(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(50), ram: hmGiB(1)}}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	h.eventually("the first number", func() bool { return h.get(ready.ID).GPUMemoryBytes != nil })
	// A number is not saved by itself. A save that comes later writes the
	// instance with the number, so the file must still hold none.
	if _, err := h.m.SetPolicy(apitypes.FleetPolicy{Pinned: []string{}}); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}
	saved := h.savedState().Instances[0].Instance
	if saved.GPUMemoryBytes != nil || saved.RAMBytes != nil {
		t.Errorf("the state file holds %v and %v, want none", saved.GPUMemoryBytes, saved.RAMBytes)
	}

	h = h.restart(withHMFake(r))
	h.eventually("the number after the restart", func() bool { return h.get(ready.ID).GPUMemoryBytes != nil })
	if got := *h.get(ready.ID).GPUMemoryBytes; got != *hmGiB(50) {
		t.Errorf("GPU after the restart = %d, want %d", got, *hmGiB(50))
	}
	found := false
	for _, id := range r.lastIDs() {
		found = found || id.PID == ready.PID
	}
	if !found {
		t.Errorf("the reader after the restart got %+v, want the engine process %d", r.lastIDs(), ready.PID)
	}
}

// A stop does not wait for a read that blocks. The late result changes nothing.
func TestAStopDoesNotWaitForABlockedRead(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(50)}}, block: make(chan struct{})}
	var release sync.Once
	releaseRead := func() { release.Do(func() { close(r.block) }) }
	t.Cleanup(releaseRead)
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	h.eventually("the read to start", func() bool { return r.count() == 1 })

	if err := h.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.m.mu.Lock()
	in := h.m.findLocked(ready.ID)
	h.m.mu.Unlock()
	h.eventually("the end of the instance", func() bool {
		select {
		case <-in.done:
			return true
		default:
			return false
		}
	})

	releaseRead()
	done := make(chan struct{})
	go func() {
		h.m.work.Wait()
		close(done)
	}()
	h.eventually("the end of the read", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if in.snap.GPUMemoryBytes != nil || in.snap.RAMBytes != nil {
		t.Errorf("the late read changed the stopped instance: GPU %v, RAM %v", in.snap.GPUMemoryBytes, in.snap.RAMBytes)
	}
}

// With no reader the fleet starts no watcher of the memory: no sleep on the clock.
func TestANilHeldMemoryAddsNoSleep(t *testing.T) {
	h := newHarness(t)
	h.readyDemo()
	if _, asleep := h.clock.state(); asleep != 0 {
		t.Errorf("%d goroutines sleep on the clock with no reader, want 0", asleep)
	}
}

// A number is shown only for a ready instance. The snapshot of any other state
// shows none, even when the instance holds one.
func TestOnlyAReadyInstanceShowsANumber(t *testing.T) {
	states := []apitypes.InstanceState{
		apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading,
		apitypes.InstanceStopping, apitypes.InstanceStopped, apitypes.InstanceFailed,
	}
	for _, state := range states {
		in := &instance{snap: apitypes.Instance{State: state, GPUMemoryBytes: hmGiB(1), RAMBytes: hmGiB(1)}}
		got := cloneSnapshot(in.snap)
		if got.GPUMemoryBytes != nil || got.RAMBytes != nil {
			t.Errorf("state %s: GPU %v and RAM %v, want none", state, got.GPUMemoryBytes, got.RAMBytes)
		}
	}
	ready := apitypes.Instance{State: apitypes.InstanceReady, GPUMemoryBytes: hmGiB(1), RAMBytes: hmGiB(2)}
	got := cloneSnapshot(ready)
	if got.GPUMemoryBytes == nil || *got.GPUMemoryBytes != *hmGiB(1) || got.RAMBytes == nil || *got.RAMBytes != *hmGiB(2) {
		t.Errorf("a ready instance: GPU %v and RAM %v, want the numbers", got.GPUMemoryBytes, got.RAMBytes)
	}
	if got.GPUMemoryBytes == ready.GPUMemoryBytes {
		t.Error("the clone shares the GPU number with the original")
	}
}

// heldChanged decides when an event is sent. It is tested without a fleet.
func TestHeldChanged(t *testing.T) {
	tests := []struct {
		name      string
		old, next *int64
		want      bool
	}{
		{name: "both absent", want: false},
		{name: "a number appears", next: hmGiB(1), want: true},
		{name: "a number disappears", old: hmGiB(1), want: true},
		{name: "the same number", old: hmGiB(1), next: hmGiB(1), want: false},
		{name: "a change below the step", old: hmGiB(1), next: func() *int64 { v := *hmGiB(1) + heldStep - 1; return &v }(), want: false},
		{name: "a change of the step", old: hmGiB(1), next: func() *int64 { v := *hmGiB(1) + heldStep; return &v }(), want: true},
		{name: "a fall of the step", old: func() *int64 { v := *hmGiB(1) + heldStep; return &v }(), next: hmGiB(1), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := heldChanged(tt.old, tt.next); got != tt.want {
				t.Errorf("heldChanged = %v, want %v", got, tt.want)
			}
		})
	}
}

// After an unload the instance shows no number, and the last event carries none.
func TestAnUnloadLeavesNoNumber(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(50), ram: hmGiB(1)}}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	waitHMReads(h, r, 1)

	if err := h.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got := h.ended(ready.ID)
	if got.GPUMemoryBytes != nil || got.RAMBytes != nil {
		t.Errorf("after the unload: GPU %v, RAM %v, want none", got.GPUMemoryBytes, got.RAMBytes)
	}
	events := h.events.all(ready.ID)
	if n := len(events); n == 0 || events[n-1].GPUMemoryBytes != nil {
		t.Errorf("the last event of the unloaded instance carries a number")
	}
}

// After a model swap the number is the number of the new instance. The old one
// shows none once it is stopped.
func TestASwapShowsTheNumberOfTheNewInstance(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(50)}, {gpu: hmGiB(20)}}}
	h, rig := newReplaceRig(t, withHMFake(r))
	old := h.readyDemo()
	h.eventually("the number of the old instance", func() bool { return h.get(old.ID).GPUMemoryBytes != nil })
	rig.inFlight.Store(0)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	h.until("the new model is ready", func() bool {
		in, ok := h.m.Get(queued.ID)
		return ok && in.State == apitypes.InstanceReady
	})
	h.eventually("the number of the new instance", func() bool { return h.get(queued.ID).GPUMemoryBytes != nil })
	if got := *h.get(queued.ID).GPUMemoryBytes; got != *hmGiB(20) {
		t.Errorf("GPU of the new instance = %d, want %d", got, *hmGiB(20))
	}
	if got := h.get(old.ID); got.GPUMemoryBytes != nil || got.State != apitypes.InstanceStopped {
		t.Errorf("old instance = %s with GPU %v, want stopped with none", got.State, got.GPUMemoryBytes)
	}
}

// A read whose context has ended changes nothing. The watcher of an engine
// ends its context before the state changes, so this read can meet a ready
// instance that has exited. The same read with a live context does change the
// number, so the test shows that the check is what keeps the number out.
func TestALateReadOfAnEndedWatcherChangesNothing(t *testing.T) {
	r := &hmFake{readings: []hmAnswer{{gpu: hmGiB(50), ram: hmGiB(1)}, {gpu: hmGiB(60), ram: hmGiB(2)}}}
	h := newHarness(t, withHMFake(r))
	ready := h.readyDemo()
	// The watcher sleeps after its first read, and the clock stands still. So
	// every event so far is out, and only the reads below can send one.
	waitHMReads(h, r, 1)
	h.m.mu.Lock()
	in := h.m.findLocked(ready.ID)
	h.m.mu.Unlock()
	var warned bool
	before := len(h.events.all(ready.ID))

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	h.m.readHeld(ended, in, &warned)
	gpu, ram := hmNumbersOf(h.get(ready.ID))
	if gpu == nil || *gpu != *hmGiB(50) || ram == nil || *ram != *hmGiB(1) {
		t.Errorf("a read with an ended context: GPU %v and RAM %v, want the numbers of the first read", gpu, ram)
	}
	if got := len(h.events.all(ready.ID)); got != before {
		t.Errorf("a read with an ended context sent %d events, want none", got-before)
	}

	h.m.readHeld(t.Context(), in, &warned)
	gpu, ram = hmNumbersOf(h.get(ready.ID))
	if gpu == nil || *gpu != *hmGiB(60) || ram == nil || *ram != *hmGiB(2) {
		t.Errorf("a read with a live context: GPU %v and RAM %v, want the new numbers", gpu, ram)
	}
	if got := len(h.events.all(ready.ID)); got != before+1 {
		t.Errorf("a read with a live context sent %d events, want 1", got-before)
	}
}
