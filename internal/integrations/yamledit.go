package integrations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// utf8BOM is the UTF-8 byte-order mark. The TOML and YAML editors keep it and read past it.
const utf8BOM = "\xef\xbb\xbf"

// yamlKeyRe matches a key line. Group 1 is the indent, group 2 the key, and
// group 3 the text after the colon. A key that needs quotes does not match.
var yamlKeyRe = regexp.MustCompile(`^( *)([A-Za-z0-9_][A-Za-z0-9_.-]*)[ ]*:(?:[ ]+(.*))?$`)

// yamlAnchorRe finds an anchor or an alias at the start of a token.
var yamlAnchorRe = regexp.MustCompile(`(^|[ \t:\-\[{,])[&*]`)

// yamlLine is one line of a document. end is "\n", "\r\n", or "" for the
// last line of a document that has no final newline.
type yamlLine struct {
	text string
	end  string
}

// yamlDoc is a document split into lines.
type yamlDoc struct {
	bom   string
	nl    string
	lines []yamlLine
}

// yamlFind is where the editor found a block and one key in it. An index is
// -1 when the thing is missing.
type yamlFind struct {
	// key is the line of the top-level key, or -1.
	key int
	// child is the line of the key inside the block, or -1.
	child int
	// indent is the indent of the keys of the block, or 0 when the block has
	// no key line yet.
	indent int
	// last is the last content line of the block, or key.
	last int
}

// setYAML returns doc with the scalar at path set to value. value is YAML
// text: a double-quoted string from JSONString, or a number. path is a
// top-level key and a key inside its block mapping. The editor changes the
// bytes of that one value, or inserts one line or one block. Every other byte
// stays. It refuses a document whose form it does not read in full.
func setYAML(doc []byte, path []string, value string) ([]byte, error) {
	if len(path) != 2 {
		return nil, fmt.Errorf("a YAML edit needs two keys, not %d", len(path))
	}
	if yamlBadText(value) {
		return nil, errors.New("a YAML value holds a control or an unusual character")
	}
	if strings.HasPrefix(value, `"`) {
		var s string
		if json.Unmarshal([]byte(value), &s) == nil && yamlBadText(s) {
			return nil, errors.New("a YAML value holds a control or an unusual character")
		}
	}
	d, err := parseYAMLDoc(doc)
	if err != nil {
		return nil, err
	}
	if len(d.lines) == 0 {
		return []byte(d.bom + path[0] + ":" + d.nl + "  " + path[1] + ": " + value + d.nl), nil
	}
	f, err := findYAML(d.lines, path)
	if err != nil {
		return nil, err
	}
	lines := d.lines
	switch {
	case f.key < 0:
		if n := len(d.lines); n > 0 && d.lines[n-1].end == "" && yamlEndsInBlockScalar(d.lines) {
			return nil, errors.New("the file ends in a block scalar with no final newline, so the editor does not append to it")
		}
		lines = yamlInsert(lines, len(lines)-1, []string{path[0] + ":", "  " + path[1] + ": " + value}, d.nl)
	case f.child >= 0:
		start, end, err := yamlValue(lines, f.child, f.indent, path[1])
		if err != nil {
			return nil, err
		}
		t := lines[f.child].text
		lines[f.child].text = t[:start] + value + t[end:]
	default:
		indent := f.indent
		if indent == 0 {
			indent = 2
		}
		lines = yamlInsert(lines, f.last, []string{strings.Repeat(" ", indent) + path[1] + ": " + value}, d.nl)
	}
	return yamlJoin(d.bom, lines), nil
}

// getYAML returns the string at path, and false when there is none or when
// the editor cannot read the document. A double-quoted value gives its
// unescaped text, and a single-quoted value gives its text with each doubled
// quote read as one quote.
func getYAML(doc []byte, path []string) (string, bool) {
	v, ok := rawYAML(doc, path)
	if !ok {
		return "", false
	}
	// Only a quoted scalar starts with a quote, so the first byte gives its kind.
	if len(v) > 0 {
		switch v[0] {
		case '"':
			var s string
			if json.Unmarshal([]byte(v), &s) != nil {
				return "", false
			}
			return s, true
		case '\'':
			return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), true
		}
	}
	return v, true
}

