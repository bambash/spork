package prep

import (
	"context"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

// TestRecoverLeavesTheWorkerOfADeadConverterAloneOnLinux: the converter ended, and its
// worker runs in the group. A new manager does not hold the group, so Recover signals
// nothing, and the entry is settled. The worker is ended by its cleanup.
func TestRecoverLeavesTheWorkerOfADeadConverterAloneOnLinux(t *testing.T) {
	h := realHarness(t, "spawn")
	m, converter := startConverter(t, h, "spawn")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, err := m.Wait(ctx, converter); err != nil {
		t.Fatal(err)
	}
	worker := workerIdentity(t, h)

	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Process = converter
	saveRunning(t, h, r)

	o := h.opts
	o.Procs = proc.New(nil)
	svc, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !proc.New(nil).Alive(worker) {
		t.Fatal("Recover ended the worker of a converter that had ended")
	}
	st := stateOf(t, h)
	if st.Running != nil || len(st.Pending) != 0 {
		t.Errorf("state after recovery = running %v, pending %d; want neither", st.Running, len(st.Pending))
	}
}
