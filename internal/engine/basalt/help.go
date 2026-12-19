package basalt

import (
	"slices"
	"strings"
)

// HelpTable is what ParseHelp reads from the help text of a build.
type HelpTable struct {
	// Options are the long option names of the table without the dashes,
	// in order and without repeats.
	Options []string
	// Skipped counts the lines in the option column that start with a dash
	// and hold no long option name that ParseHelp can read. Prose and
	// continuation lines are not counted: a help text has many of them.
	Skipped int
}

// Has reports whether the table lists the option.
func (t HelpTable) Has(name string) bool { return slices.Contains(t.Options, name) }

// ParseHelp reads the option names from the help text of a build. It reads
// the two layouts that Basalt prints: the engine's table and the server's
// table of the parser of the Python standard library. In both, an option
// starts a line that is indented by two blanks and begins with a dash. The
// names stand in the first column, and a run of two blanks ends it. A name
// is "--" and a lower-case word with single dashes in it. A line may name
// several options ("--grammar, --no-grammar"), and an option may stand on
// several lines.
//
// ParseHelp is pure and never fails. A line it cannot read is skipped and
// counted. A text that is not a help text gives an empty table.
func ParseHelp(text string) HelpTable {
	var t HelpTable
	seen := make(map[string]bool)
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "  -") || strings.HasPrefix(line, "   ") {
			continue
		}
		names := optionColumn(strings.TrimSpace(line))
		if len(names) == 0 {
			t.Skipped++
			continue
		}
		for _, name := range names {
			if !seen[name] {
				seen[name] = true
				t.Options = append(t.Options, name)
			}
		}
	}
	return t
}

// optionColumn returns the long option names in the first column of one
// option line.
func optionColumn(line string) []string {
	column := line
	if i := strings.Index(line, "  "); i >= 0 {
		column = line[:i]
	}
	var names []string
	for word := range strings.FieldsSeq(column) {
		word = strings.TrimSuffix(word, ",")
		if name, ok := strings.CutPrefix(word, "--"); ok && isOptionName(name) {
			names = append(names, name)
		}
	}
	return names
}

// isOptionName reports whether name is a lower-case word with single dashes
// in it, as every option of Basalt is spelled.
func isOptionName(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-':
			if name[i-1] == '-' || i == len(name)-1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// hasConfigCheck reports whether the top-level help names the command
// "config check". A build that has the command lists it in its usage.
func hasConfigCheck(mainHelp string) bool {
	for line := range strings.Lines(mainHelp) {
		fields := strings.Fields(line)
		for i := 0; i+2 < len(fields); i++ {
			if fields[i] == "basalt" && fields[i+1] == "config" && fields[i+2] == "check" {
				return true
			}
		}
	}
	return false
}
