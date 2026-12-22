package prep

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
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
	if err := saveStateAt(filepath.Join(h.home, "state", "prep.json"), stateFile{Running: r}); err != nil {
		t.Fatal(err)
	}
}

// savePending saves a state with one entry that waits for Recover.
func savePending(t *testing.T, h *harness, r *running) {
	t.Helper()
	if err := saveStateAt(filepath.Join(h.home, "state", "prep.json"), stateFile{Pending: []*running{r}}); err != nil {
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
	// The broken file is moved aside with its bytes, so a person can read it.
	moved := filepath.Join(h.home, "state", "prep.unreadable-*.json")
	matches, _ := filepath.Glob(moved)
	if len(matches) != 1 {
		t.Fatalf("the broken file was not moved aside: %v", matches)
	}
	if data, _ := os.ReadFile(matches[0]); string(data) != "{not json" {
		t.Errorf("the file moved aside holds %q", data)
	}
}

// loadState reads the state file at path for a test. A missing file is an empty
// state. The product code has no loader: the state is read by Recover.
func loadState(path string) (stateFile, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stateFile{}, nil
	}
	if err != nil {
		return stateFile{}, err
	}
	var st stateFile
	if err := decodeState(&st)(data); err != nil {
		return stateFile{}, err
	}
	return st, nil
}

// saveStateAt writes a state file at path for a test.
func saveStateAt(path string, st stateFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return store.WriteJSON(path, st, 0o600)
}

// stateHold replaces the state file of a service with one that a test can
// hold. The reader of a held file fails with an error that no system calls
// held, so a read does not wait. The clock is the test's.
type stateHold struct {
	held bool
	now  time.Time
}

