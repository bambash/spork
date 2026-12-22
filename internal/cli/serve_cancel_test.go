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
	want := "Could not cancel the load of Mirepoix 9B. Check what is loaded with spork ps."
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
	want := "Could not cancel the load of Mirepoix 9B. Check what is loaded with spork ps."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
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
