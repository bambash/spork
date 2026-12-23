package doctor

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// unlistedWait is the longest that storage.unlisted waits for the first read
// of the model folders. The read can take longer than a check, on a large
// folder (#559). A check that waits longer says so, and the read goes on.
const unlistedWait = 8 * time.Second

// modelChecks returns the checks of the model folders. The list is empty when
// the deps give no notes, as in tests and demo mode. The drive check is only
// on Linux, where WSL2 can mount a Windows drive. Both checks share one read
// of the folders, so one run scans them once.
func modelChecks(deps Deps, linux bool) []Check {
	if deps.ModelNotes == nil {
		return nil
	}
	shared := &sharedNotes{read: deps.ModelNotes}
	checks := []Check{storageUnlisted(shared.get, unlistedWait)}
	if linux {
		checks = append(checks, storageWSL2(shared.get, unlistedWait))
	}
	return checks
}

// sharedNotes runs one read of the notes at a time. A check that starts while a
// read runs waits for that read, so two checks of one run scan once. A read
// that nobody waits for is not cancelled: its answer goes to the next check.
type sharedNotes struct {
	read func(ctx context.Context) (apitypes.LibraryNotes, error)
	mu   sync.Mutex
	cur  *notesRead
}

// notesRead is one read in progress. done closes when notes and err are set.
type notesRead struct {
	done  chan struct{}
	notes apitypes.LibraryNotes
	err   error
}

// get returns the notes. It starts a read when none runs, and waits for the
// read that runs. It does not stop when ctx ends: the caller stops waiting.
func (s *sharedNotes) get(ctx context.Context) (apitypes.LibraryNotes, error) {
	s.mu.Lock()
	r := s.cur
	if r == nil {
		r = &notesRead{done: make(chan struct{})}
		s.cur = r
		go s.run(context.WithoutCancel(ctx), r)
	}
	s.mu.Unlock()
	<-r.done
	return r.notes, r.err
}

// run does one read and ends it. A later get starts a new read.
func (s *sharedNotes) run(ctx context.Context, r *notesRead) {
	r.notes, r.err = s.read(ctx)
	s.mu.Lock()
	if s.cur == r {
		s.cur = nil
	}
	s.mu.Unlock()
	close(r.done)
}

// notesAnswer is what a check gets from the read within its wait.
type notesAnswer struct {
	notes apitypes.LibraryNotes
	err   error
	// late is true when the wait ended before the read did.
	late bool
}

// readWithin waits at most wait for the notes. The read goes on when the wait
// ends, so the next run of the check gets its answer at once.
func readWithin(ctx context.Context, notes func(context.Context) (apitypes.LibraryNotes, error), wait time.Duration) notesAnswer {
	done := make(chan notesAnswer, 1)
	go func() {
		n, err := notes(ctx)
		done <- notesAnswer{notes: n, err: err}
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case a := <-done:
		return a
	case <-timer.C:
		return notesAnswer{late: true}
	}
}

// unlistedNames gives the label of each reason of an item that the list leaves
// out, in the order of the report. The labels are words, never a name.
var unlistedNames = []struct {
	reason apitypes.UnlistedReason
	label  string
	why    string
}{
	{apitypes.UnlistedLink, "links", "Spork does not follow a link in a model folder. Copy the model into the folder, or add the folder that holds it as a model folder."},
	{apitypes.UnlistedRedirect, "junctions or files of a cloud drive", "Spork does not follow a link in a model folder. Copy the model into the folder, or add the folder that holds it as a model folder."},
	{apitypes.UnlistedChanging, "still being written", "Spork lists a file that is still being written when it is complete."},
	{apitypes.UnlistedIncomplete, "incomplete", "Copy or download an incomplete or damaged model again."},
	{apitypes.UnlistedUnreadable, "cannot be read", "Copy or download an incomplete or damaged model again."},
}

