package integrations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// maxJSONDepth limits the nesting that the scanner follows.
const maxJSONDepth = 64

// jsonValue is one value of a document: its bytes are doc[start:end]. An
// object also has its members, in the order of the text.
type jsonValue struct {
	start, end int
	object     bool
	members    []jsonMember
}

// jsonMember is one member of an object.
type jsonMember struct {
	key      string
	keyStart int
	value    *jsonValue
}

// jsonParser reads JSON with comments and trailing commas. It records where
// each value is, so an edit can change those bytes only.
type jsonParser struct {
	b []byte
	i int
}

// parseJSONDoc reads a whole document.
func parseJSONDoc(doc []byte) (*jsonValue, error) {
	if bytes.HasPrefix(doc, []byte(utf8BOM)) {
		return nil, errors.New("line 1 starts with a byte-order mark, which JSON does not allow")
	}
	p := &jsonParser{b: doc}
	if err := p.skip(); err != nil {
		return nil, err
	}
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.i != len(p.b) {
		return nil, p.fail("text after the end of the document")
	}
	return v, nil
}

// lineAt returns the number of the line that holds the byte at, from 1.
func lineAt(doc []byte, at int) int {
	return 1 + bytes.Count(doc[:min(at, len(doc))], []byte("\n"))
}

func (p *jsonParser) fail(what string) error {
	return fmt.Errorf("line %d: %s", lineAt(p.b, p.i), what)
}

// skip passes white space and comments.
func (p *jsonParser) skip() error {
	for p.i < len(p.b) {
		c := p.b[p.i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case c == '/' && p.i+1 < len(p.b) && p.b[p.i+1] == '/':
			for p.i < len(p.b) && p.b[p.i] != '\n' {
				p.i++
			}
		case c == '/' && p.i+1 < len(p.b) && p.b[p.i+1] == '*':
			end := bytes.Index(p.b[p.i+2:], []byte("*/"))
			if end < 0 {
				return p.fail("a comment does not end")
			}
			p.i += 2 + end + 2
		default:
			return nil
		}
	}
	return nil
}

func (p *jsonParser) value(depth int) (*jsonValue, error) {
	if depth > maxJSONDepth {
		return nil, p.fail("the document is nested too deeply")
	}
	if p.i >= len(p.b) {
		return nil, p.fail("a value is missing")
	}
	start := p.i
	switch p.b[p.i] {
	case '{':
		return p.object(depth)
	case '[':
		p.i++
		for {
			if err := p.skip(); err != nil {
				return nil, err
			}
			if p.i < len(p.b) && p.b[p.i] == ']' {
				p.i++
				return &jsonValue{start: start, end: p.i}, nil
			}
			if _, err := p.value(depth + 1); err != nil {
				return nil, err
			}
			if err := p.skip(); err != nil {
				return nil, err
			}
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == ']' {
				p.i++
				return &jsonValue{start: start, end: p.i}, nil
			}
			return nil, p.fail("expected , or ]")
		}
	case '"':
		if _, err := p.str(); err != nil {
			return nil, err
		}
		return &jsonValue{start: start, end: p.i}, nil
	}
	for p.i < len(p.b) && !strings.ContainsRune(" \t\r\n,]}/", rune(p.b[p.i])) {
		p.i++
	}
	if p.i == start || !json.Valid(p.b[start:p.i]) {
		return nil, p.fail("a value is not JSON")
	}
	return &jsonValue{start: start, end: p.i}, nil
}

// str reads the string at p.i and returns its text.
func (p *jsonParser) str() (string, error) {
	start := p.i
	p.i++
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case '\\':
			p.i += 2
		case '"':
			p.i++
			var s string
			if err := json.Unmarshal(p.b[start:p.i], &s); err != nil {
				p.i = start
				return "", p.fail("a string is not JSON")
			}
			return s, nil
		default:
			p.i++
		}
	}
	p.i = start
	return "", p.fail("a string does not end")
}

func (p *jsonParser) object(depth int) (*jsonValue, error) {
	v := &jsonValue{start: p.i, object: true}
	p.i++
	for {
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i < len(p.b) && p.b[p.i] == '}' {
			p.i++
			v.end = p.i
			return v, nil
		}
		if p.i >= len(p.b) || p.b[p.i] != '"' {
			return nil, p.fail("expected a key or }")
		}
		keyStart := p.i
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i >= len(p.b) || p.b[p.i] != ':' {
			return nil, p.fail("expected :")
		}
		p.i++
		if err := p.skip(); err != nil {
			return nil, err
		}
		val, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v.members = append(v.members, jsonMember{key: key, keyStart: keyStart, value: val})
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i < len(p.b) && p.b[p.i] == ',' {
			p.i++
			continue
		}
		if p.i < len(p.b) && p.b[p.i] == '}' {
			p.i++
			v.end = p.i
			return v, nil
		}
		return nil, p.fail("expected , or }")
	}
}

// lastMember returns the last member of obj with the key, or nil. Most
// readers take the last of two members with one key.
func lastMember(obj *jsonValue, key string) *jsonMember {
	for i := len(obj.members) - 1; i >= 0; i-- {
		if obj.members[i].key == key {
			return &obj.members[i]
		}
	}
	return nil
}

