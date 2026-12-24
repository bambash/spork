package integrations

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxKeyParts limits the parts of a header or a key. Each key line keeps a
// copy of the path of its table, so a path without a limit lets a small file
// use a great deal of memory (D1662).
const maxKeyParts = 32

// tomlEntry is one table header or one key line of a document. The value of
// a key line can go on over more lines.
type tomlEntry struct {
	// line is the number of its first line, from 1.
	line int
	// header marks a table header, and array one in double brackets.
	header, array bool
	// table is the table that holds a key line, and full is the whole path
	// of the key or of the header.
	table, full []string
	// start and end are the bytes of the value of a key line.
	start, end int
	// scalar says that the value is no array and no inline table.
	scalar bool
	// long says that the value holds a string of the form that can go over
	// more than one line.
	long bool
	// next is the index after the last line of the entry.
	next int
}

// tomlReader reads the headers and the keys of a document. It keeps no
// value, and its errors hold a line number and no text of the document.
type tomlReader struct {
	s    string
	i    int
	long bool
}

// readTOML returns the headers and the key lines of doc in their order.
func readTOML(doc []byte) ([]tomlEntry, error) {
	r := &tomlReader{s: string(doc)}
	for n, l := range strings.Split(r.s, "\n") {
		if !utf8.ValidString(l) {
			return nil, fmt.Errorf("line %d is not valid UTF-8", n+1)
		}
	}
	if strings.HasPrefix(r.s, utf8BOM) {
		r.i = len(utf8BOM)
	}
	var out []tomlEntry
	var table []string
	line := 1
	for r.i < len(r.s) {
		from := r.i
		if !r.lineEnd() {
			e := tomlEntry{line: line}
			r.long = false
			if r.s[r.i] == '[' {
				if !r.header(&e) {
					return nil, fmt.Errorf("line %d is not a table header that Spork can read", line)
				}
				table = e.full
			} else if err := r.keyLine(&e, table); err != nil {
				return nil, err
			}
			e.next = r.i
			out = append(out, e)
		}
		line += strings.Count(r.s[from:r.i], "\n")
	}
	return out, nil
}

// lineEnd passes spaces, a comment and the line end. It returns false when
// other text comes first, and then r.i is at that text.
func (r *tomlReader) lineEnd() bool {
	r.space()
	if r.i < len(r.s) && r.s[r.i] == '#' {
		r.comment()
	}
	return r.i == len(r.s) || r.take("\n") || r.take("\r\n")
}

// comment moves to the line feed that ends a comment, or to the end.
func (r *tomlReader) comment() {
	for r.i < len(r.s) && r.s[r.i] != '\n' {
		r.i++
	}
}

func (r *tomlReader) space() {
	for r.i < len(r.s) && (r.s[r.i] == ' ' || r.s[r.i] == '\t') {
		r.i++
	}
}

// take passes text when it comes next.
func (r *tomlReader) take(text string) bool {
	if !strings.HasPrefix(r.s[r.i:], text) {
		return false
	}
	r.i += len(text)
	return true
}

func (r *tomlReader) header(e *tomlEntry) bool {
	r.i++
	e.header, e.array = true, r.take("[")
	path, ok := r.path()
	if !ok {
		return false
	}
	e.full = path
	closing := "]"
	if e.array {
		closing = "]]"
	}
	return r.take(closing) && r.lineEnd()
}

func (r *tomlReader) keyLine(e *tomlEntry, table []string) error {
	path, ok := r.path()
	if !ok || !r.take("=") {
		return fmt.Errorf("line %d holds a key that Spork cannot read", e.line)
	}
	e.table, e.full = table, slices.Concat(table, path)
	r.space()
	e.start = r.i
	ok = r.value(e)
	e.end, e.long = r.i, r.long
	if !ok || !r.lineEnd() {
		return fmt.Errorf("line %d holds a value that Spork cannot read", e.line)
	}
	return nil
}

