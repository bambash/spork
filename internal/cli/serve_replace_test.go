package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// replacing returns the instance of a load that replaces the loaded instance
// old, in the given state, with the given unload mark.
func replacing(id, model string, state apitypes.InstanceState, old apitypes.Instance, unload apitypes.ReplaceUnload) apitypes.Instance {
	in := fleetInst(id, model, state)
	in.Replaces = &apitypes.InstanceReplaces{Instance: old.ID, Model: old.Model, ModelName: displayName(old), Unload: unload}
	return in
}

func TestLoadReplaceNamesTheLoadedInstance(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche}},
			{insts: []apitypes.Instance{brioche, queued}},
			{insts: []apitypes.Instance{readyInst("i-2", "demo-mirepoix-9b")}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 || started[0].Replace != "i-1" {
		t.Fatalf("starts = %+v, want one start that replaces i-1", started)
	}
	if !strings.Contains(got.stdout, "Mirepoix 9B is ready.") {
		t.Errorf("stdout = %q, want the ready line", got.stdout)
	}
}

func TestLoadReplaceWithNothingLoadedIsAPlainStart(t *testing.T) {
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}, {insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, ExitOK)
	started, _, _ := f.calls()
	if len(started) != 1 || started[0].Replace != "" {
		t.Fatalf("starts = %+v, want one plain start with no replace", started)
	}
}

func TestLoadReplaceShowsTheWait(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	brioche.InFlight = 2
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche}},
			{insts: []apitypes.Instance{brioche, queued}},
			{insts: []apitypes.Instance{readyInst("i-2", "demo-mirepoix-9b")}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "Waiting for 2 replies of Brioche 27B to end\n") {
		t.Errorf("stderr = %q, want the wait line with the two replies", got.stderr)
	}
}

func TestLoadReplacePinnedWithoutReplaceIsAUsageError(t *testing.T) {
	f := &fakeFleet{models: demoModels()}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace-pinned")
	got.wantCode(t, ExitUsage)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none", started)
	}
	if !strings.Contains(got.stderr, "--replace-pinned needs --replace") {
		t.Errorf("stderr = %q, want the flag that it needs", got.stderr)
	}
}

func TestLoadReplaceOfAPinnedModelNamesTheFlag(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	f := &fakeFleet{
		models: demoModels(),
		startErr: &client.Error{Status: 409, Code: apitypes.CodeModelPinned, Message: "pinned",
			Detail: map[string]any{"instance": "i-1", "model": "demo-brioche-27b"}},
		steps: []fleetStep{{insts: []apitypes.Instance{brioche}}},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitRefused)
	want := "Brioche 27B is pinned. Pass --replace-pinned to unload it for this load. [model_pinned]"
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

func TestLoadReplaceJSONIsTheReadyInstance(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche}},
			{insts: []apitypes.Instance{brioche, queued}},
			{insts: []apitypes.Instance{readyInst("i-2", "demo-mirepoix-9b")}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--replace", "--json")
	got.wantCode(t, ExitOK)
	var obj map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout %q", err, got.stdout)
	}
	if obj["instance"] != "i-2" || obj["state"] != "ready" {
		t.Errorf("json = instance %v state %v, want i-2 ready", obj["instance"], obj["state"])
	}
}

// TestLoadReplaceInterruptCancelsTheQueuedLoad: Ctrl+C during the wait of a
// replacement cancels the queued load. The loaded model stays.
func TestLoadReplaceInterruptCancelsTheQueuedLoad(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadNotStarted)
	f := &fakeFleet{
		models:      demoModels(),
		startAnswer: queued,
		steps:       []fleetStep{{insts: []apitypes.Instance{brioche}}, {insts: []apitypes.Instance{brioche, queued}}},
	}
	deps := fakeServeDeps(f)
	interrupt := make(chan struct{}, 1)
	interrupt <- struct{}{}
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	deps.poll = time.Hour
	got := runCmd(t, newLoadCmd(deps), "demo-mirepoix-9b", "--replace")
	got.wantCode(t, exitInterrupted)
	if _, stopped, _ := f.calls(); len(stopped) != 1 || stopped[0] != "i-2" {
		t.Errorf("stops = %v, want the queued load i-2 only", stopped)
	}
	if len(f.canceled) != 1 || f.canceled[0] != "i-2" {
		t.Errorf("cancels = %v, want the queued load i-2 only", f.canceled)
	}
	want := "Stopped waiting. Canceled the load of Mirepoix 9B. Spork did not unload Brioche 27B."
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

// TestLoadAttachesToAQueuedLoad: a second spork load of the model attaches to
// the queued load and starts nothing.
func TestLoadAttachesToAQueuedLoad(t *testing.T) {
	brioche := readyInst("i-1", "demo-brioche-27b")
	queued := replacing("i-2", "demo-mirepoix-9b", apitypes.InstanceQueued, brioche, apitypes.ReplaceUnloadStarted)
	f := &fakeFleet{
		models: demoModels(),
		steps: []fleetStep{
			{insts: []apitypes.Instance{brioche, queued}},
			{insts: []apitypes.Instance{readyInst("i-2", "demo-mirepoix-9b")}},
		},
	}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 0 {
		t.Errorf("starts = %+v, want none: the load attaches to the queued one", started)
	}
}
