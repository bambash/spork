package fleet

import (
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// minKeyPart is the shortest part of a key that maskLines masks at the edge
// of the lines it gets. A shorter part tells too little of a key to matter,
// and could be the start or the end of an ordinary word.
const minKeyPart = 8

// maskText returns text with every occurrence of the key replaced by the
// mask. An engine can print its own settings, and with them its key.
func maskText(key engine.Secret, text string) string {
	secret := key.Reveal()
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, engine.Mask)
}

// maskLines returns a copy of the log lines with the key replaced by the
// mask. The result is never nil. Every log line passes through it before the
// line enters a snapshot, the state file, an event or an answer of the API.
//
// The log reader cuts a line that is longer than its limit into pieces, and
// it can start to read in the middle of such a line. So a key can be split.
// maskLines also masks:
//
//   - a key whose first part ends one line and whose rest starts the next;
//   - the end of a key at the start of the first line;
//   - the start of a key at the end of the last line, which an engine is
//     still writing.
//
// The last two apply to a part of minKeyPart characters or more.
func maskLines(key engine.Secret, lines []string) []string {
	out := make([]string, len(lines))
	copy(out, lines)
	secret := key.Reveal()
	if secret == "" || len(out) == 0 {
		return out
	}
	for i, line := range out {
		out[i] = strings.ReplaceAll(line, secret, engine.Mask)
	}
	// The mask holds no character of a key, so a part that is masked here
	// is never found a second time.
	for i := 0; i+1 < len(out); i++ {
		for cut := len(secret) - 1; cut >= 1; cut-- {
			if strings.HasSuffix(out[i], secret[:cut]) && strings.HasPrefix(out[i+1], secret[cut:]) {
				out[i] = out[i][:len(out[i])-cut] + engine.Mask
				out[i+1] = engine.Mask + out[i+1][len(secret)-cut:]
				break
			}
		}
	}
	first, last := 0, len(out)-1
	for part := len(secret) - 1; part >= minKeyPart; part-- {
		if strings.HasPrefix(out[first], secret[len(secret)-part:]) {
			out[first] = engine.Mask + out[first][part:]
			break
		}
	}
	for part := len(secret) - 1; part >= minKeyPart; part-- {
		if strings.HasSuffix(out[last], secret[:part]) {
			out[last] = out[last][:len(out[last])-part] + engine.Mask
			break
		}
	}
	return out
}

// logPieceBytes is the length at which proc.Tail cuts a long line into
// pieces: 64 KiB, as its doc comment says. A piece can be up to three bytes
// shorter, because a cut never splits a character.
const logPieceBytes = 64 << 10

// readTail returns the last lines of the log file, at most n, oldest first.
// The first line starts at the start of a line of the log: a piece that a
// cut of a long line or the edge of the read window starts in the middle of
// a line is dropped. So the edge of the window never cuts a key, and the
// mask finds every key.
func readTail(path string, n int) ([]string, error) {
	if n <= 0 {
		return []string{}, nil
	}
	// One line more than asked tells where the first one starts. The read
	// can start in the middle of a line only when the file holds more than
	// n+1 lines or pieces, and then that extra line is dropped.
	lines, err := proc.Tail(path, n+1)
	if err != nil {
		return nil, err
	}
	if len(lines) <= n {
		// The read started at the start of the file.
		return append([]string{}, lines...), nil
	}
	first := 1
	// A piece that follows a full piece continues the same line.
	for first < len(lines) && len(lines[first-1]) >= logPieceBytes-3 {
		first++
	}
	return append([]string{}, lines[first:]...), nil
}
