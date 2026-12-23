package fleet

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// stopThenFails is a process manager whose stop ends the process and then
// reports a failure. It is the case in which no process runs and the stop is
// still not confirmed.
type stopThenFails struct {
	*fakeProcs
	cause error
}

// Stop ends the process as the fake does, and then returns the failure.
func (s stopThenFails) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	if err := s.fakeProcs.Stop(ctx, id, opts); err != nil {
		return err
	}
	return s.cause
}

// wantNoProcessText checks the failure of a stop when no process runs: the
// message is the text of the field, it holds no process number, and it tells
// no person to end a process.
func wantNoProcessText(t *testing.T, got apitypes.Instance, pid int) {
	t.Helper()
	if got.Failure == nil || got.StopUnconfirmed == nil {
		t.Fatalf("failure = %+v, field = %+v; want both", got.Failure, got.StopUnconfirmed)
	}
	if got.Failure.Message != got.StopUnconfirmed.Message {
		t.Errorf("failure message = %q, want the text of the field %q", got.Failure.Message, got.StopUnconfirmed.Message)
	}
	if strings.Contains(got.Failure.Message, strconv.Itoa(pid)) {
		t.Errorf("failure message = %q, names the process number %d that does not run", got.Failure.Message, pid)
	}
	for _, words := range []string{"End the process", "yourself", "kill "} {
		if strings.Contains(got.Failure.Message, words) {
			t.Errorf("failure message = %q, tells a person to end a process (%q)", got.Failure.Message, words)
		}
	}
}

// TestTheFailureOfAStopInFinish: a stop of a ready engine that fails. The
// failure keeps the process number when the process may run, and names no
// number when no process runs.
func TestTheFailureOfAStopInFinish(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")

	t.Run("a process that may run keeps the words", func(t *testing.T) {
		h := newHarness(t)
		started := h.start(nil)
		h.untilState(started.ID, apitypes.InstanceReady)
		h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
		if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
			t.Fatalf("Stop = %v, want the cause", err)
		}
		got := h.get(started.ID)
		want := stopFailedMessage(started.PID, cause)
		if got.Failure == nil || got.Failure.Message != want {
			t.Errorf("failure message = %+v, want %q", got.Failure, want)
		}
		wantUnconfirmed(t, got, started.PID)
	})

	t.Run("no process that runs names no number", func(t *testing.T) {
		h := newHarness(t, func(d *Deps) {
			d.Procs = stopThenFails{fakeProcs: d.Procs.(*fakeProcs), cause: cause}
		})
		started := h.start(nil)
		h.untilState(started.ID, apitypes.InstanceReady)
		if err := h.m.Stop(t.Context(), started.ID); !errors.Is(err, cause) {
			t.Fatalf("Stop = %v, want the cause", err)
		}
		got := h.get(started.ID)
		if n := h.procs.running(); n != 0 {
			t.Fatalf("%d processes run after the stop, want none", n)
		}
		wantNoProcessText(t, got, started.PID)
	})
}

// TestTheFailureOfAStopInKeepFailedStart: a failed start whose process cannot
// be ended. The failure keeps the process number when the process may run, and
// names no number when no process runs.
func TestTheFailureOfAStopInKeepFailedStart(t *testing.T) {
	cause := errors.New("the pretend system cannot say whether the process runs")

	t.Run("a process that may run keeps the words", func(t *testing.T) {
		h := newHarness(t)
		id := proc.Identity{PID: 4321}
		h.procs.adopt(id)
		in := &instance{id: "i-failed03", identity: id, done: make(chan struct{}),
			snap: apitypes.Instance{ID: "i-failed03", State: apitypes.InstanceStarting}}
		h.m.keepFailedStart(in, cause)
		got := h.get("i-failed03")
		want := stopFailedMessage(id.PID, cause)
		if got.Failure == nil || got.Failure.Message != want {
			t.Errorf("failure message = %+v, want %q", got.Failure, want)
		}
		wantUnconfirmed(t, got, id.PID)
	})

	t.Run("no process that runs names no number", func(t *testing.T) {
		h := newHarness(t)
		id := proc.Identity{PID: 4322}
		in := &instance{id: "i-failed04", identity: id, done: make(chan struct{}),
			snap: apitypes.Instance{ID: "i-failed04", State: apitypes.InstanceStarting}}
		h.m.keepFailedStart(in, cause)
		wantNoProcessText(t, h.get("i-failed04"), id.PID)
	})
}

// TestAMessageWithoutAProcessNamesNoProcessID: the text of a stop error can
// hold process IDs. When no process runs, the message holds none of them.
func TestAMessageWithoutAProcessNamesNoProcessID(t *testing.T) {
	const next = " No process that Spork recorded for it runs now. Unload the model again."
	tests := []struct {
		name  string
		cause error
		want  string
	}{
		{"no number", errors.New("the pretend stop failed"), "Spork could not confirm that the engine has ended: the pretend stop failed."},
		{"the start of an error of proc", errors.New("stop process 4242: the pretend stop failed"), "Spork could not confirm that the engine has ended: the pretend stop failed."},
		{"a count of a group", errors.New("stop process 4242: 2 processes of the group still run"), "Spork could not confirm that the engine has ended: 2 processes of the group still run."},
		{"a count and a process ID", errors.New("stop process 4242: 2 processes of the group still run: open process 4243: access is denied"), "Spork could not confirm that the engine has ended: 2 processes of the group still run."},
		{"a list of process IDs", errors.New("stop process 4242: these processes still run: 4242, 4243: access is denied"), "Spork could not confirm that the engine has ended."},
		{"no cause", nil, "Spork could not confirm that the engine has ended."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := unconfirmedMessage("linux", tc.cause, nil); got != tc.want+next {
				t.Errorf("message = %q, want %q", got, tc.want+next)
			}
		})
	}
}

// TestTheMessageOfAFailedLoadFollowsItsStop: a load fails, and its stop is not
// confirmed. The two texts are separate sentences. After a stop that works, the
// note about the unload goes, and the reason of the load stays.
func TestTheMessageOfAFailedLoadFollowsItsStop(t *testing.T) {
	const load = "The engine reported that the load failed: out of memory: the pretend model does not fit."
	g := &groupProcs{}
	h := newHarness(t, withGroups(g))
	g.setGroupErr(errLeft)
	started := h.start(map[string]any{"fail": "load"})
	failed := h.ended(started.ID)
	want := load + " Spork could not confirm that the engine has ended: 2 processes of the group still run. " +
		"No process that Spork recorded for it runs now. Unload the model again."
	if failed.Failure == nil || failed.Failure.Message != want {
		t.Fatalf("failure = %+v, want the message %q", failed.Failure, want)
	}

	g.setGroupErr(nil)
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got, want := h.get(started.ID).Failure, load+" "+endConfirmedNote; got == nil || got.Message != want {
		t.Errorf("failure = %+v, want the message %q", got, want)
	}
}
