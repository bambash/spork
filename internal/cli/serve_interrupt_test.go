package cli

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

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

// TestLoadReplaceInterruptWhenTheUnloadStarted: a stop of the load answers
// stopping with the unload begun. Another request can cause that answer, so the
// text does not claim that the unload ended. The exit is a failure. A cancel
// after the unload has begun never causes it: see
// TestLoadReplaceInterruptAfterTheUnloadStarted.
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
// unload that had ended. The answer is stopping, as for started: see
// TestLoadReplaceInterruptAfterTheUnloadStarted for the answer queued.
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

// TestLoadReplaceInterruptAfterTheUnloadStarted: a Ctrl+C after the unload of
// the replaced model began does not cancel the load. The load goes on, so the
// command says so and exits 130. The read after Ctrl+C can find the unload
// begun, and then no cancel is sent. The answer of a cancel can show it too.
func TestLoadReplaceInterruptAfterTheUnloadStarted(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	for _, unload := range []apitypes.ReplaceUnload{apitypes.ReplaceUnloadStarted, apitypes.ReplaceUnloadDone} {
		t.Run(string(unload)+" found by the read", func(t *testing.T) {
			queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, unload)
			f, _ := interruptedReplaceFleet([]apitypes.Instance{brioche, queued})
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, exitInterrupted)
			wantGoesOnText(t, got.stderr)
			if _, stopped, _ := f.calls(); len(stopped) != 0 || len(f.canceled) != 0 {
				t.Errorf("stops = %v, cancels = %v, want none", stopped, f.canceled)
			}
		})
		t.Run(string(unload)+" found by the answer", func(t *testing.T) {
			f, _ := replaceInterruptFleet(unload)
			stop := f.stopAnswers["i-2"]
			stop.State = apitypes.InstanceQueued
			f.stopAnswers["i-2"] = stop
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, exitInterrupted)
			wantGoesOnText(t, got.stderr)
			if !reflect.DeepEqual(f.canceled, []string{"i-2"}) {
				t.Errorf("cancels = %v, want one cancel of i-2", f.canceled)
			}
		})
	}
}

// wantGoesOnText checks the text of a Ctrl+C after the unload of the replaced
// model began. The text says that the load goes on, and it claims no cancel.
func wantGoesOnText(t *testing.T, stderr string) {
	t.Helper()
	want := "Stopped waiting. Spork had begun to unload Brioche 27B, so it goes on loading Mirepoix 9B. Stop it with spork unload demo-mirepoix-9b. Then no model is loaded."
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if strings.Contains(stderr, "Canceled the load") {
		t.Errorf("stderr = %q: the command claims a cancel for a load that goes on", stderr)
	}
}

