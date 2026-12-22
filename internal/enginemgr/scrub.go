package enginemgr

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
)

// minScrubPath is the shortest folder that scrub replaces. A shorter text
// would match too much.
const minScrubPath = 4

// userInfo matches the user part of an address such as
// "https://user:pass@host": the scheme, then everything up to and including
// the "@".
var userInfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@]+@`)

// The parts of a user name in a path. A character of a name is a JSON escape
// of a character outside ASCII, an apostrophe inside the name, or a plain
// character. An apostrophe ends a name only when no letter or digit follows it.
const (
	nameEscape = `\\u[0-9a-fA-F]{4}`
	nameQuote  = `'(?:[\p{L}\p{N}]|` + nameEscape + `)`
	nameEnd    = `(?:` + nameEscape + `|` + nameQuote + `|[^\\/:*?"<>|\s'])`
	nameInner  = `(?:` + nameEscape + `|` + nameQuote + `|[^\\/:*?"<>|\r\n'])`
)

// userFolder matches the name of a user in a Windows profile path, also when
// WSL shows the drive under /mnt, and also after a JSON escape of a line break
// or a tab. The known folders do not cover these: under WSL the profile of
// Spork is the Linux one, and Windows can give a profile in its short form. A
// name can hold spaces only when a separator or a quote ends it, so the text
// after an unquoted path stays. The name is replaced whole, also when it holds
// a JSON escape or an apostrophe.
var userFolder = regexp.MustCompile(`(?i)((?:(?:\b|\\[nrt])[a-z]:|[\\/]mnt[\\/]+[a-z])[\\/]+users[\\/]+)` +
	`(?:` + nameEnd + `(?:` + nameInner + `*` + nameEnd + `)?([\\/"]|'(?:[^\p{L}\p{N}\\]|$))|` + nameEnd + `+)`)

// profilePattern returns the pattern of the profile folder. It matches only
// when a separator, a quote, a space, punctuation or the end of the text
// follows the name, so a longer name is left to userFolder. The character that
// follows is captured, and the replacement writes it back.
func profilePattern(p string) *regexp.Regexp {
	re := pathPattern(p)
	if re == nil {
		return nil
	}
	return regexp.MustCompile(`(?:` + re.String() + `)(\\(?:[^u]|u(?:[^0-9a-fA-F]|$)|$)|'(?:[^\p{L}\p{N}\\]|$)|[^\p{L}\p{N}\\']|$)`)
}

// scrubber removes what a text of a tool must not show: the home folder of
// Spork and the profile folder of the user become short names, the name of
// a user in another Windows profile path becomes "<user>", and the user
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
		homeRe: pathPattern(home), profileRe: profilePattern(profile),
	}
}

// pathPattern returns the pattern of a folder. One or more separators of
// either direction match a separator, because JSON doubles a backslash. A
// character outside ASCII also matches its JSON escape. On Windows the letter
// case does not count. It returns nil for a path that is empty or too short.
func pathPattern(p string) *regexp.Regexp {
	if len(p) < minScrubPath {
		return nil
	}
	var b strings.Builder
	if runtime.GOOS == "windows" {
		b.WriteString("(?i)")
	}
	inSeparator := false
	for _, r := range filepath.Clean(p) {
		if r == '/' || r == '\\' {
			if !inSeparator {
				b.WriteString(`[\\/]+`)
			}
			inSeparator = true
			continue
		}
		inSeparator = false
		lit := regexp.QuoteMeta(string(r))
		if r < 0x80 {
			b.WriteString(lit)
			continue
		}
		b.WriteString("(?:" + lit + "|(?i:")
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\\u%04x`, unit)
		}
		b.WriteString("))")
	}
	return regexp.MustCompile(b.String())
}

// scrub applies the rules in their order: the home folder becomes
// "<spork home>", the profile folder becomes "<home>", the name of another
// user in a profile path becomes "<user>", and the user part of an address
// is cut.
func (s scrubber) scrub(text string) string {
	if s.homeRe != nil {
		text = s.homeRe.ReplaceAllLiteralString(text, "<spork home>")
	}
	if s.profileRe != nil {
		text = s.profileRe.ReplaceAllString(text, "<home>${1}")
	}
	text = userFolder.ReplaceAllString(text, "${1}<user>${2}")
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

// maxFailedChecks bounds the lines of failed checks in a detail. It leaves
// room for the last lines of the output.
const maxFailedChecks = 8

// joinTail returns the lines as the detail of a failure.
func (s scrubber) joinTail(lines []string) string { return s.joinDetail(nil, lines) }

// joinDetail returns the detail of a failure: the lines of the failed checks,
// and then the last lines of the output. Together they hold at most
// maxTailLines lines and maxDetailBytes bytes. The oldest lines of the output
// go first when there is too much.
func (s scrubber) joinDetail(checks, tail []string) string {
	head := s.boundTail(checks[:min(len(checks), maxFailedChecks)])
	rest := s.boundTail(tail)
	rest = rest[max(0, len(rest)-(maxTailLines-len(head))):]
	out := strings.Join(slices.Concat(head, rest), "\n")
	for len(out) > maxDetailBytes && len(rest) > 0 {
		rest = rest[1:]
		out = strings.Join(slices.Concat(head, rest), "\n")
	}
	return cut(out, maxDetailBytes)
}
