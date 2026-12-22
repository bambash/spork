package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// replaceInterruptFleet is a fleet in which a load of Mirepoix 9B replaces
// the loaded Brioche 27B. The queued load is i-2, and the loaded model is i-1.
// The stop of the queued load answers the given unload mark.
func replaceInterruptFleet(answer apitypes.ReplaceUnload) (*fakeFleet, apitypes.Instance) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	stop := queued
	stop.State = apitypes.InstanceStopping
	stop.Replaces = &apitypes.InstanceReplaces{Instance: "i-1", Model: "demo-brioche-27b", ModelName: "Brioche 27B", Unload: answer}
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps:       []fleetStep{{insts: []apitypes.Instance{brioche}}, {insts: []apitypes.Instance{brioche, queued}}},
		stopAnswers: map[string]apitypes.Instance{"i-2": stop},
	}
	return f, queued
}

// interruptNow makes the wait of a command end at its first look.
func interruptNow(f *fakeFleet, json bool) *serveDeps {
	deps := fakeServeDeps(f)
	interrupt := make(chan struct{}, 1)
	interrupt <- struct{}{}
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	deps.poll = 1 << 62
	return deps
}

// TestLoadReplaceInterruptWhenTheOldModelWasNotUnloaded: the stop answers
// not_started, so the old model is still loaded.
func TestLoadReplaceInterruptWhenTheOldModelWasNotUnloaded(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadNotStarted)
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitInterrupted)
	want := "Stopped waiting. Canceled the load of Mirepoix 9B. Spork did not unload Brioche 27B."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadReplaceInterruptWhenTheUnloadStarted: the unload began before the
// cancel and may still run, so the text does not claim that it ended. The exit
// is a failure.
func TestLoadReplaceInterruptWhenTheUnloadStarted(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadStarted)
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitFailed)
	want := "Canceled the load of Mirepoix 9B. Spork had begun to unload Brioche 27B. Check it with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
	if strings.Contains(got.stderr, "no model is loaded") || strings.Contains(got.stderr, "did not unload") {
		t.Errorf("stderr = %q: the text claims a model state that is not known yet", got.stderr)
	}
}

// TestLoadReplaceInterruptWhenTheUnloadIsDone: the same as started, for an
// unload that had ended.
func TestLoadReplaceInterruptWhenTheUnloadIsDone(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadDone)
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitFailed)
	want := "Canceled the load of Mirepoix 9B. Spork unloaded Brioche 27B, and no model is loaded."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadReplaceInterruptWhenTheCancelFails: the cancel does not reach Spork,
// so the command claims nothing about the models and says to check them.
func TestLoadReplaceInterruptWhenTheCancelFails(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadNotStarted)
	f.stopErrs = map[string]error{"i-2": errors.New("the daemon did not answer")}
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitFailed)
	want := "Could not cancel the load of Mirepoix 9B. Spork may go on loading it. Check what is loaded with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
	if strings.Contains(got.stderr, "unloaded") || strings.Contains(got.stderr, "did not unload") {
		t.Errorf("stderr = %q: the command claims a model state it did not learn", got.stderr)
	}
}

// TestLoadReplaceInterruptJSONCarriesTheUnload: the scripted form carries the
// unload mark as a field, not only as a sentence.
func TestLoadReplaceInterruptJSONCarriesTheUnload(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadStarted)
	got := runCmd(t, newLoadCmd(interruptNow(f, true)), "demo-mirepoix-9b", "--replace", "--json")
	got.wantCode(t, exitFailed)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout %q", err, got.stdout)
	}
	if obj["replaced_unload"] != "started" {
		t.Errorf("json replaced_unload = %v, want started", obj["replaced_unload"])
	}
}

// TestLoadAttachedWaiterInterruptSendsNoDelete: a command that attached to a
// load another command sent ends its own wait only. No cancel is sent.
func TestLoadAttachedWaiterInterruptSendsNoDelete(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models: demoModels(),
		steps:  []fleetStep{{insts: []apitypes.Instance{brioche, queued}}},
	}
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b")
	got.wantCode(t, exitInterrupted)
	if _, stopped, _ := f.calls(); len(stopped) != 0 {
		t.Errorf("stops = %v, want none: an attached waiter does not cancel the load", stopped)
	}
	want := "Stopped waiting. Spork goes on loading Mirepoix 9B."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// interruptedReplaceFleet is the fleet of the tests of a Ctrl+C in a wait for
// a replacement. The first look sees the old model, and the wait gets no answer
// for its one poll. The read after Ctrl+C sees the state given in read.
func interruptedReplaceFleet(read []apitypes.Instance) (*fakeFleet, apitypes.Instance) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche}},
			{err: client.ErrNoAnswer},
			{insts: read},
		},
	}
	return f, queued
}