// rawYAML returns the text of the value at path as the file holds it, and
// false when there is none or when the editor cannot read the document.
func rawYAML(doc []byte, path []string) (string, bool) {
	if len(path) != 2 {
		return "", false
	}
	d, err := parseYAMLDoc(doc)
	if err != nil {
		return "", false
	}
	f, err := findYAML(d.lines, path)
	if err != nil || f.child < 0 {
		return "", false
	}
	start, end, err := yamlValue(d.lines, f.child, f.indent, path[1])
	if err != nil {
		return "", false
	}
	return d.lines[f.child].text[start:end], true
}

// checkYAMLFormat reports whether the editor can read doc. An empty file is
// fine.
func checkYAMLFormat(doc []byte) error {
	_, err := setYAML(doc, []string{"spork_check", "spork_check"}, `""`)
	return err
}

// parseYAMLDoc splits doc into lines. It refuses bytes that are not UTF-8
// and characters that YAML does not allow in a line.
func parseYAMLDoc(doc []byte) (yamlDoc, error) {
	var d yamlDoc
	if bytes.HasPrefix(doc, []byte(utf8BOM)) {
		d.bom = utf8BOM
		doc = doc[len(utf8BOM):]
	}
	if !utf8.Valid(doc) {
		return d, errors.New("the file is not valid UTF-8")
	}
	d.nl = "\n"
	if bytes.Contains(doc, []byte("\r\n")) {
		d.nl = "\r\n"
	}
	rest := string(doc)
	for rest != "" {
		i := strings.IndexByte(rest, '\n')
		if i < 0 {
			d.lines = append(d.lines, yamlLine{text: rest})
			break
		}
		text, end := rest[:i], "\n"
		if strings.HasSuffix(text, "\r") {
			text, end = text[:len(text)-1], "\r\n"
		}
		d.lines = append(d.lines, yamlLine{text: text, end: end})
		rest = rest[i+1:]
	}
	for i, l := range d.lines {
		if err := checkYAMLChars(l.text); err != nil {
			return d, fmt.Errorf("line %d: %w", i+1, err)
		}
	}
	if err := checkYAMLStructure(d.lines); err != nil {
		return d, err
	}
	return d, nil
}

// checkYAMLChars refuses a tab in the indent and a control character.
func checkYAMLChars(text string) error {
	lead := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
	if strings.Contains(lead, "\t") {
		return errors.New("a tab indents the line, and YAML needs spaces")
	}
	for _, r := range text {
		if (r < 0x20 && r != '\t') || yamlBadRune(r) {
			return errors.New("the line holds a control or an unusual character")
		}
	}
	return nil
}

// yamlBadRune reports whether a character is one that another YAML parser
// may read as a line end, a control character, or a character that YAML
// does not allow. Spork refuses a file that holds one, and a value that
// holds one.
func yamlBadRune(r rune) bool {
	switch {
	case r >= 0x80 && r <= 0x9f, r == 0x7f:
		return true
	case r == 0x2028, r == 0x2029, r == 0xfeff, r == 0xfffe, r == 0xffff:
		return true
	}
	return false
}

// yamlBadText reports whether a value holds a control or an unusual
// character, or is not UTF-8.
func yamlBadText(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || yamlBadRune(r) {
			return true
		}
	}
	return false
}

// checkYAMLStructure refuses a directive, a second document, a document end,
// and an anchor, an alias or a merge key anywhere in the file.
func checkYAMLStructure(lines []yamlLine) error {
	seen := false
	for i, l := range lines {
		t := l.text
		if yamlSkip(t) {
			continue
		}
		n := i + 1
		if strings.HasPrefix(t, "%") {
			return fmt.Errorf("line %d is a directive", n)
		}
		if strings.HasPrefix(t, "...") {
			return fmt.Errorf("line %d ends a document", n)
		}
		if strings.HasPrefix(t, "---") && (seen || !yamlMarkerRest(t[3:])) {
			return fmt.Errorf("line %d starts a second document, which the editor does not read", n)
		}
		seen = true
		body := yamlBare(t)
		if yamlAnchorRe.MatchString(body) || strings.Contains(body, "<<") {
			return fmt.Errorf("line %d holds an anchor, an alias or a merge key", n)
		}
		if yamlOpensUnclosed(t) {
			return fmt.Errorf("line %d opens a quote or a flow collection that does not close on it", n)
		}
	}
	return nil
}

