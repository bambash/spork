package prep

import (
	"context"
	"testing"
	"time"
)

// TestRecoverEndsTheWorkerOfADeadConverterWhileTheJobIsNamed: the converter ended, and
// its worker runs in the job object. The manager that started the converter still
// holds the job, so Recover ends the worker through the job.
func TestRecoverEndsTheWorkerOfADeadConverterWhileTheJobIsNamed(t *testing.T) {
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
	o.Procs = m
	svc, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitGone(t, worker)
	st := stateOf(t, h)
	if st.Running != nil || len(st.Pending) != 0 {
		t.Errorf("state after recovery = running %v, pending %d; want neither", st.Running, len(st.Pending))
	}
}