// TestLoadReplaceInterruptAfterTheUnloadStartedJSON: the scripted form says that
// the load is queued and that its unload began. The exit is 130.
func TestLoadReplaceInterruptAfterTheUnloadStartedJSON(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadStarted)
	stop := f.stopAnswers["i-2"]
	stop.State = apitypes.InstanceQueued
	f.stopAnswers["i-2"] = stop
	got := runCmd(t, newLoadCmd(interruptNow(f, true)), "demo-mirepoix-9b", "--replace", "--json")
	got.wantCode(t, exitInterrupted)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout %q", err, got.stdout)
	}
	if obj["state"] != "queued" {
		t.Errorf("json state = %v, want queued", obj["state"])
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

// loaded sets the first time of readiness of an instance, as the daemon does
// for a model that was ready. Its state decides what the command says.
func loaded(in apitypes.Instance) apitypes.Instance {
	ready := testNow.Add(-time.Minute)
	in.ReadyAt = &ready
	return in
}

// TestLoadReplaceInterruptWhenTheModelLoadedAndIsUnloaded: the model had loaded,
// and Spork had begun to unload it. The text says that it loaded, and names no
// author of the unload. The exit is 7 when this load unloaded the old model,
// and 130 otherwise. A read that already shows the stop sends no cancel.
func TestLoadReplaceInterruptWhenTheModelLoadedAndIsUnloaded(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	const model = "demo-mirepoix-9b"
	const want = "Mirepoix 9B loaded, and Spork then began to unload it."
	cases := []struct {
		name   string
		unload apitypes.ReplaceUnload
		exit   int
		code   string
	}{
		{name: "unload done", unload: apitypes.ReplaceUnloadDone, exit: exitFailed, code: codeLoadStopped},
		{name: "unload not started", unload: apitypes.ReplaceUnloadNotStarted, exit: exitInterrupted, code: codeInterrupted},
	}
	for _, tc := range cases {
		t.Run(tc.name+", found by the read", func(t *testing.T) {
			stop := loaded(replacing("i-2", model, apitypes.InstanceStopping, brioche, tc.unload))
			f, _ := interruptedReplaceFleet([]apitypes.Instance{brioche, stop})
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, want) || !strings.Contains(got.stderr, "["+tc.code+"]") {
				t.Errorf("stderr = %q, want %q with [%s]", got.stderr, want, tc.code)
			}
			if strings.Contains(got.stderr, "Canceled the load") || strings.Contains(got.stderr, "did not load") {
				t.Errorf("stderr = %q: the text says the load was canceled or did not load", got.stderr)
			}
			if len(f.canceled) != 0 {
				t.Errorf("cancels = %v, want none: the read already shows the stop", f.canceled)
			}
		})
		t.Run(tc.name+", found by the answer", func(t *testing.T) {
			brioche := readyInst("i-1", "demo-brioche-27b")
			queued := replacing("i-2", model, apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
			stop := loaded(replacing("i-2", model, apitypes.InstanceStopping, brioche, tc.unload))
			f := &fakeFleet{
				models:      demoModels(),
				startAnswer: queued,
				steps: []fleetStep{
					{insts: []apitypes.Instance{brioche}},
					{err: client.ErrNoAnswer},
					{insts: []apitypes.Instance{brioche, queued}},
				},
				stopAnswers: map[string]apitypes.Instance{"i-2": stop},
			}
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, want) || !strings.Contains(got.stderr, "["+tc.code+"]") {
				t.Errorf("stderr = %q, want %q with [%s]", got.stderr, want, tc.code)
			}
			if strings.Contains(got.stderr, "Canceled the load") || strings.Contains(got.stderr, "did not load") {
				t.Errorf("stderr = %q: the text says the load was canceled or did not load", got.stderr)
			}
			if len(f.canceled) != 1 || f.canceled[0] != "i-2" {
				t.Errorf("cancels = %v, want one cancel of i-2", f.canceled)
			}
		})
	}
}