// yamlBare returns a line without its comment and without the text of its
// quoted strings, so the syntax checks see only the syntax. A quoted string
// that does not close on the line stays as it is.
func yamlBare(t string) string {
	var b strings.Builder
	prev := byte(' ')
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c == '#' && (prev == ' ' || prev == '\t') {
			break
		}
		if (c == '"' || c == '\'') && strings.IndexByte(" :-[{,", prev) >= 0 {
			if end, ok := yamlQuoteEnd(t, i); ok {
				b.WriteString("\"\"")
				i = end - 1
				prev = '"'
				continue
			}
		}
		b.WriteByte(c)
		prev = c
	}
	return b.String()
}

// findYAML locates the top-level key path[0], its block, and the key path[1]
// in the block. It refuses a form that it does not read in full.
func findYAML(lines []yamlLine, path []string) (yamlFind, error) {
	f := yamlFind{key: -1, child: -1, last: -1}
	seen := false
	// owned says that a list at column 0 may follow: the last top-level key
	// that is not the block has an empty value.
	owned := false
	for i, l := range lines {
		t := l.text
		if yamlSkip(t) || strings.HasPrefix(t, "---") {
			continue
		}
		if !seen && yamlIndent(t) > 0 {
			return f, fmt.Errorf("line %d is indented, so the top-level keys are not at the start", i+1)
		}
		seen = true
		if yamlIndent(t) > 0 {
			continue
		}
		if yamlListLine(t) {
			if !owned {
				return f, fmt.Errorf("line %d is a list that no key before it owns", i+1)
			}
			continue
		}
		m := yamlKeyRe.FindStringSubmatchIndex(t)
		if m == nil {
			return f, fmt.Errorf("line %d is not a key that the editor reads", i+1)
		}
		owned = t[m[4]:m[5]] != path[0] && yamlEmptyRest(t, m)
		if t[m[4]:m[5]] != path[0] {
			continue
		}
		if f.key >= 0 {
			return f, fmt.Errorf("line %d sets %q a second time", i+1, path[0])
		}
		f.key = i
		if s := yamlRestStart(t, m); s < len(t) && t[s] != '#' {
			return f, fmt.Errorf("line %d: %q is not a block mapping", i+1, path[0])
		}
	}
	if f.key < 0 {
		return f, nil
	}
	f.last = f.key
	for i := f.key + 1; i < len(lines); i++ {
		t := lines[i].text
		if yamlSkip(t) {
			continue
		}
		ind := yamlIndent(t)
		if ind == 0 {
			break
		}
		if f.indent == 0 {
			f.indent = ind
		}
		if ind < f.indent {
			return f, fmt.Errorf("line %d: the indent does not match the block", i+1)
		}
		f.last = i
		if yamlBlockHeader(t) {
			return f, fmt.Errorf("line %d holds a block scalar, which the editor does not set in its block", i+1)
		}
		if ind > f.indent {
			continue
		}
		m := yamlKeyRe.FindStringSubmatchIndex(t)
		if m == nil {
			return f, fmt.Errorf("line %d is not a key that the editor reads", i+1)
		}
		if t[m[4]:m[5]] != path[1] {
			continue
		}
		if f.child >= 0 {
			return f, fmt.Errorf("line %d sets %q in %q a second time", i+1, path[1], path[0])
		}
		f.child = i
	}
	return f, nil
}