// path reads a key of one part, or of more parts with dots between them. It
// refuses a path of more than maxKeyParts parts.
func (r *tomlReader) path() ([]string, bool) {
	var out []string
	for {
		r.space()
		part, ok := r.part()
		if !ok {
			return nil, false
		}
		out = append(out, part)
		if len(out) > maxKeyParts {
			return nil, false
		}
		r.space()
		if !r.take(".") {
			return out, true
		}
	}
}

// part reads one part of a key: bare, or in quotes of one of the two kinds.
func (r *tomlReader) part() (string, bool) {
	from := r.i
	if r.i < len(r.s) && (r.s[r.i] == '"' || r.s[r.i] == '\'') {
		if !r.str() || r.long {
			return "", false
		}
		return tomlText(r.s[from:r.i])
	}
	for r.i < len(r.s) && tomlBare(r.s[r.i]) {
		r.i++
	}
	return r.s[from:r.i], r.i > from
}

// value passes the value at r.i.
func (r *tomlReader) value(e *tomlEntry) bool {
	if r.i >= len(r.s) {
		return false
	}
	switch r.s[r.i] {
	case '[', '{':
		return r.group()
	case '"', '\'':
		e.scalar = true
		return r.str()
	}
	e.scalar = true
	from := r.i
	for r.i < len(r.s) {
		c := r.s[r.i]
		// One space can stand between a date and its time.
		time := c == ' ' && r.i-from == len("2026-01-02") && r.i+1 < len(r.s) &&
			r.s[r.i+1] >= '0' && r.s[r.i+1] <= '9'
		if !time && !tomlBare(c) && c != '+' && c != '.' && c != ':' {
			break
		}
		r.i++
	}
	return r.i > from
}

// group passes an array or an inline table, also over more lines.
func (r *tomlReader) group() bool {
	var open []byte
	for r.i < len(r.s) {
		c := r.s[r.i]
		switch c {
		case '"', '\'':
			if !r.str() {
				return false
			}
			continue
		case '#':
			r.comment()
			continue
		case '[':
			open = append(open, ']')
		case '{':
			open = append(open, '}')
		case ']', '}':
			if open[len(open)-1] != c {
				return false
			}
			open = open[:len(open)-1]
		}
		r.i++
		if len(open) == 0 {
			return true
		}
	}
	return false
}

// str passes the string at r.i. It sets r.long for a string in three
// quotes, which can go over more than one line.
func (r *tomlReader) str() bool {
	quote := r.s[r.i : r.i+1]
	long := strings.HasPrefix(r.s[r.i:], strings.Repeat(quote, 3))
	if long {
		quote = strings.Repeat(quote, 3)
		r.long = true
	}
	r.i += len(quote)
	for r.i < len(r.s) {
		switch {
		case r.take(quote):
			// The text of a long string can end with quotes of its own.
			for long && r.take(quote[:1]) {
				continue
			}
			return true
		case !long && r.s[r.i] == '\n':
			return false
		case quote[0] == '"' && r.s[r.i] == '\\':
			r.i++
			if r.i < len(r.s) && r.s[r.i] != '\n' {
				r.i++
			}
		default:
			r.i++
		}
	}
	return false
}

// tomlBare reports whether c can stand in a key without quotes.
func tomlBare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// tomlText returns the text of a string on one line, given with its quotes.
func tomlText(raw string) (string, bool) {
	if raw[0] == '\'' {
		return raw[1 : len(raw)-1], true
	}
	s, err := strconv.Unquote(raw)
	return s, err == nil
}

// hasPrefixParts reports whether a starts with every part of b.
func hasPrefixParts(a, b []string) bool {
	return len(a) >= len(b) && slices.Equal(a[:len(b)], b)
}

// tomlFind is where a setting is, or where it goes.
type tomlFind struct {
	// key is the key line of the setting, or nil.
	key *tomlEntry
	// insert is the index after the last key line of the table, 0 for a top
	// level without keys, or -1 when the table is missing.
	insert int
}

