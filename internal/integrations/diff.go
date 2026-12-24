package integrations

import (
	"fmt"
	"strings"
)

// diffContext is the number of unchanged lines around a change.
const diffContext = 3

// maxDiffCells limits the table of the line diff. A larger pair of files
// shows as one hunk that removes every old line and adds every new one.
const maxDiffCells = 4_000_000

// diffOp is one line of a diff: ' ' kept, '-' removed, '+' added.
type diffOp struct {
	kind byte
	text string
}

// unifiedDiff returns the change from before to after as a unified diff
// with three lines of context. name is the path in the header. created
// marks a file that does not exist yet.
func unifiedDiff(name string, before, after []byte, created bool) string {
	ops := diffOps(textLines(before), textLines(after))
	var sb strings.Builder
	from := name
	if created {
		from = "/dev/null"
	}
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", from, name)
	i := 0
	for i < len(ops) {
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i == len(ops) {
			break
		}
		start := max(i-diffContext, 0)
		end := i
		for {
			for end < len(ops) && ops[end].kind != ' ' {
				end++
			}
			next := end
			for next < len(ops) && ops[next].kind == ' ' {
				next++
			}
			if next < len(ops) && next-end <= 2*diffContext {
				end = next
				continue
			}
			break
		}
		stop := min(end+diffContext, len(ops))
		oldStart, newStart := 1, 1
		for _, op := range ops[:start] {
			if op.kind != '+' {
				oldStart++
			}
			if op.kind != '-' {
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for _, op := range ops[start:stop] {
			if op.kind != '+' {
				oldCount++
			}
			if op.kind != '-' {
				newCount++
			}
		}
		if oldCount == 0 {
			oldStart--
		}
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, op := range ops[start:stop] {
			sb.WriteByte(op.kind)
			sb.WriteString(op.text)
			sb.WriteByte('\n')
		}
		i = stop
	}
	return sb.String()
}

// diffOps returns the lines of a and b as kept, removed and added lines,
// from a longest common subsequence.
func diffOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	ops := make([]diffOp, 0, n+m)
	if (n+1)*(m+1) > maxDiffCells {
		for _, s := range a {
			ops = append(ops, diffOp{'-', s})
		}
		for _, s := range b {
			ops = append(ops, diffOp{'+', s})
		}
		return ops
	}
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

// textLines splits a text into lines without their endings.
func textLines(b []byte) []string {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// hiddenValue stands in a preview for a value of the file that the apply
// replaces. It is one fixed text, so it shows no part and no length.
const hiddenValue = "********"

// rawValue returns the text that doc holds where e writes its value.
func rawValue(f Format, doc []byte, e Edit) (string, bool) {
	switch f {
	case FormatJSON, FormatJSONC:
		return rawJSON(doc, e.Path)
	case FormatTOML:
		return rawTOML(doc, e.Table, e.Path[0])
	case FormatYAML:
		return rawYAML(doc, e.Path)
	}
	return "", false
}

// previewDiff returns the change that edits make to doc, as a unified diff.
// It never diffs doc itself: any line of it can hold a secret, also a line
// that an edit adds to. Both sides hold only the settings of edits, and a
// value of doc that differs from the new one is hiddenValue (D1651).
func previewDiff(name string, f Format, doc []byte, exists bool, edits []Edit) (string, error) {
	var base []byte
	if f == FormatJSON || f == FormatJSONC {
		// Both sides then share the outer braces.
		base = []byte("{\n}\n")
	}
	var old []Edit
	for _, e := range edits {
		raw, ok := rawValue(f, doc, e)
		if !ok {
			continue
		}
		if raw != e.Value {
			// A JSON string is also a TOML string and a YAML string here.
			e.Value = JSONString(hiddenValue)
		}
		old = append(old, e)
	}
	after, err := applyEdits(f, base, edits)
	if err != nil {
		return "", err
	}
	if !exists {
		return unifiedDiff(name, nil, after, true), nil
	}
	before, err := applyEdits(f, base, old)
	if err != nil {
		return "", err
	}
	return unifiedDiff(name, before, after, false), nil
}
