package fleet

import (
	"strings"
	"unicode/utf8"

	"github.com/bambash/spork/internal/engine"
)

const (
	// maxFailureDetail is the longest detail, in bytes, that a failed
	// instance takes from a line of the engine log.
	maxFailureDetail = 300
	// noReasonDetail is the detail of a failed instance whose engine gave no
	// reason and whose log tail holds no line that looks like an error.
	noReasonDetail = "The engine stopped and gave no reason. The engine log may say more."
)

// failureDetail returns the detail of an instance that failed while its
// engine gave no detail: the last line of the log tail that looks like an
// error, or noReasonDetail when no line does. The key is masked before the
// line is cut, so a cut cannot leave a part of the key. The detail holds
// nothing that the log line does not hold.
func failureDetail(key engine.Secret, tail []string) string {
	for i := len(tail) - 1; i >= 0; i-- {
		line := strings.TrimSpace(tail[i])
		if isErrorLine(line) {
			return cutText(maskText(key, line), maxFailureDetail)
		}
	}
	return noReasonDetail
}

// isErrorLine reports whether a log line looks like an error. A Python
// exception prints "ValueError: ..." or "RuntimeError: ...", many programs
// print "error: ...", and a Python logger starts a line with its level,
// "ERROR".
func isErrorLine(line string) bool {
	return strings.Contains(line, "Error:") || strings.Contains(line, "error:") || strings.HasPrefix(line, "ERROR")
}

// cutText returns s cut to at most n bytes at the start of a character, with
// "…" at the end when it was cut.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