// TestLoadReplaceInterruptWhenTheModelLoadedAndWasUnloaded: the model had loaded
// and the unload had ended. The command says that it loaded and was unloaded,
// and it exits with 7, both by the read and by the answer of the cancel.
func TestLoadReplaceInterruptWhenTheModelLoadedAndWasUnloaded(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	const model = "demo-mirepoix-9b"
	const want = "Mirepoix 9B loaded, and it was then unloaded. [load_stopped]"
	stopped := loaded(replacing("i-2", model, apitypes.InstanceStopped, brioche, apitypes.ReplaceUnloadNotStarted))
	t.Run("found by the read", func(t *testing.T) {
		f, _ := interruptedReplaceFleet([]apitypes.Instance{brioche, stopped})
		got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
		got.wantCode(t, exitFailed)
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
		if len(f.canceled) != 0 {
			t.Errorf("cancels = %v, want none", f.canceled)
		}
	})
	t.Run("found by the answer", func(t *testing.T) {
		queued := replacing("i-2", model, apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
		f := &fakeFleet{
			models:      demoModels(),
			startAnswer: queued,
			steps: []fleetStep{
				{insts: []apitypes.Instance{brioche}},
				{err: client.ErrNoAnswer},
				{insts: []apitypes.Instance{brioche, queued}},
			},
			stopAnswers: map[string]apitypes.Instance{"i-2": stopped},
		}
		got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
		got.wantCode(t, exitFailed)
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
		if strings.Contains(got.stderr, "Canceled the load") {
			t.Errorf("stderr = %q: the text says the load was canceled", got.stderr)
		}
	})
}

// TestInterruptedWaitForALoadThatIsStopping calls the end of the wait with a
// last poll that says stopping. The text says what Spork had begun, and it
// sends no cancel. A ready model keeps its text and its exit code.
func TestInterruptedWaitForALoadThatIsStopping(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	const model = "demo-mirepoix-9b"
	cases := []struct {
		name        string
		last        apitypes.Instance
		sentReplace bool
		exit        int
		want        string
	}{
		{
			name: "never ready",
			last: replacing("i-2", model, apitypes.InstanceStopping, brioche, apitypes.ReplaceUnloadNotStarted),
			exit: exitInterrupted,
			want: "Stopped waiting. Spork had begun to stop the load of Mirepoix 9B. Check it with spork ps.",
		},
		{
			name: "ready, attached wait",
			last: loaded(replacing("i-2", model, apitypes.InstanceStopping, brioche, apitypes.ReplaceUnloadDone)),
			exit: exitInterrupted,
			want: "Stopped waiting. Mirepoix 9B loaded, and Spork then began to unload it.",
		},
		{
			name:        "ready, this command sent the load, unload done",
			last:        loaded(replacing("i-2", model, apitypes.InstanceStopping, brioche, apitypes.ReplaceUnloadDone)),
			sentReplace: true,
			exit:        exitFailed,
			want:        "Stopped waiting. Mirepoix 9B loaded, and Spork then began to unload it.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels()}
			_, err := interruptedWait(f, tc.last, tc.sentReplace)
			var se serveError
			if !errors.As(err, &se) {
				t.Fatalf("err = %v, want a serveError", err)
			}
			if se.exit != tc.exit {
				t.Errorf("exit = %d, want %d", se.exit, tc.exit)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want %q", err.Error(), tc.want)
			}
			if strings.Contains(err.Error(), "goes on loading") {
				t.Errorf("err = %q: the text says that the load goes on", err.Error())
			}
			if len(f.canceled) != 0 {
				t.Errorf("cancels = %v, want none", f.canceled)
			}
		})
	}
}

// TestLoadSaysThatTheModelLoadedAndThenEnded: the wait sees loading, and then
// the load ends. The text tells a model that had loaded from one that never did.
func TestLoadSaysThatTheModelLoadedAndThenEnded(t *testing.T) {
	const model = "demo-mirepoix-9b"
	stopped := fleetInst("i-1", model, apitypes.InstanceStopped)
	stoppedFailed := fleetInst("i-1", model, apitypes.InstanceStopped)
	stoppedFailed.Failure = &apitypes.InstanceFailure{Code: "stop_failed", Message: "the engine did not stop"}
	cases := []struct {
		name string
		end  apitypes.Instance
		exit int
		want string
	}{
		{
			name: "stopped without a failure",
			end:  loaded(stopped),
			exit: exitFailed,
			want: "Mirepoix 9B loaded, and it was then unloaded. [load_stopped]",
		},
		{
			name: "failed after it loaded",
			end: loaded(failedInst("i-1", model,
				&apitypes.InstanceFailure{Code: "engine_exited", Message: "the engine exited"})),
			exit: exitFailed,
			want: "Mirepoix 9B loaded, but it is no longer ready. [engine_exited]",
		},
		{
			name: "stopped with a stop failure after it loaded",
			end:  loaded(stoppedFailed),
			exit: exitFailed,
			want: "Mirepoix 9B loaded, but it is no longer ready. [stop_failed]",
		},
		{
			name: "failed before it was ready",
			end: failedInst("i-1", model,
				&apitypes.InstanceFailure{Code: "replies_running", Message: "the engine did not answer"}),
			exit: exitFailed,
			want: "Mirepoix 9B did not load. [replies_running]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{
				models:      demoModels(),
				startAnswer: fleetInst("i-1", model, apitypes.InstanceStarting),
				steps: []fleetStep{
					{insts: []apitypes.Instance{fleetInst("i-1", model, apitypes.InstanceLoading)}},
					{insts: []apitypes.Instance{tc.end}},
				},
			}
			got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tc.want)
			}
		})
	}
}