// yamlValue returns the bytes of the scalar that line i holds. It refuses a
// value that is not a scalar on that line, or that goes on another line.
// A quoted scalar starts with its quote, so the caller reads the quote from
// the first byte.
func yamlValue(lines []yamlLine, i, indent int, name string) (start, end int, err error) {
	t := lines[i].text
	m := yamlKeyRe.FindStringSubmatchIndex(t)
	if m == nil {
		return 0, 0, fmt.Errorf("line %d is not a key that the editor reads", i+1)
	}
	start = yamlRestStart(t, m)
	if start >= len(t) || t[start] == '#' {
		return 0, 0, fmt.Errorf("line %d: %q is not a scalar", i+1, name)
	}
	switch t[start] {
	case '{', '[', '|', '>', '&', '*', '!', '@', '`', '%', '?', ':':
		return 0, 0, fmt.Errorf("line %d: %q is not a scalar", i+1, name)
	case '"', '\'':
		c, ok := yamlQuoteEnd(t, start)
		if !ok {
			return 0, 0, fmt.Errorf("line %d: %q has a value over more than one line", i+1, name)
		}
		if !yamlTailOK(t[c:]) {
			return 0, 0, fmt.Errorf("line %d: %q is not a single scalar", i+1, name)
		}
		end = c
	default:
		if t[start] == '-' && (start+1 == len(t) || t[start+1] == ' ' || t[start+1] == '\t') {
			return 0, 0, fmt.Errorf("line %d: %q is not a scalar", i+1, name)
		}
		end = len(t)
		for k := start + 1; k < len(t); k++ {
			if t[k] == '#' && (t[k-1] == ' ' || t[k-1] == '\t') {
				end = k
				break
			}
		}
		for end > start && (t[end-1] == ' ' || t[end-1] == '\t') {
			end--
		}
		if v := t[start:end]; strings.Contains(v, ": ") || strings.HasSuffix(v, ":") {
			return 0, 0, fmt.Errorf("line %d: %q is not a simple scalar", i+1, name)
		}
	}
	for j := i + 1; j < len(lines); j++ {
		u := lines[j].text
		if yamlSkip(u) {
			continue
		}
		if yamlIndent(u) > indent {
			return 0, 0, fmt.Errorf("line %d: %q goes on more than one line", i+1, name)
		}
		break
	}
	return start, end, nil
}

// yamlInsert returns lines with texts added after line index after. A
// document that had no final newline keeps none: the last new line has no
// line end. after is -1 for an empty document.
func yamlInsert(lines []yamlLine, after int, texts []string, nl string) []yamlLine {
	absent := after >= 0 && lines[after].end == ""
	out := make([]yamlLine, 0, len(lines)+len(texts))
	out = append(out, lines[:after+1]...)
	if absent {
		out[after].end = nl
	}
	for i, t := range texts {
		end := nl
		if absent && i == len(texts)-1 {
			end = ""
		}
		out = append(out, yamlLine{text: t, end: end})
	}
	return append(out, lines[after+1:]...)
}

// yamlJoin returns the bytes of the lines, with the byte-order mark.
func yamlJoin(bom string, lines []yamlLine) []byte {
	var b strings.Builder
	b.WriteString(bom)
	for _, l := range lines {
		b.WriteString(l.text)
		b.WriteString(l.end)
	}
	return []byte(b.String())
}

// yamlSkip reports whether a line is blank or a comment.
func yamlSkip(text string) bool {
	t := strings.TrimLeft(text, " ")
	return t == "" || t[0] == '#'
}

// yamlIndent returns the number of spaces that start a line.
func yamlIndent(text string) int {
	return len(text) - len(strings.TrimLeft(text, " "))
}

// yamlMarkerRest reports whether the text after "---" is blank or a comment.
func yamlMarkerRest(rest string) bool {
	t := strings.TrimLeft(rest, " ")
	return t == "" || (t[0] == '#' && len(t) < len(rest))
}

// yamlRestStart returns the index of the text after the colon of a key line.
func yamlRestStart(t string, m []int) int {
	if m[6] < 0 {
		return len(t)
	}
	return m[6]
}