// holdStateFile replaces h.svc.file with a File that the test holds.
func holdStateFile(h *harness) *stateHold {
	hold := &stateHold{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h.svc.file = store.NewFile(h.svc.file.Path(), store.FileOptions{
		Damaged: store.MoveDamagedAside,
		Now:     func() time.Time { return hold.now },
		ReadFile: func(p string) ([]byte, error) {
			if _, err := os.Stat(p); hold.held && err == nil {
				return nil, &fs.PathError{Op: "open", Path: p, Err: errors.New("held by a test")}
			}
			return os.ReadFile(p)
		},
	})
	return hold
}

// TestRecoverKeepsAStateFileItCannotRead: a running record that cannot be read is
// kept as it is. No converter stops, and no work folder is removed.
func TestRecoverKeepsAStateFileItCannotRead(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	const jobID = "p-0123456789ab"
	id := unfinished(t, h)
	r := runningFor(h, jobID)
	r.Process = id
	writeFile(t, filepath.Join(r.WorkDir, "out", "Example.basalt"), "partial")
	saveRunning(t, h, r)
	path := filepath.Join(h.home, "state", "prep.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	hold := holdStateFile(h)
	hold.held = true
	if err := h.svc.Recover(context.Background()); err == nil {
		t.Fatal("Recover accepted a state file it cannot read")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the state file changed while it was not read")
	}
	if !h.procs.Alive(id) {
		t.Error("the converter of the record was stopped while the state was not read")
	}
	if stops := h.procs.stopCalls(); len(stops) != 0 {
		t.Errorf("Stop was called %d times, want none", len(stops))
	}
	if _, err := os.Stat(r.WorkDir); err != nil {
		t.Errorf("the work folder was removed while the state was not read: %v", err)
	}
}

// TestAStartIsRefusedWhileTheStateIsUnknown: a start answers the error of the
// file before it takes the slot, and no file is made.
func TestAStartIsRefusedWhileTheStateIsUnknown(t *testing.T) {
	h := newHarness(t, nil, nil)
	path := filepath.Join(h.home, "state", "prep.json")
	if err := saveStateAt(path, stateFile{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hold := holdStateFile(h)
	hold.held = true
	_ = h.svc.Recover(context.Background())

	_, err = h.svc.Start(context.Background(), h.request())
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("Start of a job while the state is unknown = %v, want a *store.NotReadError", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
		t.Error("the state file changed while the state was unknown")
	}
	if busy, job := h.svc.Running(); busy {
		t.Errorf("the slot is taken by %s after the refusal", job)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder)); err == nil {
		t.Error("a work folder was made while the state is unknown")
	}
}

// TestTheStateIsSettledWhenItCanBeRead: after the hold, the next Jobs settles the
// state: the recorded converter stops and the old history shows.
func TestTheStateIsSettledWhenItCanBeRead(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	const jobID, oldID = "p-0123456789ab", "p-111111111111"
	id := unfinished(t, h)
	r := runningFor(h, jobID)
	r.Process = id
	old := Record{JobID: oldID, ModelID: h.src.ModelID, State: apitypes.PrepJobDone}
	if err := saveStateAt(filepath.Join(h.home, "state", "prep.json"), stateFile{Running: r, History: []Record{old}}); err != nil {
		t.Fatal(err)
	}

	hold := holdStateFile(h)
	hold.held = true
	if err := h.svc.Recover(context.Background()); err == nil {
		t.Fatal("Recover accepted a state file it cannot read")
	}
	hold.held = false
	hold.now = hold.now.Add(2 * time.Second)

	list, err := h.svc.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.procs.Alive(id) {
		t.Error("the recorded converter still runs after the state was read")
	}
	seen := map[string]bool{}
	for _, j := range list.Jobs {
		seen[j.ID] = true
	}
	if !seen[jobID] || !seen[oldID] {
		t.Errorf("the job list = %v, want %s and %s", seen, jobID, oldID)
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

// TestRecoverStopsAliveProcessBeforeTheFolderChecks: the models folder changed after
// the job started. The converter that the state names is still stopped, its history
// record is written, and the old folder stays, because the proofs fail.
func TestRecoverStopsAliveProcessBeforeTheFolderChecks(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	id := unfinished(t, h)
	r := runningFor(h, "p-0123456789ab")
	r.Process = id
	writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
	saveRunning(t, h, r)
	h.models = filepath.Join(t.TempDir(), "other-models")
	if err := os.MkdirAll(h.models, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.procs.Alive(id) {
		t.Errorf("the converter of the state still runs")
	}
	if stops := h.procs.stopCalls(); len(stops) != 1 || stops[0].id != id {
		t.Errorf("Stop calls = %+v, want one for the recorded process", stops)
	}
	st := stateOf(t, h)
	if len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted {
		t.Errorf("history = %+v, want one interrupted record", st.History)
	}
	if _, err := os.Stat(filepath.Join(r.WorkDir, "out", "x.basalt")); err != nil {
		t.Errorf("the old folder was removed although the proofs failed: %v", err)
	}
}

// TestRecoverKeepsACompletePackAfterACrash: every link exists and is the same file as
// its work copy, but Published was not saved. The pack is complete: it stays, the job
// is done in the history, and the work folder goes.
func TestRecoverKeepsACompletePackAfterACrash(t *testing.T) {
	h := newHarness(t, nil, nil)
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	work := filepath.Join(r.WorkDir, "out", "Example.basalt")
	if err := os.MkdirAll(filepath.Dir(work), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestPack(t, work, []testSection{{Name: "layers/0", Data: []byte("layer")}}, packOpts{})
	target := filepath.Join(h.models, "Example.basalt")
	if err := os.Link(work, target); err != nil {
		t.Fatal(err)
	}
	r.Targets = []string{target}
	saveRunning(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("the complete pack was removed: %v", err)
	}
	if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there: %v", err)
	}
	st := stateOf(t, h)
	if len(st.History) != 1 || st.History[0].State != apitypes.PrepJobDone || st.History[0].Code != "" {
		t.Fatalf("history = %+v, want one done record", st.History)
	}
	rec := st.History[0]
	if len(rec.OutputFiles) != 1 || rec.OutputFiles[0] != target || rec.PackBytes == 0 || rec.Sections != 2 {
		t.Errorf("record = %+v, want the output, the bytes and the section count of the pack", rec)
	}
	if st.Running != nil || len(st.Pending) != 0 {
		t.Errorf("running %v, pending %d; want both empty", st.Running, len(st.Pending))
	}
}

// TestRecoverRollsBackAPartialLink: the first name is linked and the second is not.
// The own link goes; a foreign file at the second name stays.
func TestRecoverRollsBackAPartialLink(t *testing.T) {
	h := newHarness(t, nil, nil)
	r := runningFor(h, "p-0123456789ab")
	work1 := filepath.Join(r.WorkDir, "out", "Example-01.basalt")
	work2 := filepath.Join(r.WorkDir, "out", "Example-02.basalt")
	writeFile(t, work1, "a")
	writeFile(t, work2, "b")
	target1 := filepath.Join(h.models, "Example-01.basalt")
	target2 := filepath.Join(h.models, "Example-02.basalt")
	if err := os.Link(work1, target1); err != nil {
		t.Fatal(err)
	}
	writeFile(t, target2, "foreign")
	r.Targets = []string{target1, target2}
	saveRunning(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target1); !os.IsNotExist(err) {
		t.Errorf("the own link is still there: %v", err)
	}
	if data, err := os.ReadFile(target2); err != nil || string(data) != "foreign" {
		t.Errorf("the foreign file changed or went: %q, %v", data, err)
	}
	if st := stateOf(t, h); len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted {
		t.Errorf("history = %+v, want one interrupted record", st.History)
	}
}

// TestRecoverRemovesLinkProbeLeftovers: the two probe files with the prefix go. A
// folder with the prefix and a file without it stay.
func TestRecoverRemovesLinkProbeLeftovers(t *testing.T) {
	h := newHarness(t, nil, nil)
	root := filepath.Join(h.models, workFolder)
	writeFile(t, filepath.Join(root, linkProbePrefix+"old-a"), "x")
	writeFile(t, filepath.Join(root, linkProbePrefix+"old-b"), "x")
	if err := os.MkdirAll(filepath.Join(root, linkProbePrefix+"dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "keep.txt"), "keep")
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{linkProbePrefix + "old-a", linkProbePrefix + "old-b"} {
		if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Errorf("the probe leftover %s is still there", gone)
		}
	}
	for _, kept := range []string{linkProbePrefix + "dir", "keep.txt"} {
		if _, err := os.Stat(filepath.Join(root, kept)); err != nil {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}
}

// TestJobFolderPattern: a job ID is used in a path only when it matches the pattern.
// The table covers the cases that the pattern alone must refuse.
func TestJobFolderPattern(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"p-0123456789ab", true},
		{"p-0123456789AB", false},
		{"", false},
		{"p-0123456789a", false},
		{"p-0123456789abc", false},
		{"p-0123456789ab/", false},
		{"p-0123456789a\\", false},
		{"p-..23456789ab", false},
		{"../p-0123456789ab", false},
		{"p-0123456789ab ", false},
		{"x-0123456789ab", false},
	}
	for _, tt := range tests {
		if got := jobFolder.MatchString(tt.id); got != tt.want {
			t.Errorf("jobFolder.MatchString(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

// TestRecoverRecordsAJobWhoseStopFails: a converter that does not stop keeps its
// entry for the next Recover, and the job still gets its history record, once.
func TestRecoverRecordsAJobWhoseStopFails(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *harness)
	}{
		// The fake Stop ends the process before it returns the error. forceAlive keeps
		// the converter alive, so the second Recover does not depend on the timing of
		// that end.
		{"stop fails", func(h *harness) {
			h.procs.stopErr = errors.New("invented stop failure")
			h.procs.forceAlive = true
		}},
		{"alive after the stop", func(h *harness) {
			h.procs.ignoreStop = true
			h.procs.forceAlive = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, blockConverter, nil)
			tt.setup(h)
			id := unfinished(t, h)
			r := runningFor(h, "p-0123456789ab")
			r.Process = id
			writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
			saveRunning(t, h, r)

			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := stateOf(t, h)
			if st.Running != nil || len(st.Pending) != 1 {
				t.Fatalf("running = %v, pending = %d; want none and one entry", st.Running != nil, len(st.Pending))
			}
			if len(st.History) != 1 {
				t.Fatalf("history = %d records, want 1", len(st.History))
			}
			if rec := st.History[0]; rec.JobID != r.JobID || rec.State != apitypes.PrepJobInterrupted || rec.Code != apitypes.PrepFailureInterrupted {
				t.Errorf("record = %+v, want interrupted for %s", rec, r.JobID)
			}
			if _, err := os.Stat(r.WorkDir); err != nil {
				t.Errorf("the folder of a converter that did not stop was removed: %v", err)
			}

			h.procs.stopErr, h.procs.ignoreStop, h.procs.forceAlive = nil, false, false
			h.procs.killAll()
			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			st = stateOf(t, h)
			if len(st.History) != 1 {
				t.Errorf("history = %d records after the second Recover, want still 1", len(st.History))
			}
			if len(st.Pending) != 0 {
				t.Errorf("pending = %d after the second Recover, want none", len(st.Pending))
			}
			if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
				t.Errorf("the folder stayed after the second Recover: %v", err)
			}
		})
	}
}

// settleMissingState settles the state of a service whose state file does not
// exist, as a first start does. It writes nothing, so a test can still check that
// a file is not made. Without it a start is refused before the first Recover.
func settleMissingState(t *testing.T, h *harness) {
	t.Helper()
	err := h.svc.file.Read(func([]byte) error { return nil })
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the state of a new service = %v, want a missing file", err)
	}
}
