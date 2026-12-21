package prep

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readLog reads the file once and returns the lines that came out.
func readLog(r *logReader) []string {
	var got []string
	r.read(func(s string) { got = append(got, s) })
	return got
}

// flushLog flushes the reader and returns the line that came out, if any.
func flushLog(r *logReader) []string {
	var got []string
	r.flush(func(s string) { got = append(got, s) })
	return got
}

func TestLogReaderBoundsALongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, strings.Repeat("a", 1<<20))
	r := &logReader{path: path}
	if got := readLog(r); len(got) != 0 {
		t.Fatalf("a line with no end came out early: %d lines", len(got))
	}
	if len(r.line) > maxLogLine {
		t.Errorf("the open line holds %d bytes, the cap is %d", len(r.line), maxLogLine)
	}
	if cap(r.line) > 4*maxLogLine {
		t.Errorf("the open line reserved %d bytes, want at most %d", cap(r.line), 4*maxLogLine)
	}
	got := flushLog(r)
	if len(got) != 1 || len(got[0]) != maxLogLine {
		t.Fatalf("flush gave %d lines, the first of %d bytes; want one line of %d", len(got), len(got[0]), maxLogLine)
	}
}

// TestLogReaderDropsTheRestOfAnOverLongLine: the bytes after the cap are dropped up
// to the end of the line, and the next line comes out whole.
func TestLogReaderDropsTheRestOfAnOverLongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, strings.Repeat("a", maxLogLine)+strings.Repeat("b", 100)+"\nnext\n")
	r := &logReader{path: path}
	got := readLog(r)
	if len(got) != 2 || got[0] != strings.Repeat("a", maxLogLine) || got[1] != "next" {
		t.Errorf("lines = %d, want the capped line then next", len(got))
	}
}

func TestLogReaderReadsEveryLineEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, "a\r\nb\rc\n")
	r := &logReader{path: path}
	got := readLog(r)
	if strings.Join(got, "|") != "a|b|c" {
		t.Errorf("lines = %q, want a, b, c", got)
	}
}

// TestLogReaderSkipsTheLFAfterACRAcrossReads: a "\r\n" split by two reads is one
// line end, not two.
func TestLogReaderSkipsTheLFAfterACRAcrossReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, "a\r")
	r := &logReader{path: path}
	if got := readLog(r); strings.Join(got, "|") != "a" {
		t.Fatalf("first read = %q, want a", got)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\nb\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if got := readLog(r); strings.Join(got, "|") != "b" {
		t.Errorf("second read = %q, want b with no empty line before it", got)
	}
}

func TestLogReaderKeepsAPartialLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, "a\nb")
	r := &logReader{path: path}
	if got := readLog(r); strings.Join(got, "|") != "a" {
		t.Fatalf("read = %q, want a", got)
	}
	if got := flushLog(r); strings.Join(got, "|") != "b" {
		t.Errorf("flush = %q, want the last line b", got)
	}
}

func TestLogReaderReplacesInvalidUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, "ok\xff\n")
	r := &logReader{path: path}
	got := readLog(r)
	if len(got) != 1 || got[0] != "ok\uFFFD" {
		t.Errorf("lines = %q, want the replacement character", got)
	}
}

// TestLogReaderStartsAgainAfterTruncation: a file that became shorter than the
// position of the reader is read again from its start.
func TestLogReaderStartsAgainAfterTruncation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "converter.log")
	writeFile(t, path, "one\ntwo\n")
	r := &logReader{path: path}
	if got := readLog(r); strings.Join(got, "|") != "one|two" {
		t.Fatalf("first read = %q", got)
	}
	writeFile(t, path, "x\n")
	if got := readLog(r); strings.Join(got, "|") != "x" {
		t.Errorf("after truncation = %q, want x", got)
	}
}

func TestLogReaderEmptyAndMissingLogs(t *testing.T) {
	dir := t.TempDir()
	missing := &logReader{path: filepath.Join(dir, "missing.log")}
	if got := readLog(missing); len(got) != 0 {
		t.Errorf("a missing log gave lines: %q", got)
	}
	if got := flushLog(missing); len(got) != 0 {
		t.Errorf("a flush of a missing log gave lines: %q", got)
	}
	empty := filepath.Join(dir, "empty.log")
	writeFile(t, empty, "")
	r := &logReader{path: empty}
	if got := readLog(r); len(got) != 0 {
		t.Errorf("an empty log gave lines: %q", got)
	}
	if got := flushLog(r); len(got) != 0 {
		t.Errorf("a flush of an empty log gave lines: %q", got)
	}
}
