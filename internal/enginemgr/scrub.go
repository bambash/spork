package enginemgr

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// minScrubPath is the shortest folder that scrub replaces. A shorter text
// would match too much.
const minScrubPath = 4

// userInfo matches the user part of an address such as
// "https://user:pass@host": the scheme, then everything up to and including
// the "@".
var userInfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@]+@`)

// scrubber removes what a text of a tool must not show: the home folder of
// Spork and the profile folder of the user become short names, and the user
// part of an address is cut. The installer builds one for its home.
type scrubber struct {
	home, profile string
	// homeRe and profileRe match the two folders, or are nil when the
	// folder is too short to replace.
	homeRe, profileRe *regexp.Regexp
}

// newScrubber returns the scrubber for the home folder of Spork. The profile
// folder is the one of os.UserHomeDir; it is empty when that fails.
func newScrubber(home string) scrubber {
	profile, err := os.UserHomeDir()
	if err != nil {
		profile = ""
	}
	return scrubber{
		home: home, profile: profile,
		homeRe: pathPattern(home), profileRe: pathPattern(profile),
	}
}

// pathPattern returns the pattern of a folder: either slash direction
// matches a separator, and on Windows the letter case does not count. It
// returns nil for a path that is empty or too short.
func pathPattern(p string) *regexp.Regexp {
	if len(p) < minScrubPath {
		return nil
	}
	var b strings.Builder
	if runtime.GOOS == "windows" {
		b.WriteString("(?i)")
	}
	for _, r := range filepath.Clean(p) {
		if r == '/' || r == '\\' {
			b.WriteString(`[\\/]`)
		} else {
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	return regexp.MustCompile(b.String())
}

// scrub applies the rules in their order: the home folder becomes
// "<spork home>", the profile folder becomes "<home>", and the user part of
// an address is cut.
func (s scrubber) scrub(text string) string {
	if s.homeRe != nil {
		text = s.homeRe.ReplaceAllLiteralString(text, "<spork home>")
	}
	if s.profileRe != nil {
		text = s.profileRe.ReplaceAllLiteralString(text, "<home>")
	}
	return userInfo.ReplaceAllString(text, "${1}")
}

// boundTail returns the last maxTailLines lines, each cut to maxTailLine
// bytes and scrubbed.
func (s scrubber) boundTail(lines []string) []string {
	if len(lines) > maxTailLines {
		lines = lines[len(lines)-maxTailLines:]
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, cut(s.scrub(line), maxTailLine))
	}
	return out
}

// joinTail returns the lines as the detail of a failure.
func (s scrubber) joinTail(lines []string) string {
	return cut(strings.Join(s.boundTail(lines), "\n"), maxDetailBytes)
}
