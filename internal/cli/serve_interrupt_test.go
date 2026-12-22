package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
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
	want := "Could not cancel the load of Mirepoix 9B. Check what is loaded with spork ps."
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
