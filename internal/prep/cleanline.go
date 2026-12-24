package prep

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// pathSign matches what can be a part of a path after the known folders are replaced:
// a backslash, a slash that starts a path, or a step to the parent folder. A slash
// between two names, as in "vision/mmproj", does not match.
var pathSign = regexp.MustCompile(`\\|(?:^|[^A-Za-z0-9._])/|\.\./`)

// folderName is a folder that Spork knows, and the words that stand for it in a line.
type folderName struct{ path, words string }

// knownFolder finds one folder in a line.
type knownFolder struct {
	pattern *regexp.Regexp
	words   string
}

// lineCleaner makes a line of the converter safe to keep and to show (D1643). The zero
// value knows no folder, so it drops every line that holds a path.
type lineCleaner struct{ folders []knownFolder }

// newLineCleaner returns the cleaner for the folders. The longest folder comes first,
// so a folder inside another one keeps its own words. The fold argument says whether
// the letter case of a path counts.
func newLineCleaner(fold bool, names ...folderName) lineCleaner {
	names = slices.Clone(names)
	slices.SortStableFunc(names, func(a, b folderName) int { return cmp.Compare(len(b.path), len(a.path)) })
	var c lineCleaner
	for _, n := range names {
		if p := folderPattern(n.path, fold); p != nil {
			c.folders = append(c.folders, knownFolder{pattern: p, words: n.words})
		}
	}
	return c
}

func isSeparator(r rune) bool { return r == '/' || r == '\\' }

// folderPattern returns the pattern of a folder: the character before it, the relative
// name behind it, and the character after it. It returns nil for a path with fewer than
// two parts, which would match too much, and for a path that is not valid UTF-8. A line
// with such a path is then dropped.
func folderPattern(path string, fold bool) *regexp.Regexp {
	parts := strings.FieldsFunc(path, isSeparator)
	if len(parts) < 2 {
		return nil
	}
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	flags, root := "", ""
	if fold {
		flags = "(?i)"
	}
	if path[0] == '/' || path[0] == '\\' {
		root = `[\\/]+`
	}
	p, err := regexp.Compile(flags + `(^|[^A-Za-z0-9._-])` + root + strings.Join(parts, `[\\/]+`) +
		`(?:[\\/]+([A-Za-z0-9._-]+(?:[\\/]+[A-Za-z0-9._-]+)*))?[\\/]*($|[^A-Za-z0-9._-])`)
	if err != nil {
		return nil
	}
	return p
}

// replace puts the relative name, or the words of the folder, in place of each path.
func (f knownFolder) replace(line string) string {
	return f.pattern.ReplaceAllStringFunc(line, func(match string) string {
		g := f.pattern.FindStringSubmatch(match)
		if g == nil {
			return match
		}
		name := f.words
		if g[2] != "" {
			name = strings.Join(strings.FieldsFunc(g[2], isSeparator), "/")
		}
		return g[1] + name + g[3]
	})
}

// clean returns the line without the path of a folder. It returns false when no safe
// line is left. A line that can still hold a path is dropped whole, because the rest of
// a cut path can name a folder.
func (c lineCleaner) clean(line string) (string, bool) {
	line = ansiCode.ReplaceAllString(line, "")
	for _, f := range c.folders {
		line = f.replace(line)
	}
	unsafe := pathSign.MatchString(line) ||
		strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r > '~' })
	if unsafe {
		return "", false
	}
	return line, true
}

// reason returns the text of an error line for the failure of a job, at most
// maxTailLine characters, or "" when no safe text is left.
func (c lineCleaner) reason(text string) string {
	text, ok := c.clean(text)
	if !ok {
		return ""
	}
	text = strings.TrimSpace(text)
	if len(text) > maxTailLine {
		text = text[:maxTailLine-3] + "..."
	}
	return text
}
