package integrations

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// tomlHeader matches a table header line, [a.b] or [[a.b]], with an
	// optional comment.
	tomlHeader = regexp.MustCompile(`^\[\[?\s*([A-Za-z0-9_\-."' ]+?)\s*\]\]?\s*(#.*)?$`)
	// tomlKeyLine matches the start of a line key = value, up to the =.
	tomlKeyLine = regexp.MustCompile(`^\s*([A-Za-z0-9_\-]+|"[^"\\]*")\s*=`)
	// tomlDottedKey matches a key line whose key may hold dots. It captures
	// the key and the text after the =.
	tomlDottedKey = regexp.MustCompile(`^\s*((?:[A-Za-z0-9_\-]+|"[^"\\]*"|'[^']*')(?:\s*\.\s*(?:[A-Za-z0-9_\-]+|"[^"\\]*"|'[^']*'))*)\s*=(.*)$`)
)

// errTableConflict returns the error for a table that the file defines in
// another form than a plain header.
func errTableConflict(table string) error {
	return fmt.Errorf("the table %s is defined in a form that Spork does not change: a header twice, an array of tables, a dotted key or an inline table", table)
}

// tableConflict reports a second definition of table: its header twice, an
// array of tables with its name, a dotted key or an inline table outside
// the table that holds a part of it. A key in a table under the table is
// not checked here.
func tableConflict(doc []byte, table string) error {
	want := strings.Split(table, ".")
	var ctx []string
	headers := 0
	for _, raw := range splitKeep(string(doc)) {
		line := strings.TrimRight(raw, "\r\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			m := tomlHeader.FindStringSubmatch(trimmed)
			if m == nil {
				// setTOML reports a header that it cannot read.
				continue
			}
			name := tableName(m[1])
			if name == table {
				if strings.HasPrefix(trimmed, "[[") {
					return errTableConflict(table)
				}
				headers++
				if headers > 1 {
					return errTableConflict(table)
				}
			}
			ctx = strings.Split(name, ".")
			continue
		}
		m := tomlDottedKey.FindStringSubmatch(line)
		if m == nil || hasPrefixParts(ctx, want) {
			continue
		}
		full := append(append([]string{}, ctx...), strings.Split(tableName(m[1]), ".")...)
		value := strings.TrimSpace(m[2])
		if hasPrefixParts(full, want) || (strings.HasPrefix(value, "{") && hasPrefixParts(want, full)) {
			return errTableConflict(table)
		}
	}
	return nil
}

// hasPrefixParts reports whether a starts with every part of b.
func hasPrefixParts(a, b []string) bool {
	return len(a) >= len(b) && slices.Equal(a[:len(b)], b)
}

// setTOML returns doc with key set to value, which is TOML text, in the
// table ("" for the top level). It changes the value on the line of the
// key, keeping the comment after it, or inserts one line after the last
// key line of the table, or appends the table at the end. Every other line
// stays. It refuses a file with a string over more than one line, a line
// that starts with [ and is no table header it can read, and a value to
// replace that is an array or an inline table.
func setTOML(doc []byte, table, key, value string) ([]byte, error) {
	if bytes.Contains(doc, []byte(`"""`)) || bytes.Contains(doc, []byte(`'''`)) {
		return nil, errors.New("the file has a string of more than one line, which Spork does not change")
	}
	if table != "" {
		if err := tableConflict(doc, table); err != nil {
			return nil, err
		}
	}
	nl := "\n"
	if bytes.Contains(doc, []byte("\r\n")) {
		nl = "\r\n"
	}
	lines := splitKeep(string(doc))
	inTarget := table == ""
	found := table == ""
	last := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			m := tomlHeader.FindStringSubmatch(trimmed)
			if m == nil {
				return nil, fmt.Errorf("line %d is not a table header that Spork can read", i+1)
			}
			inTarget = false
			if !found && !strings.HasPrefix(trimmed, "[[") && tableName(m[1]) == table {
				found, inTarget, last = true, true, i
			}
			continue
		}
		if !inTarget {
			continue
		}
		if m := tomlKeyLine.FindStringSubmatch(line); m != nil && strings.Trim(m[1], `"`) == key {
			start, end, ok := scalarSpan(line, len(m[0]))
			if !ok {
				return nil, fmt.Errorf("line %d holds a value that Spork does not change", i+1)
			}
			lines[i] = line[:start] + value + line[end:]
			return []byte(strings.Join(lines, "")), nil
		}
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			last = i
		}
	}
	entry := key + " = " + value + nl
	if !found {
		text := string(doc)
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += nl
		}
		if text != "" {
			text += nl
		}
		return []byte(text + "[" + table + "]" + nl + entry), nil
	}
	if last >= 0 && !strings.HasSuffix(lines[last], "\n") {
		lines[last] += nl
	}
	lines = slices.Insert(lines, last+1, entry)
	return []byte(strings.Join(lines, "")), nil
}

// getTOML returns the value of key in the table as text: a string without
// its quotes, or a number as written. It returns false when there is none.
func getTOML(doc []byte, table, key string) (string, bool) {
	v, ok := rawTOML(doc, table, key)
	if !ok {
		return "", false
	}
	switch v[0] {
	case '"':
		s, err := strconv.Unquote(v)
		return s, err == nil
	case '\'':
		return v[1 : len(v)-1], true
	}
	return v, true
}

// rawTOML returns the text of the value of key in the table as the file
// holds it, and false when there is none.
func rawTOML(doc []byte, table, key string) (string, bool) {
	inTarget := table == ""
	for _, line := range splitKeep(string(doc)) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			m := tomlHeader.FindStringSubmatch(trimmed)
			inTarget = m != nil && !strings.HasPrefix(trimmed, "[[") && tableName(m[1]) == table
			continue
		}
		if !inTarget {
			continue
		}
		m := tomlKeyLine.FindStringSubmatch(line)
		if m == nil || strings.Trim(m[1], `"`) != key {
			continue
		}
		start, end, ok := scalarSpan(line, len(m[0]))
		if !ok {
			return "", false
		}
		return line[start:end], true
	}
	return "", false
}

// scalarSpan returns where the value on a key line starts and ends. from
// is the index after the =. It refuses an array, an inline table and an
// unfinished string.
func scalarSpan(line string, from int) (start, end int, ok bool) {
	i := from
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return 0, 0, false
	}
	start = i
	switch line[i] {
	case '"':
		for i++; i < len(line); i++ {
			if line[i] == '\\' {
				i++
				continue
			}
			if line[i] == '"' {
				return start, i + 1, true
			}
		}
		return 0, 0, false
	case '\'':
		j := strings.IndexByte(line[i+1:], '\'')
		if j < 0 {
			return 0, 0, false
		}
		return start, i + 2 + j, true
	case '[', '{', '\r', '\n', '#':
		return 0, 0, false
	}
	end = len(strings.TrimRight(line, "\r\n"))
	if h := strings.IndexByte(line[start:end], '#'); h >= 0 {
		end = start + h
	}
	end = start + len(strings.TrimRight(line[start:end], " \t"))
	return start, end, end > start
}

// tableName returns the name of a header without spaces and quotes around
// its parts.
func tableName(raw string) string {
	parts := strings.Split(raw, ".")
	for i, p := range parts {
		parts[i] = strings.Trim(strings.TrimSpace(p), `"'`)
	}
	return strings.Join(parts, ".")
}

// splitKeep splits s into lines, each with its line ending.
func splitKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}
