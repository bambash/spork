package cli

import (
	"fmt"
	"time"
)

// lateText is the text of a call that ran out of its time, without a final
// period. Every command words it this way.
func lateText(limit time.Duration) string {
	return fmt.Sprintf("the Spork daemon did not answer within %d seconds, the time limit of this command. Try again", int(limit/time.Second))
}

// lateError is the error of a read that ran out of its time.
func lateError(limit time.Duration) error {
	return serveError{exit: exitNoAnswer, code: codeNoAnswer, message: "T" + lateText(limit)[1:] + "."}
}

// lateAction is the error of an action that ran out of its time. Spork may
// still finish it, so next says what may go on and where to look.
func lateAction(next string) error {
	return serveError{exit: exitNoAnswer, code: codeNoAnswer, message: "Spork did not answer in time. " + next}
}
