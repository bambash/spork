package prep

import (
	"context"
	"errors"
	"testing"
	"time"
)

// waitNotRunning polls Running until it reports no job. The fakes end their
// processes at once, so the poll ends within a few tries. It fails after 10 s.
func waitNotRunning(t *testing.T, h *harness) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if busy, _ := h.svc.Running(); !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Running still reports a job after 10 s")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestRunningCoversAConverterThatDidNotStop: a job that ended because its
// converter did not stop still counts as running while the system reports the
// converter alive. Running is false once the converter has ended.
func TestRunningCoversAConverterThatDidNotStop(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *harness)
		// fails is true when the stop returns an error after it ends the process.
		// Running then becomes false at once, so the test only polls for it.
		fails   bool
		release func(h *harness)
	}{
		{
			name:  "alive after the stop",
			setup: func(h *harness) { h.procs.forceAlive = true },
			release: func(h *harness) {
				h.procs.mu.Lock()
				h.procs.forceAlive = false
				h.procs.mu.Unlock()
				h.procs.killAll()
			},
		},
		{
			name: "the end does not arrive",
			setup: func(h *harness) {
				h.procs.ignoreStop = true
				h.clock.expireWaits = true
			},
			release: func(h *harness) { h.procs.killAll() },
		},
		{
			name:  "stop fails",
			setup: func(h *harness) { h.procs.stopErr = errors.New("invented stop failure") },
			fails: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, hangConverter, func(_ *Options, h *harness) { tt.setup(h) })
			started, err := h.svc.Start(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			<-h.procs.started
			if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
				t.Fatal(err)
			}
			if tt.fails {
				waitNotRunning(t, h)
				return
			}
			if busy, job := h.svc.Running(); !busy || job != started.ID {
				t.Fatalf("Running = %v, %q; want true and job %q", busy, job, started.ID)
			}
			if tt.release != nil {
				tt.release(h)
			}
			waitNotRunning(t, h)
		})
	}
}

// TestRunningCoversAPendingConverterAfterRecover: Recover keeps the entry of a
// converter that is still alive, and Running counts it until the system reports
// the converter ended.
func TestRunningCoversAPendingConverterAfterRecover(t *testing.T) {
	h := newHarness(t, hangConverter, func(_ *Options, h *harness) { h.procs.forceAlive = true })
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := stateOf(t, h); len(st.Pending) != 1 {
		t.Fatalf("pending entries = %d, want the converter kept", len(st.Pending))
	}
	if busy, job := h.svc.Running(); !busy || job != started.ID {
		t.Fatalf("Running = %v, %q; want true and job %q", busy, job, started.ID)
	}
	h.procs.mu.Lock()
	h.procs.forceAlive = false
	h.procs.mu.Unlock()
	waitNotRunning(t, h)
}

// TestRunningTakesNoLockOfTheService: Running answers while the service lock is
// held, so the fleet can ask it under its own lock.
func TestRunningTakesNoLockOfTheService(t *testing.T) {
	h := newHarness(t, hangConverter, func(_ *Options, h *harness) { h.procs.forceAlive = true })
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
		t.Fatal(err)
	}

	h.svc.mu.Lock()
	got := make(chan bool, 1)
	go func() {
		busy, _ := h.svc.Running()
		got <- busy
	}()
	var busy, timedOut bool
	select {
	case busy = <-got:
	case <-time.After(5 * time.Second):
		timedOut = true
	}
	h.svc.mu.Unlock()
	if timedOut {
		t.Fatal("Running waited for the service lock")
	}
	if !busy {
		t.Error("Running = false while the converter is alive, want true")
	}
}
