package prep

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// unfinished starts a process that runs until it is stopped, and returns its
// identity. The harness must use blockConverter.
func unfinished(t *testing.T, h *harness) proc.Identity {
	t.Helper()
	id, err := h.procs.Start(context.Background(), proc.Spec{
		Program: h.engines.eng.Python,
		LogFile: filepath.Join(h.home, "logs", "prep", "unfinished.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// saveRunning saves a state with one running job.
func saveRunning(t *testing.T, h *harness, r *running) {
	t.Helper()
	if err := saveState(filepath.Join(h.home, "state", "prep.json"), stateFile{Running: r}); err != nil {
		t.Fatal(err)
	}
}

// runningFor returns the state of a job that was running, in a models folder
// of the harness.
func runningFor(h *harness, jobID string) *running {
	return &running{
		JobID:   jobID,
		WorkDir: filepath.Join(h.models, workFolder, jobID),
		Record: Record{
			JobID:       jobID,
			RecipeID:    "gguf-deepseek41",
			ModelID:     h.src.ModelID,
			SourceTitle: h.src.Title,
			State:       apitypes.PrepJobRunning,
		},
	}
}

func TestRecoverStopsAnOrphanAndRemovesItsFolder(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	const jobID = "p-0123456789ab"
	id := unfinished(t, h)
	r := runningFor(h, jobID)
	r.Process = id
	r.Targets = []string{filepath.Join(h.models, "Example.basalt")}
	writeFile(t, filepath.Join(r.WorkDir, "out", "Example.basalt"), "partial")
	if err := os.Link(filepath.Join(r.WorkDir, "out", "Example.basalt"), r.Targets[0]); err != nil {
		t.Fatal(err)
	}
	saveRunning(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.procs.Alive(id) {
		t.Errorf("the orphan converter still runs")
	}
	if stops := h.procs.stopCalls(); len(stops) != 1 {
		t.Errorf("Stop was called %d times, want once", len(stops))
	}
	if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there: %v", err)
	}
	if _, err := os.Stat(r.Targets[0]); !os.IsNotExist(err) {
		t.Errorf("the unfinished pack is still in the models folder: %v", err)
	}
	st := stateOf(t, h)
	if st.Running != nil || len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted || st.History[0].Code != apitypes.PrepFailureInterrupted {
		t.Errorf("state after recovery = running %v, history %+v", st.Running, st.History)
	}
}

func TestRecoverKeepsAPublishedPack(t *testing.T) {
	h := newHarness(t, nil, nil)
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Published = true
	r.Targets = []string{filepath.Join(h.models, "Example.basalt")}
	writeFile(t, filepath.Join(r.WorkDir, "out", "Example.basalt"), "pack")
	if err := os.Link(filepath.Join(r.WorkDir, "out", "Example.basalt"), r.Targets[0]); err != nil {
		t.Fatal(err)
	}
	saveRunning(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(r.Targets[0]); err != nil || string(data) != "pack" {
		t.Errorf("the published pack was changed or removed: %q, %v", data, err)
	}
	st := stateOf(t, h)
	if len(st.History) != 1 || st.History[0].State != apitypes.PrepJobDone || len(st.History[0].OutputFiles) != 1 {
		t.Errorf("history = %+v, want one done record with the output", st.History)
	}
}

func TestRecoverRemovesStrayWorkFolders(t *testing.T) {
	h := newHarness(t, nil, nil)
	stray := filepath.Join(h.models, workFolder, "p-0123456789ab")
	keep := filepath.Join(h.models, workFolder, "keep")
	writeFile(t, filepath.Join(stray, "x"), "x")
	if err := os.MkdirAll(keep, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Errorf("the stray work folder is still there: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a folder that is not a work folder was removed: %v", err)
	}
}

func TestRecoverLeavesAFolderOutsideTheWorkFolder(t *testing.T) {
	h := newHarness(t, nil, nil)
	outside := filepath.Join(h.home, "elsewhere", "p-0123456789ab")
	writeFile(t, filepath.Join(outside, "x"), "x")
	r := runningFor(h, "p-0123456789ab")
	r.WorkDir = outside
	saveRunning(t, h, r)
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("a folder outside the work folder was removed: %v", err)
	}
	if st := stateOf(t, h); st.Running != nil {
		t.Errorf("the running state was not cleared")
	}
}

func TestRecoverReadsABrokenStateFileAsEmpty(t *testing.T) {
	h := newHarness(t, nil, nil)
	if err := os.MkdirAll(filepath.Join(h.home, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.home, "state", "prep.json"), "{not json")
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatalf("Recover refused a broken state file: %v", err)
	}
	if st := stateOf(t, h); st.Running != nil || len(st.History) != 0 {
		t.Errorf("state = %+v, want empty", st)
	}
}
