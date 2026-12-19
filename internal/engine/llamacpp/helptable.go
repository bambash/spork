package llamacpp

import (
	"slices"
	"strings"
)

// helpColumn is the column where llama-server starts the description of an
// option. A spelling list that is longer than the column stands alone on its
// line.
const helpColumn = 40

// Option is one option of the help text: every spelling that the build
// prints for it, and the facts that the table states.
type Option struct {
	// Spellings holds every spelling as printed, with the dashes in front:
	// the short ones, the long ones, the aliases and the negated forms.
	Spellings []string
	// Value is the placeholder that the table prints for the value of the
	// option, such as N or FNAME or [on|off]. It is empty for a switch.
	Value string
	// Env holds the environment variables that the build reads for the
	// option, as printed.
	Env []string
}

// TakesValue reports whether the table prints a value for the option.
func (o Option) TakesValue() bool { return o.Value != "" }

// Long returns the long spellings without the dashes in front, in the order
// of the table. A short spelling has one dash and one letter at most, or a
// few letters, and is not a long one.
func (o Option) Long() []string {
	var out []string
	for _, s := range o.Spellings {
		if name, ok := strings.CutPrefix(s, "--"); ok {
			out = append(out, name)
		}
	}
	return out
}

// Table is the option table of one build, as its help text prints it.
type Table struct {
	Options []Option
	// Skipped is the number of lines that the parser could not place. They
	// are not options. A text with many of them is not a help text of
	// llama-server.
	Skipped int
}

// ParseHelp reads the help text of llama-server. It is pure and never
// fails: a line that it does not know is skipped and counted. A text that
// holds no option gives an empty table.
//
// The text has one entry for each option. An entry starts at the first
// column with the spellings, separated by commas, then a value such as N or
// [on|off], then the description from column 40. More lines follow, indented
// to column 40: the rest of the description and "(env: NAME)".
func ParseHelp(text string) Table {
	var t Table
	var cur *Option
	flush := func() {
		if cur != nil {
			t.Options = append(t.Options, *cur)
			cur = nil
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case line == "":
			// A blank line inside a description ends nothing.
		case strings.HasPrefix(line, "----- "):
			flush()
		case line[0] == '-':
			flush()
			opt, ok := parseOptionLine(line)
			if !ok {
				t.Skipped++
				continue
			}
			cur = &opt
		case line[0] == ' ' || line[0] == '\t':
			if cur == nil {
				t.Skipped++
				continue
			}
			cur.Env = append(cur.Env, envNames(line)...)
		default:
			// Prose before the first section, or a footer.
			flush()
			t.Skipped++
		}
	}
	flush()
	return t
}

// parseOptionLine reads the first line of an entry.
func parseOptionLine(line string) (Option, bool) {
	left := line
	// A line that holds a description has blanks in front of column 40.
	if len(line) > helpColumn && line[helpColumn-2] == ' ' && line[helpColumn-1] == ' ' && line[helpColumn] != ' ' {
		left = line[:helpColumn]
	}
	var opt Option
	fields := strings.Fields(left)
	i := 0
	for ; i < len(fields); i++ {
		name, more := strings.CutSuffix(fields[i], ",")
		if !isSpelling(name) {
			break
		}
		opt.Spellings = append(opt.Spellings, name)
		if !more {
			i++
			break
		}
	}
	if len(opt.Spellings) == 0 {
		return Option{}, false
	}
	opt.Value = strings.Join(fields[i:], " ")
	return opt, true
}

// isSpelling reports whether text is a spelling of an option: one or two
// dashes, then a letter, then letters, digits, dots, dashes and
// underscores.
func isSpelling(text string) bool {
	rest, ok := strings.CutPrefix(text, "--")
	if !ok {
		rest, ok = strings.CutPrefix(text, "-")
	}
	if !ok || rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// envNames returns the variables of a line of the form "(env: NAME)". The
// line is a whole line of its own in the table.
func envNames(line string) []string {
	text := strings.TrimSpace(line)
	body, ok := strings.CutPrefix(text, "(env:")
	if !ok {
		return nil
	}
	body, ok = strings.CutSuffix(body, ")")
	if !ok {
		return nil
	}
	var out []string
	for name := range strings.SplitSeq(body, ",") {
		name = strings.TrimSpace(name)
		if name != "" && !strings.ContainsAny(name, " \t") {
			out = append(out, name)
		}
	}
	return out
}

// LongNames returns every long spelling of the table without the dashes, in
// order and without repeats.
func (t Table) LongNames() []string {
	var out []string
	for _, o := range t.Options {
		out = append(out, o.Long()...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Lookup returns the option that has the long spelling.
func (t Table) Lookup(long string) (Option, bool) {
	for _, o := range t.Options {
		if slices.Contains(o.Long(), long) {
			return o, true
		}
	}
	return Option{}, false
}

// EnvNames returns every environment variable that the table prints, in
// order and without repeats.
func (t Table) EnvNames() []string {
	var out []string
	for _, o := range t.Options {
		out = append(out, o.Env...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