// setJSON returns doc with the value at path set to value, which is JSON
// text. It changes the bytes of that one value, or inserts one member;
// every other byte stays. Objects on the path that are missing are made.
// A blank doc counts as an empty object. The top value must be an object.
func setJSON(doc []byte, path []string, value string) ([]byte, error) {
	if len(path) == 0 {
		return nil, errors.New("set a JSON value: the path is empty")
	}
	if len(bytes.TrimSpace(doc)) == 0 {
		return []byte(nestJSON(path, value, "", "  ") + "\n"), nil
	}
	root, err := parseJSONDoc(doc)
	if err != nil {
		return nil, err
	}
	if !root.object {
		return nil, errors.New("set a JSON value: the file does not hold a JSON object")
	}
	unit := indentUnit(doc, root)
	obj := root
	for depth, key := range path {
		m := lastMember(obj, key)
		if m == nil {
			val := nestJSON(path[depth+1:], value, lineIndent(doc, obj.start)+unit, unit)
			return insertMember(doc, obj, key, val, unit), nil
		}
		if depth == len(path)-1 {
			return splice(doc, m.value.start, m.value.end, value), nil
		}
		if !m.value.object {
			return nil, fmt.Errorf("line %d: %q is not an object", lineAt(doc, m.value.start), key)
		}
		obj = m.value
	}
	return doc, nil
}

// rawJSON returns the text of the value at path as the file holds it, and
// false when there is none.
func rawJSON(doc []byte, path []string) (string, bool) {
	root, err := parseJSONDoc(doc)
	if err != nil || !root.object {
		return "", false
	}
	v := root
	for _, key := range path {
		if !v.object {
			return "", false
		}
		m := lastMember(v, key)
		if m == nil {
			return "", false
		}
		v = m.value
	}
	return string(doc[v.start:v.end]), true
}

// getJSON returns the string at path, and false when there is none.
func getJSON(doc []byte, path []string) (string, bool) {
	raw, ok := rawJSON(doc, path)
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) != nil {
		return "", false
	}
	return s, true
}

// nestJSON returns value inside objects for the keys of rest. indent is
// the indent of the line that holds the first key's member.
func nestJSON(rest []string, value, indent, unit string) string {
	if len(rest) == 0 {
		return value
	}
	return "{\n" + indent + unit + JSONString(rest[0]) + ": " +
		nestJSON(rest[1:], value, indent+unit, unit) + "\n" + indent + "}"
}

// insertMember adds the member key: val at the end of obj, in the style of
// the members around it.
func insertMember(doc []byte, obj *jsonValue, key, val, unit string) []byte {
	member := JSONString(key) + ": " + val
	closeAt := obj.end - 1
	if len(obj.members) == 0 {
		indent := lineIndent(doc, obj.start) + unit
		if len(bytes.TrimSpace(doc[obj.start+1:closeAt])) == 0 {
			return splice(doc, obj.start, obj.end, "{\n"+indent+member+"\n"+lineIndent(doc, obj.start)+"}")
		}
		// The object holds comments only: put the member first.
		return splice(doc, obj.start+1, obj.start+1, "\n"+indent+member)
	}
	last := obj.members[len(obj.members)-1]
	comma := commaAfter(doc, last.value.end, closeAt)
	lineStart := bytes.LastIndexByte(doc[:closeAt], '\n') + 1
	if lineStart > last.value.end && len(bytes.TrimSpace(doc[lineStart:closeAt])) == 0 {
		// The } has its own line: add a line before it. Splice the later
		// position first, so the earlier offset stays right.
		out := splice(doc, lineStart, lineStart, lineIndent(doc, last.keyStart)+member+"\n")
		if comma < 0 {
			out = splice(out, last.value.end, last.value.end, ",")
		}
		return out
	}
	if comma >= 0 {
		return splice(doc, comma+1, comma+1, " "+member+",")
	}
	return splice(doc, last.value.end, last.value.end, ", "+member)
}

// commaAfter returns the index of a comma between from and to, after white
// space and comments only, or -1.
func commaAfter(doc []byte, from, to int) int {
	p := &jsonParser{b: doc[:to], i: from}
	if p.skip() != nil || p.i >= to || doc[p.i] != ',' {
		return -1
	}
	return p.i
}

// lineIndent returns the white space at the start of the line that holds
// pos.
func lineIndent(doc []byte, pos int) string {
	start := bytes.LastIndexByte(doc[:pos], '\n') + 1
	end := start
	for end < pos && (doc[end] == ' ' || doc[end] == '\t') {
		end++
	}
	return string(doc[start:end])
}

// indentUnit returns the indent of one level: the indent of the first
// member of the top object when it has its own line, and two spaces
// otherwise.
func indentUnit(doc []byte, root *jsonValue) string {
	if len(root.members) > 0 {
		first := root.members[0].keyStart
		if bytes.IndexByte(doc[root.start:first], '\n') >= 0 {
			if ind := lineIndent(doc, first); ind != "" {
				return ind
			}
		}
	}
	return "  "
}

// splice returns doc with doc[from:to] replaced by text.
func splice(doc []byte, from, to int, text string) []byte {
	out := make([]byte, 0, len(doc)-(to-from)+len(text))
	out = append(out, doc[:from]...)
	out = append(out, text...)
	return append(out, doc[to:]...)
}
