package vllm

import (
	"regexp"
	"slices"
	"strings"
)

// HelpOption is one option of the table that "vllm serve --help=all" prints.
type HelpOption struct {
	// Long holds every long spelling without the dashes, in the order of
	// the text: "enable-prefix-caching", "no-enable-prefix-caching".
	Long []string
	// Short holds every short spelling without the dash: "asc", "tp".
	Short []string
	// Negated holds the long spellings that turn a switch off. They are part
	// of Long as well.
	Negated []string
	// Value is true when the option takes a value. A switch does not.
	Value bool
	// Choices are the values that the text lists, or nil.
	Choices []string
	// Group is the section of the text that holds the option.
	Group string
}

// Name returns the first long spelling, or an empty text.
func (o HelpOption) Name() string {
	if len(o.Long) == 0 {
		return ""
	}
	return o.Long[0]
}

// HelpTable is the option table of one build, as ParseHelp reads it.
type HelpTable struct {
	// Options are the options with a long spelling, in the order of the text.
	Options []HelpOption
	// Groups are the section names, in the order of the text.
	Groups []string
	// Skipped is the number of lines that look like the head of an option and
	// that the parser could not read. It is a fact of the text, not an error.
	Skipped int
}

// Lookup returns the option that has the long spelling name, which holds no
// dashes. The negated spelling of a switch finds the switch.
func (t HelpTable) Lookup(name string) (HelpOption, bool) {
	for _, o := range t.Options {
		if slices.Contains(o.Long, name) {
			return o, true
		}
	}
	return HelpOption{}, false
}

// LongNames returns every long spelling of the table without the dashes, in
// the order of the text.
func (t HelpTable) LongNames() []string {
	var out []string
	for _, o := range t.Options {
		out = append(out, o.Long...)
	}
	return out
}

var (
	// groupLine is the head of a section: a short title with a colon.
	groupLine = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 ]{0,38}:$`)
	// optionLine is the head of an option: exactly two blanks, then a
	// spelling. A description line that starts with a dash and a blank, and
	// the examples at the end of the text, do not match.
	optionLine = regexp.MustCompile(`^  --?[A-Za-z0-9]`)
	// quoted finds the values of a choice list that Python printed as a list.
	quoted = regexp.MustCompile(`'([^']*)'`)
)

// ParseHelp reads the option table of "vllm serve --help=all". It is pure and
// it never fails: a line that it does not understand is skipped and counted
// in HelpTable.Skipped, and a text that holds no table gives an empty table.
//
// The text is an argparse table. An option has a head line with two blanks
// in front: its spellings, separated by commas, and a value name or a list of
// choices. The description follows on the next lines. The head of a switch
// often holds the negated spelling too: "--name, --no-name".
func ParseHelp(text string) HelpTable {
	var table HelpTable
	group := ""
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case groupLine.MatchString(line):
			group = strings.TrimSuffix(line, ":")
			table.Groups = append(table.Groups, group)
		case optionLine.MatchString(line):
			opt, ok := parseHead(line[2:])
			if !ok {
				table.Skipped++
				continue
			}
			opt.Group = group
			table.Options = append(table.Options, opt)
		}
	}
	return table
}

// parseHead reads the head of one option, without the two blanks in front.
func parseHead(head string) (HelpOption, bool) {
	// The description may follow on the same line after two or more blanks.
	if i := strings.Index(head, "  "); i >= 0 {
		head = head[:i]
	}
	var opt HelpOption
	for _, part := range splitTop(head, ',') {
		fields := splitTop(strings.TrimSpace(part), ' ')
		if len(fields) == 0 {
			return HelpOption{}, false
		}
		spelling := fields[0]
		if rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), spelling)); rest != "" {
			opt.Value = true
			if opt.Choices == nil {
				opt.Choices = choicesOf(rest)
			}
		}
		switch {
		case strings.HasPrefix(spelling, "--") && len(spelling) > 2 && isSpelling(spelling[2:]):
			opt.Long = append(opt.Long, spelling[2:])
		case strings.HasPrefix(spelling, "-") && !strings.HasPrefix(spelling, "--") && len(spelling) > 1 && isSpelling(spelling[1:]):
			opt.Short = append(opt.Short, spelling[1:])
		default:
			return HelpOption{}, false
		}
	}
	if len(opt.Long) == 0 {
		return HelpOption{}, false
	}
	for _, name := range opt.Long {
		if positive, ok := strings.CutPrefix(name, "no-"); ok && slices.Contains(opt.Long, positive) {
			opt.Negated = append(opt.Negated, name)
		}
	}
	return opt, true
}

// isSpelling reports whether text can be the name of an option: letters,
// digits, dashes and underscores. A dot would be a JSON key of the option.
func isSpelling(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// choicesOf returns the choices in a value description: "{a,b}" or
// "['a', 'b']". It returns nil for a plain value name.
func choicesOf(value string) []string {
	if i := strings.IndexByte(value, '{'); i >= 0 {
		if j := strings.IndexByte(value[i:], '}'); j > 0 {
			return strings.Split(value[i+1:i+j], ",")
		}
	}
	if strings.HasPrefix(value, "[") {
		var out []string
		for _, m := range quoted.FindAllStringSubmatch(value, -1) {
			out = append(out, m[1])
		}
		return out
	}
	return nil
}

// splitTop splits text at sep outside of brackets, braces and quotes.
func splitTop(text string, sep byte) []string {
	var parts []string
	depth, start := 0, 0
	quote := byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth = max(depth-1, 0)
		case c == sep && depth == 0:
			if part := strings.TrimSpace(text[start:i]); part != "" {
				parts = append(parts, part)
			}
			start = i + 1
		}
	}
	if part := strings.TrimSpace(text[start:]); part != "" {
		parts = append(parts, part)
	}
	return parts
}
