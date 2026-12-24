package fleet

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// setUnconfirmed sets why Spork cannot confirm the end of the engine, and what
// the wire says about it. A nil error clears both. Every change of stopErr goes
// through it, so the wire never disagrees with the check of a start. The caller
// holds the mutex, or is the only goroutine that knows the instance.
func (in *instance) setUnconfirmed(err error, message string) {
	in.stopErr = err
	in.snap.StopUnconfirmed = nil
	if err != nil {
		in.snap.StopUnconfirmed = &apitypes.InstanceStopUnconfirmed{Message: message}
	}
}

// setRetrying says whether a stop runs again now. It replaces the value and
// never changes it in place, because a snapshot can share it. The caller holds
// the mutex.
func (in *instance) setRetrying(on bool) {
	if u := in.snap.StopUnconfirmed; u != nil {
		in.snap.StopUnconfirmed = &apitypes.InstanceStopUnconfirmed{Retrying: on, Message: u.Message}
	}
}

// setStopNote puts the note about a later stop that failed into the failure of
// the instance. A failure with the code stop_failed is only that note. Any
// other failure keeps its code and its own reason, and the note takes the place
// of the earlier one. An instance without a failure gets none. The caller holds
// the mutex, or is the only goroutine that knows the instance.
func (in *instance) setStopNote(note string) {
	failure := in.snap.Failure
	switch {
	case failure == nil:
	case failure.Code == apitypes.FailureStopFailed:
		failure.Message = note
	default:
		failure.Message = joinSentences(withoutStopNote(failure.Message), note)
	}
}

// runningLeft returns the processes that run now of an instance: the engine
// and the processes of its tree. An empty result means that no process that
// Spork recorded for the instance runs. It reads the process table, so the
// caller must not hold the mutex.
func (m *Manager) runningLeft(in *instance) []leftProcess {
	m.mu.Lock()
	ids := append([]proc.Identity{in.identity}, in.tree...)
	m.mu.Unlock()
	alive := ids[:0]
	for _, id := range ids {
		if m.procs.Alive(id) {
			alive = append(alive, id)
		}
	}
	return m.named(alive)
}

// stuck reports whether the end of the engine of the instance is not confirmed.
func (m *Manager) stuck(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.findLocked(id)
	return in != nil && in.stopErr != nil
}

// isUnconfirmed reports whether err is the refusal of errUnconfirmed.
func isUnconfirmed(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == apitypes.CodeBusy &&
		e.Detail["reason"] == apitypes.BusyReasonStopUnconfirmed
}

// unconfirmedMessage returns the message for people about a stop whose end
// Spork could not confirm. goos is the system of the daemon, cause is the
// error of the stop, and left holds the processes that may still run.
func unconfirmedMessage(goos string, cause error, left []leftProcess) string {
	reason := ""
	if cause != nil {
		reason = strings.TrimSuffix(cause.Error(), ".")
	}
	if len(left) == 0 {
		reason = reasonWithoutProcessIDs(reason)
	}
	first := unconfirmedStart + "has ended."
	if reason != "" {
		first = unconfirmedStart + "has ended: " + reason + "."
	}
	parts := []string{first}
	if len(left) == 0 {
		parts = append(parts, "No process that Spork recorded for it runs now. Unload the model again.")
		return strings.Join(parts, " ")
	}
	list, pids := leftNames(left)
	how := ` with "kill ` + strings.Join(pids, " ") + `"`
	if goos == "windows" {
		how = " in Task Manager"
	}
	if len(left) == 1 {
		parts = append(parts,
			fmt.Sprintf("The process %s may still run.", list),
			leftCheck(goos, 1, pids),
			"Unload the model again. If that fails and the process is the engine, end it yourself"+how+", then unload the model again.")
	} else {
		parts = append(parts,
			fmt.Sprintf("The processes %s may still run.", list),
			leftCheck(goos, len(left), pids),
			"Unload the model again. If that fails and they belong to the engine, end them yourself"+how+", then unload the model again.")
	}
	return strings.Join(parts, " ")
}

// unconfirmedStart starts each message about a stop that Spork could not
// confirm. withoutStopNote finds the note in a saved failure by it.
const unconfirmedStart = "Spork could not confirm that the engine "

var (
	// stopPrefixPattern matches the start that proc.Stop gives to each error.
	stopPrefixPattern = regexp.MustCompile(`^stop process [0-9]+: `)
	// groupCountPattern matches the text of proc for a group that is not empty.
	// Its number is a count, not a process ID.
	groupCountPattern = regexp.MustCompile(`^[0-9]+ processes of the group still run`)
)

// reasonWithoutProcessIDs returns the text of a stop error for a message that
// must name no process ID. Any number that is not a known count can be an ID,
// so a text with such a number is left out. The log keeps the whole error.
func reasonWithoutProcessIDs(reason string) string {
	reason = stopPrefixPattern.ReplaceAllString(reason, "")
	count := groupCountPattern.FindString(reason)
	if strings.ContainsAny(reason[len(count):], "0123456789") {
		return count
	}
	return reason
}

// joinSentences joins two texts with a space, and ends the first one with a
// period when it has no end mark. The text of an engine often has none.
func joinSentences(first, second string) string {
	first = strings.TrimSpace(first)
	if first == "" {
		return second
	}
	if !strings.ContainsAny(first[len(first)-1:], ".!?") {
		first += "."
	}
	return first + " " + second
}

// withoutStopNote returns the message of a failure without the note about a
// stop that Spork could not confirm. The note is always the last part.
func withoutStopNote(message string) string {
	if i := strings.LastIndex(message, unconfirmedStart); i >= 0 {
		message = message[:i]
	}
	return strings.TrimSpace(message)
}