// yamlListLine reports whether a line is an item of a list: a dash that
// is followed by a space or by nothing.
func yamlListLine(t string) bool {
	return t == "-" || strings.HasPrefix(t, "- ")
}

// yamlEmptyRest reports whether a key line has no value on its line.
func yamlEmptyRest(t string, m []int) bool {
	s := yamlRestStart(t, m)
	return s >= len(t) || t[s] == '#'
}

// yamlValuePos returns the index of the value in a key line or a list item,
// or -1 when the line has none. A list item of a key is read the same way.
func yamlValuePos(t string) int {
	s := strings.TrimLeft(t, " ")
	base := len(t) - len(s)
	if yamlListLine(s) {
		inner := strings.TrimLeft(s[1:], " ")
		if inner == "" {
			return -1
		}
		off := base + len(s) - len(inner)
		if p := yamlValuePos(inner); p >= 0 {
			return off + p
		}
		return off
	}
	if m := yamlKeyRe.FindStringSubmatchIndex(t); m != nil {
		return yamlRestStart(t, m)
	}
	return -1
}

// yamlBlockHeader reports whether the value of a line is a block scalar: a
// literal or a folded scalar with any indicators.
func yamlBlockHeader(t string) bool {
	p := yamlValuePos(t)
	return p >= 0 && p < len(t) && (t[p] == '|' || t[p] == '>')
}

// yamlEndsInBlockScalar reports whether the last top-level key of the
// document holds a block scalar, or a line after it does.
func yamlEndsInBlockScalar(lines []yamlLine) bool {
	k := -1
	for i, l := range lines {
		if !yamlSkip(l.text) && !strings.HasPrefix(l.text, "---") && yamlIndent(l.text) == 0 {
			k = i
		}
	}
	if k < 0 {
		return false
	}
	for _, l := range lines[k:] {
		if yamlBlockHeader(l.text) {
			return true
		}
	}
	return false
}

// yamlOpensUnclosed reports whether a quote or a flow collection starts in
// a value on the line and does not close on it. A comment ends the scan.
func yamlOpensUnclosed(t string) bool {
	prev := byte(' ')
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c == '#' && (prev == ' ' || prev == '\t') {
			return false
		}
		if strings.IndexByte(" \t:-[{,", prev) >= 0 {
			switch c {
			case '"', '\'':
				end, ok := yamlQuoteEnd(t, i)
				if !ok {
					return true
				}
				i, prev = end-1, '"'
				continue
			case '[', '{':
				end, ok := yamlFlowEnd(t, i)
				if !ok {
					return true
				}
				i, prev = end-1, ']'
				continue
			}
		}
		prev = c
	}
	return false
}

// yamlFlowEnd returns the index after the bracket that closes the flow
// collection at i, and false when the line does not close it.
func yamlFlowEnd(t string, i int) (int, bool) {
	depth := 0
	for j := i; j < len(t); j++ {
		switch t[j] {
		case '"', '\'':
			end, ok := yamlQuoteEnd(t, j)
			if !ok {
				return 0, false
			}
			j = end - 1
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return j + 1, true
			}
		case '#':
			if j > 0 && (t[j-1] == ' ' || t[j-1] == '\t') {
				return 0, false
			}
		}
	}
	return 0, false
}

// yamlQuoteEnd returns the index after the quote that closes the string at s,
// and false when the string does not close on the line.
func yamlQuoteEnd(t string, s int) (int, bool) {
	if t[s] == '"' {
		for j := s + 1; j < len(t); j++ {
			switch t[j] {
			case '\\':
				j++
			case '"':
				return j + 1, true
			}
		}
		return 0, false
	}
	for j := s + 1; j < len(t); j++ {
		if t[j] == '\'' {
			if j+1 < len(t) && t[j+1] == '\'' {
				j++
				continue
			}
			return j + 1, true
		}
	}
	return 0, false
}

// yamlTailOK reports whether the text after a quoted value is blank or a
// comment that a space separates from the value.
func yamlTailOK(rest string) bool {
	t := strings.TrimLeft(rest, " \t")
	return t == "" || (t[0] == '#' && len(t) < len(rest))
}
