package doctor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// unlistedWait is the longest that storage.unlisted waits for the first read
// of the model folders. The read can take longer than a check, on a large
// folder (#559). A check that waits longer says so, and the read goes on.
const unlistedWait = 8 * time.Second

// modelChecks returns the checks of the model folders. The list is empty when
// the deps give no notes, as in tests and demo mode.
func modelChecks(deps Deps) []Check {
	if deps.ModelNotes == nil {
		return nil
	}
	return []Check{storageUnlisted(deps.ModelNotes, unlistedWait)}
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
			type answer struct {
				notes apitypes.LibraryNotes
				err   error
			}
			readCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan answer, 1)
			go func() {
				n, err := notes(readCtx)
				done <- answer{n, err}
			}()
			timer := time.NewTimer(wait)
			defer timer.Stop()
			var a answer
			select {
			case a = <-done:
			case <-timer.C:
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
// hold. The evidence counts the items of each reason that the list names. A
// count is "at least" when the list is cut at apitypes.MaxUnlisted.
func unlistedResult(n apitypes.LibraryNotes) Result {
	if n.UnlistedCount == 0 {
		return Result{Status: apitypes.DoctorOK, Summary: "Spork leaves out no model file of the model folders."}
	}
	counts := map[apitypes.UnlistedReason]int{}
	for _, e := range n.Unlisted {
		counts[e.Reason]++
	}
	cut := n.UnlistedCount > len(n.Unlisted)
	var evidence []apitypes.DoctorEvidence
	var why []string
	seenWhy := map[string]bool{}
	for _, u := range unlistedNames {
		c := counts[u.reason]
		if c == 0 {
			continue
		}
		value := fmt.Sprint(c)
		if cut {
			value = fmt.Sprintf("at least %d", c)
		}
		evidence = append(evidence, apitypes.DoctorEvidence{Label: u.label, Value: value})
		if !seenWhy[u.why] {
			seenWhy[u.why] = true
			why = append(why, u.why)
		}
	}
	summary := "1 item in the model folders is not listed."
	if n.UnlistedCount > 1 {
		summary = fmt.Sprintf("%d items in the model folders are not listed.", n.UnlistedCount)
	}
	why = append(why, "The Models page names each item with its reason.")
	return Result{Status: apitypes.DoctorInfo, Summary: summary, Explanation: strings.Join(why, " "), Evidence: evidence}
}