// TestLoadReplaceInterruptReadsTheStateBeforeTheCancel: the last poll said
// queued, but the read after Ctrl+C finds the load past queued. The command
// sends no cancel, and it prints the state that it found.
func TestLoadReplaceInterruptReadsTheStateBeforeTheCancel(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	const model = "demo-mirepoix-9b"
	failed := replacing("i-2", model, apitypes.InstanceFailed, brioche, apitypes.ReplaceUnloadNotStarted)
	failed.Failure = &apitypes.InstanceFailure{Code: "replies_running", Message: "the engine did not answer"}
	cases := []struct {
		name string
		read []apitypes.Instance
		exit int
		want string
	}{
		{
			name: "ready",
			read: []apitypes.Instance{brioche, readyInst("i-2", model)},
			exit: exitInterrupted,
			want: "Mirepoix 9B is ready, and it stays loaded.",
		},
		{
			name: "loading",
			read: []apitypes.Instance{brioche, replacing("i-2", model, apitypes.InstanceLoading, brioche, apitypes.ReplaceUnloadNotStarted)},
			exit: exitInterrupted,
			want: "Spork goes on loading Mirepoix 9B.",
		},
		{
			name: "failed",
			read: []apitypes.Instance{brioche, failed},
			exit: exitFailed,
			want: "Mirepoix 9B did not load. [replies_running]",
		},
		{
			name: "stopped",
			read: []apitypes.Instance{brioche, replacing("i-2", model, apitypes.InstanceStopped, brioche, apitypes.ReplaceUnloadNotStarted)},
			exit: exitFailed,
			want: "Mirepoix 9B did not load. [load_stopped]",
		},
		{
			name: "not listed",
			read: []apitypes.Instance{brioche},
			exit: exitFailed,
			want: "Spork no longer lists it. [load_missing]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := interruptedReplaceFleet(tc.read)
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tc.want)
			}
			if strings.Contains(got.stderr, "Canceled the load") {
				t.Errorf("stderr = %q: the command claims a cancel for a load that is past queued", got.stderr)
			}
			if _, stopped, _ := f.calls(); len(stopped) != 0 || len(f.canceled) != 0 {
				t.Errorf("stops = %v, cancels = %v, want none", stopped, f.canceled)
			}
		})
	}
}

// TestLoadReplaceInterruptWhenTheLoadEndedBeforeTheCancel: the read still says
// queued, but the load ends before the cancel reaches Spork. The answer of the
// cancel names the state that Spork had.
func TestLoadReplaceInterruptWhenTheLoadEndedBeforeTheCancel(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	const model = "demo-mirepoix-9b"
	queued := replacing("i-2", model, apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	failed := replacing("i-2", model, apitypes.InstanceFailed, brioche, apitypes.ReplaceUnloadNotStarted)
	failed.Failure = &apitypes.InstanceFailure{Code: "replies_running", Message: "the engine did not answer"}
	cases := []struct {
		name   string
		answer apitypes.Instance
		err    error
		exit   int
		want   string
	}{
		{
			name:   "failed before the cancel",
			answer: failed,
			exit:   exitFailed,
			want:   "Mirepoix 9B did not load. [replies_running]",
		},
		{
			name: "gone before the cancel",
			err:  &client.Error{Status: 404, Code: apitypes.CodeInstanceNotFound},
			exit: exitFailed,
			want: "Spork no longer lists it. [load_missing]",
		},
		{
			name:   "ready before the cancel",
			answer: readyInst("i-2", model),
			exit:   exitInterrupted,
			want:   "Mirepoix 9B is ready, and it stays loaded.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{
				models:      demoModels(),
				startAnswer: queued,
				steps: []fleetStep{
					{insts: []apitypes.Instance{brioche}},
					{err: client.ErrNoAnswer},
					{insts: []apitypes.Instance{brioche, queued}},
				},
				stopAnswers: map[string]apitypes.Instance{},
				stopErrs:    map[string]error{},
			}
			if tc.err != nil {
				f.stopErrs["i-2"] = tc.err
			} else {
				f.stopAnswers["i-2"] = tc.answer
			}
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tc.want)
			}
			if strings.Contains(got.stderr, "Canceled the load") {
				t.Errorf("stderr = %q: the command claims a cancel of a load that ended", got.stderr)
			}
			if len(f.canceled) != 1 || f.canceled[0] != "i-2" {
				t.Errorf("cancels = %v, want one cancel of i-2", f.canceled)
			}
		})
	}
}

// TestLoadReplaceAttachedInterruptSendsNoCancel: a command that attached to the
// queued load of a --replace that another command sent ends its own wait only.
// It sends no cancel and starts nothing.
func TestLoadReplaceAttachedInterruptSendsNoCancel(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models: demoModels(),
		steps:  []fleetStep{{insts: []apitypes.Instance{brioche, queued}}},
	}
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitInterrupted)
	started, stopped, _ := f.calls()
	if len(started) != 0 {
		t.Errorf("starts = %+v, want none: the command attached to a load", started)
	}
	if len(stopped) != 0 || len(f.canceled) != 0 {
		t.Errorf("stops = %v, cancels = %v, want none: an attached waiter does not cancel the load", stopped, f.canceled)
	}
	want := "Stopped waiting. Spork goes on loading Mirepoix 9B."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadFailedWithAnUnconfirmedUnloadSaysTheOldModelMayRun: the unload did
// not end, so the command says the old model may still run.
func TestLoadFailedWithAnUnconfirmedUnloadSaysTheOldModelMayRun(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadStarted)
	failed := failedInst("i-2", "demo-mirepoix-9b", &apitypes.InstanceFailure{Code: "busy", Message: "the process would not end"})
	failed.Replaces = &apitypes.InstanceReplaces{Instance: "i-1", Model: "demo-brioche-27b", ModelName: "Brioche 27B", Unload: apitypes.ReplaceUnloadStarted}
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche}},
			{insts: []apitypes.Instance{brioche, queued}},
			{insts: []apitypes.Instance{failed}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitFailed)
	want := "Brioche 27B may still run: Spork could not confirm that it ended. Check it with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}
