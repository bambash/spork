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

// endsAfterPath holds the characters that may follow a folder or a path behind it.
// Any other character means that the name goes on, so the folder is not replaced.
const endsAfterPath = `"':,;)]`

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
// A match that the rule of replaceable refuses stays as it is, so that clean drops
// the line.
func (f knownFolder) replace(line string) string {
	var b strings.Builder
	last := 0
	for _, loc := range f.pattern.FindAllStringSubmatchIndex(line, -1) {
		prefix := line[loc[2]:loc[3]]
		rel := group(line, loc, 4)
		suffix := group(line, loc, 6)
		if !replaceable(rel, suffix, line[loc[1]:]) {
			continue
		}
		name := f.words
		if rel != "" {
			name = strings.Join(strings.FieldsFunc(rel, isSeparator), "/")
		}
		b.WriteString(line[last:loc[0]])
		b.WriteString(prefix + name + suffix)
		last = loc[1]
	}
	b.WriteString(line[last:])
	return b.String()
}

// group returns the text of a group of a match, or "" when the group did not take part.
func group(line string, loc []int, i int) string {
	if loc[i] < 0 {
		return ""
	}
	return line[loc[i]:loc[i+1]]
}

// replaceable says whether a folder match may be replaced. The folder, or the path
// behind it, must end where a path ends. A name that goes on, such as "Example-27B-NVFP4
// old" or "sub dir/x", holds a part of another folder name, so the match stays.
// The rest is the text of the line after the match.
func replaceable(rel, suffix, rest string) bool {
	switch {
	case suffix == "":
		return true
	case strings.Contains(endsAfterPath, suffix):
		return true
	case rel != "" && suffix == " ":
		// A space ends a relative name, unless the next word holds a separator.
		next, _, _ := strings.Cut(rest, " ")
		return !strings.ContainsAny(next, `/\`)
	default:
		return false
	}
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