// findTOML looks for key in the table ("" for the top level). It refuses a
// document in which the key is there twice, or in which the key or the table
// is defined in another form, because an added line would then define it a
// second time (D1662).
func findTOML(entries []tomlEntry, table, key string) (tomlFind, error) {
	var f tomlFind
	var want []string
	if table != "" {
		want, f.insert = strings.Split(table, "."), -1
	}
	target := slices.Concat(want, []string{key})
	for i := range entries {
		e := &entries[i]
		if e.header {
			switch {
			case hasPrefixParts(e.full, target):
				return f, fmt.Errorf("line %d defines %s as a table", e.line, key)
			case e.array && hasPrefixParts(want, e.full):
				return f, fmt.Errorf("line %d defines the table %s in a form that Spork does not change", e.line, table)
			case slices.Equal(e.full, want):
				if f.insert >= 0 {
					return f, fmt.Errorf("line %d defines the table %s a second time", e.line, table)
				}
				f.insert = e.next
			}
			continue
		}
		own := slices.Equal(e.table, want)
		switch {
		case own && slices.Equal(e.full, target):
			if f.key != nil {
				return f, fmt.Errorf("line %d sets %s a second time", e.line, key)
			}
			f.key = e
		case own && hasPrefixParts(e.full, target):
			return f, fmt.Errorf("line %d defines %s as a table", e.line, key)
		case hasPrefixParts(target, e.full), hasPrefixParts(e.full, want) && !hasPrefixParts(e.table, want):
			return f, fmt.Errorf("line %d defines the table %s in a form that Spork does not change", e.line, table)
		}
		if own {
			f.insert = e.next
		}
	}
	return f, nil
}

// setTOML returns doc with key set to value, which is TOML text, in the
// table ("" for the top level). It changes the bytes of the value and keeps
// the comment after it, or inserts one line after the last key line of the
// table, or appends the table at the end. Every other byte stays. It refuses
// a document that it cannot read in full, a string over more than one line,
// a value to replace that is an array or an inline table, and what findTOML
// refuses. A refusal names the line and holds no text of the document.
func setTOML(doc []byte, table, key, value string) ([]byte, error) {
	entries, err := readTOML(doc)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.long {
			return nil, fmt.Errorf("line %d has a string of more than one line, which Spork does not change", e.line)
		}
	}
	f, err := findTOML(entries, table, key)
	if err != nil {
		return nil, err
	}
	if f.key != nil {
		if !f.key.scalar {
			return nil, fmt.Errorf("line %d holds a value that Spork does not change", f.key.line)
		}
		return splice(doc, f.key.start, f.key.end, value), nil
	}
	start := 0
	if bytes.HasPrefix(doc, []byte(utf8BOM)) {
		start = len(utf8BOM)
	}
	nl := "\n"
	if bytes.Contains(doc, []byte("\r\n")) {
		nl = "\r\n"
	}
	text, at := key+" = "+value+nl, max(f.insert, start)
	if f.insert < 0 {
		text, at = "["+table+"]"+nl+text, len(doc)
		if at > start {
			text = nl + text
		}
	}
	if at > start && doc[at-1] != '\n' {
		text = nl + text
	}
	return splice(doc, at, at, text), nil
}

// getTOML returns the value of key in the table as text: a string without
// its quotes, or a number as written. It returns false when there is none.
func getTOML(doc []byte, table, key string) (string, bool) {
	v, ok := rawTOML(doc, table, key)
	if !ok {
		return "", false
	}
	if v[0] == '"' || v[0] == '\'' {
		return tomlText(v)
	}
	return v, true
}

// rawTOML returns the text of the value of key in the table as the file
// holds it. It returns false when there is none, and when the document is
// one in which setTOML would not find the key safely. A string over more
// than one line elsewhere in the document does not stop it.
func rawTOML(doc []byte, table, key string) (string, bool) {
	entries, err := readTOML(doc)
	if err != nil {
		return "", false
	}
	f, err := findTOML(entries, table, key)
	if err != nil || f.key == nil || !f.key.scalar || f.key.long {
		return "", false
	}
	return string(doc[f.key.start:f.key.end]), true
}
