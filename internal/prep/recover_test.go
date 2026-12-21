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

// savePending saves a state with one entry that waits for Recover.
func savePending(t *testing.T, h *harness, r *running) {
	t.Helper()
	if err := saveState(filepath.Join(h.home, "state", "prep.json"), stateFile{Pending: []*running{r}}); err != nil {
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

// victim makes a folder outside the work area with one file, and returns its path.
func victim(t *testing.T, h *harness) string {
	t.Helper()
	dir := filepath.Join(h.home, "victim")
	writeFile(t, filepath.Join(dir, "keep.txt"), "keep")
	return dir
}

// keeps fails the test unless the victim folder still has its file.
func keeps(t *testing.T, dir string) {
	t.Helper()
	if data, err := os.ReadFile(filepath.Join(dir, "keep.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("a folder outside the work area changed: %q, %v", data, err)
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
	if st.Running != nil || len(st.Pending) != 0 || len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted || st.History[0].Code != apitypes.PrepFailureInterrupted {
		t.Errorf("state after recovery = running %v, pending %d, history %+v", st.Running, len(st.Pending), st.History)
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

// TestRecoverLeavesAnUnnamedFolder: a folder under .spork-prep that the state does
// not name stays. It may belong to another Spork that shares the models folder.
func TestRecoverLeavesAnUnnamedFolder(t *testing.T) {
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
	if _, err := os.Stat(filepath.Join(stray, "x")); err != nil {
		t.Errorf("a folder that the state does not name was removed: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a folder that is not a work folder was removed: %v", err)
	}
}

func TestRecoverLeavesAFolderOutsideTheWorkFolder(t *testing.T) {
	h := newHarness(t, nil, nil)
	outside := victim(t, h)
	r := runningFor(h, "p-0123456789ab")
	r.WorkDir = outside
	saveRunning(t, h, r)
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	keeps(t, outside)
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
	if st := stateOf(t, h); st.Running != nil || len(st.History) != 0 || len(st.Pending) != 0 {
		t.Errorf("state = %+v, want empty", st)
	}
}

// TestRecoverRefusesWhileAJobRuns: the folder of a running job is not touched, and
// Recover returns an error.
func TestRecoverRefusesWhileAJobRuns(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if err := h.svc.Recover(context.Background()); err == nil {
		t.Fatal("Recover ran while a job runs")
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID, "out")); err != nil {
		t.Errorf("the work folder of the running job was touched: %v", err)
	}
	if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
		t.Fatal(err)
	}
}

// TestRecoverRefusesBadEntries: a job ID that is not a folder name, and a stored
// work folder that differs from the one the models folder and the ID give, never
// lead to a removal. The victim folder keeps its file in each case.
func TestRecoverRefusesBadEntries(t *testing.T) {
	const good = "p-0123456789ab"
	tests := []struct {
		name  string
		id    func(h *harness, dir string) string
		where func(h *harness, dir string) string
	}{
		{"job ID with dot dot", func(*harness, string) string { return "../victim" }, nil},
		{"job ID with a separator", func(*harness, string) string { return good + "/../../victim" }, nil},
		{"job ID that is absolute", func(h *harness, dir string) string { return dir }, nil},
		{"work folder outside the models folder", nil, func(h *harness, dir string) string { return dir }},
		{"work folder with another ID", nil, func(h *harness, dir string) string {
			return filepath.Join(h.models, workFolder, "p-0123456789ac")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			dir := victim(t, h)
			jobID := good
			if tt.id != nil {
				jobID = tt.id(h, dir)
			}
			r := runningFor(h, jobID)
			if tt.where != nil {
				r.WorkDir = tt.where(h, dir)
			} else {
				r.WorkDir = dir
			}
			savePending(t, h, r)
			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			keeps(t, dir)
		})
	}
}

// TestRecoverRefusesALinkedWorkFolder: a work folder that is a link to another
// folder is not removed. The system may refuse to make the link, and then the test
// is skipped.
func TestRecoverRefusesALinkedWorkFolder(t *testing.T) {
	h := newHarness(t, nil, nil)
	dir := victim(t, h)
	const jobID = "p-0123456789ab"
	linked := filepath.Join(h.models, workFolder, jobID)
	if err := os.MkdirAll(filepath.Join(h.models, workFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, linked); err != nil {
		t.Skipf("the system refuses to make a link, so the case is not run: %v", err)
	}
	savePending(t, h, runningFor(h, jobID))
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	keeps(t, dir)
}

// TestRecoverKeepsAProcessThatWillNotStop: the converter of an entry stays alive
// after the stop. Its folder stays, and its entry waits for the next Recover.
func TestRecoverKeepsAProcessThatWillNotStop(t *testing.T) {
	h := newHarness(t, blockConverter, func(_ *Options, h *harness) {
		h.procs.ignoreStop = true
		h.procs.forceAlive = true
	})
	id := unfinished(t, h)
	r := runningFor(h, "p-0123456789ab")
	r.Process = id
	writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
	savePending(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.WorkDir, "out", "x.basalt")); err != nil {
		t.Errorf("the folder of a converter that still runs was removed: %v", err)
	}
	if st := stateOf(t, h); len(st.Pending) != 1 {
		t.Errorf("pending = %d, want the entry kept", len(st.Pending))
	}
}

// TestRecoverRemovesAPendingFolder: an entry whose folder could not be removed at
// its end is removed by the next Recover.
func TestRecoverRemovesAPendingFolder(t *testing.T) {
	h := newHarness(t, nil, nil)
	r := runningFor(h, "p-0123456789ab")
	writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
	savePending(t, h, r)
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
		t.Errorf("the pending folder is still there: %v", err)
	}
	if st := stateOf(t, h); len(st.Pending) != 0 {
		t.Errorf("pending = %d, want none", len(st.Pending))
	}
}
