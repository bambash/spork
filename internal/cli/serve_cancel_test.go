package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// TestLoadReplaceCancelWhenTheDaemonIsStopped: the cancel does not reach a
// daemon that is stopped. The command exits with the code that the other
// commands use for it, 3, and claims nothing about the models.
func TestLoadReplaceCancelWhenTheDaemonIsStopped(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadNotStarted)
	f.stopErrs = map[string]error{"i-2": client.ErrNotRunning}
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitNotRunning)
	want := "Could not cancel the load of Mirepoix 9B. Spork may go on loading it. Check what is loaded with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadReplaceCancelWithNoAnswer: the daemon gives no answer to the cancel.
// The command exits with 4, the code of the other commands for no answer.
func TestLoadReplaceCancelWithNoAnswer(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadNotStarted)
	f.stopErrs = map[string]error{"i-2": client.ErrNoAnswer}
	got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitNoAnswer)
	want := "Could not cancel the load of Mirepoix 9B. Spork may go on loading it. Check what is loaded with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadReplaceCancelIsNotSentWithoutAState: the read after Ctrl+C fails, so
// the state of the load is not known. The command sends no cancel, because a
// cancel could stop a model that is ready.
func TestLoadReplaceCancelIsNotSentWithoutAState(t *testing.T) {
	cases := []struct {
		name string
		err  error
		exit int
	}{
		{name: "no answer", err: client.ErrNoAnswer, exit: exitNoAnswer},
		{name: "daemon stopped", err: client.ErrNotRunning, exit: exitNotRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			brioche := readyInst("i-1", "demo-brioche-27b")
			queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
			f := &fakeFleet{
				models:      demoModels(),
				startAnswer: queued,
				steps: []fleetStep{
					{insts: []apitypes.Instance{brioche}},
					{err: client.ErrNoAnswer},
					{err: tc.err},
				},
			}
			got := runCmd(t, newLoadCmd(interruptNow(f, false)), "demo-mirepoix-9b", "--replace")
			got.wantCode(t, tc.exit)
			want := "Could not cancel the load of Mirepoix 9B. Spork may go on loading it. Check what is loaded with spork ps."
			if !strings.Contains(got.stderr, want) {
				t.Errorf("stderr = %q, want %q", got.stderr, want)
			}
			if _, stopped, _ := f.calls(); len(stopped) != 0 || len(f.canceled) != 0 {
				t.Errorf("stops = %v, cancels = %v, want none", stopped, f.canceled)
			}
		})
	}
}

// TestLoadReplaceCancelFailureJSONLeavesTheStaleMarkOut: the last poll said the
// unload was done, but the cancel failed. The JSON does not repeat that mark,
// because the poll may be stale.
func TestLoadReplaceCancelFailureJSONLeavesTheStaleMarkOut(t *testing.T) {
	f, _ := replaceInterruptFleet(apitypes.ReplaceUnloadDone)
	f.stopErrs = map[string]error{"i-2": client.ErrNoAnswer}
	got := runCmd(t, newLoadCmd(interruptNow(f, true)), "demo-mirepoix-9b", "--replace", "--json")
	got.wantCode(t, exitNoAnswer)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout %q", err, got.stdout)
	}
	if _, ok := obj["replaced_unload"]; ok {
		t.Errorf("json carries replaced_unload = %v in a failed cancel, want it left out", obj["replaced_unload"])
	}
}