// storageUnlisted reports the items of the model folders that the model list
// leaves out. It is information, never a warning: a skipped file is no fault
// of the machine. Its texts name no file and no folder, because the device
// report publishes them word for word.
func storageUnlisted(notes func(ctx context.Context) (apitypes.LibraryNotes, error), wait time.Duration) Check {
	return Check{
		ID: "storage.unlisted", Title: "The model folders hold only models that Spork lists", Group: GroupStorage,
		Run: func(ctx context.Context) Result {
			// The read is not cancelled when the wait ends: a first scan of a large
			// folder can be slow, and the next run of the check reads again.
			a := readWithin(ctx, notes, wait)
			if a.late {
				return Result{Status: apitypes.DoctorInfo,
					Summary: "Spork did not finish reading the model folders, so it cannot tell. Run Doctor again."}
			}
			if a.err != nil {
				return Result{Status: apitypes.DoctorInfo,
					Summary: "Spork could not read the model folders, so it cannot tell."}
			}
			return unlistedResult(a.notes)
		},
	}
}

// unlistedResult builds the result of storage.unlisted from what the notes
// hold. The evidence counts all the items of each reason, from the counts of
// the notes, so a reason that the cut list leaves out is still counted.
func unlistedResult(n apitypes.LibraryNotes) Result {
	if n.UnlistedCount == 0 {
		return Result{Status: apitypes.DoctorOK, Summary: "Spork leaves out no model file of the model folders."}
	}
	var evidence []apitypes.DoctorEvidence
	var why []string
	seen := map[string]bool{}
	for _, u := range unlistedNames {
		c := n.Counts[u.reason]
		if c == 0 {
			continue
		}
		evidence = append(evidence, apitypes.DoctorEvidence{Label: u.label, Value: fmt.Sprint(c)})
		if !seen[u.why] {
			seen[u.why] = true
			why = append(why, u.why)
		}
	}
	summary := "1 item in the model folders is not listed."
	if n.UnlistedCount > 1 {
		summary = fmt.Sprintf("%d items in the model folders are not listed.", n.UnlistedCount)
	}
	why = append(why, "`GET /api/v1/library/notes` names each item with its reason.")
	return Result{Status: apitypes.DoctorInfo, Summary: summary, Explanation: strings.Join(why, " "), Evidence: evidence}
}

// wsl2Explanation is the explanation of storage.wsl2. It says first what to do,
// and then the cost. It names no folder.
const wsl2Explanation = "Copy the models to a folder on the Linux disk and set it as the model folder. A copy takes the disk space twice until you delete the first one. Under WSL2, Qwen4 35B-A3B NVFP4 loaded in 200.1 s and 220.7 s from a Windows drive, and in 29.1 s to 31.1 s from the Linux disk (FN-87). Spork still loads models from this folder."

// storageWSL2 warns when a model folder is on a Windows drive under WSL2
// (D1575-3). It is a warning, not a failure. It names no folder: the evidence
// gives one row for each folder, with the same label.
func storageWSL2(notes func(ctx context.Context) (apitypes.LibraryNotes, error), wait time.Duration) Check {
	return Check{
		ID: "storage.wsl2", Title: "No model folder is on a Windows drive under WSL2", Group: GroupStorage,
		Run: func(ctx context.Context) Result {
			a := readWithin(ctx, notes, wait)
			if a.late || a.err != nil {
				return Result{Status: apitypes.DoctorInfo,
					Summary: "Spork could not read the model folders, so it cannot tell."}
			}
			return wsl2Result(a.notes)
		},
	}
}

// wsl2Result builds the result of storage.wsl2 from the folders that the notes
// name. When the mount table cannot be read, the result is information: Spork
// cannot tell, and it does not say that no folder is slow.
func wsl2Result(n apitypes.LibraryNotes) Result {
	if n.SlowFolders == nil {
		return Result{Status: apitypes.DoctorInfo,
			Summary: "Spork cannot tell whether a model folder is on a Windows drive under WSL2, because it cannot read the mount table."}
	}
	if len(n.SlowFolders) == 0 {
		return Result{Status: apitypes.DoctorOK, Summary: "No model folder is on a Windows drive under WSL2."}
	}
	var evidence []apitypes.DoctorEvidence
	for range n.SlowFolders {
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "a model folder", Value: "on a Windows drive"})
	}
	summary := "A model folder is on a Windows drive. Loads from it are slow under WSL2."
	if len(n.SlowFolders) > 1 {
		summary = fmt.Sprintf("%d model folders are on a Windows drive. Loads from them are slow under WSL2.", len(n.SlowFolders))
	}
	return Result{Status: apitypes.DoctorWarn, Summary: summary, Explanation: wsl2Explanation,
		Evidence: evidence, FieldNote: "FN-87"}
}
