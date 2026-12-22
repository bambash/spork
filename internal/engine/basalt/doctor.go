package basalt

import (
	"encoding/json"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// lineBreaks turns the line breaks of a message into spaces. Only line breaks
// change: a path can hold two spaces, and it must stay whole for the scrub.
var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

const (
	// doctorCublasID is the ID of the cuBLAS check in the answer of
	// "basalt doctor --json".
	doctorCublasID = "cublas"
	// doctorStatusFail is the status of a check that failed. The engine
	// documents three status words: ok, warn and fail. Only fail makes the
	// exit code 1, and the cuBLAS check never has the status warn.
	doctorStatusFail = "fail"
)

// doctorAnswer is the part of the answer of "basalt doctor --json" that Spork
// reads. The answer is one object, and its checks are a direct field of it.
type doctorAnswer struct {
	Checks []doctorCheck `json:"checks"`
}

// doctorCheck is the part of one check that Spork reads.
type doctorCheck struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Message is kept raw: a message of another type must not fail the read of
	// the statuses. cublasCheck reads the same type, and its rule is not
	// changed here.
	Message json.RawMessage `json:"message"`
}

// cublasCheck reads the cuBLAS check in the answer of "basalt doctor --json".
// known is false when the answer cannot be read, or when it holds no cuBLAS
// check with a status. failed is true when that check has the status fail.
func cublasCheck(answer []byte) (failed, known bool) {
	var a doctorAnswer
	if err := json.Unmarshal(answer, &a); err != nil {
		return false, false
	}
	for _, c := range a.Checks {
		if c.ID != doctorCublasID || c.Status == "" {
			continue
		}
		known = true
		failed = failed || c.Status == doctorStatusFail
	}
	return failed, known
}

// FailedChecks returns one line for each check with the status fail in the
// answer of "basalt doctor --json", in the order of the answer. It returns
// nothing when the answer is not JSON, for example because the doctor ended
// in the middle of it. The lines hold the text of the engine: the caller
// scrubs and bounds them.
func FailedChecks(answer []byte) []string {
	var a doctorAnswer
	if err := json.Unmarshal(answer, &a); err != nil {
		return nil
	}
	var lines []string
	for _, c := range a.Checks {
		if c.Status != doctorStatusFail {
			continue
		}
		line := "Failed check"
		if c.ID != "" {
			line += " " + c.ID
		}
		var message string
		if json.Unmarshal(c.Message, &message) == nil && message != "" {
			line += ": " + lineBreaks.Replace(message)
		}
		lines = append(lines, line)
	}
	return lines
}

// ExplainDoctor says why "basalt doctor --json" ended with code. Its answer
// is the standard output of the doctor. The status of the cuBLAS check decides
// whether cuBLAS is the cause, so a healthy cuBLAS check beside another failed
// check is never blamed. When the answer holds no such check, the log decides,
// as in Explain.
func (a *Adapter) ExplainDoctor(code int, answer []byte, logTail string) Exit {
	failed, known := cublasCheck(answer)
	switch {
	case !known:
		return a.Explain(code, logTail)
	case failed:
		return Exit{Class: engine.ExitMissingLibrary, Cause: CauseCublasMissing, Message: cublasMissingMessage}
	default:
		return Exit{Class: engine.ExitUnknown, Message: unknownMessage(engine.ExitUnknown)}
	}
}
