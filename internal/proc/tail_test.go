package proc

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeLog makes a log file with the given content in a folder of the test.
func writeLog(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "engine.log")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTailGivesTheLastLines(t *testing.T) {
	tests := []struct {
		name    string
		content string
		n       int
		want    []string
	}{
		{"an empty file", "", 5, []string{}},
		{"fewer lines than asked for", "one\ntwo\n", 5, []string{"one", "two"}},
		{"as many lines as asked for", "one\ntwo\n", 2, []string{"one", "two"}},
		{"more lines than asked for", "one\ntwo\nthree\n", 2, []string{"two", "three"}},
		{"the last line has no end yet", "one\ntwo\nthr", 2, []string{"two", "thr"}},
		{"one line of many", "one\ntwo\nthree\n", 1, []string{"three"}},
		{"carriage return and newline ends", "one\r\ntwo\r\nthree\r\n", 2, []string{"two", "three"}},
		{"carriage return ends", "one\rtwo\rthree\r", 2, []string{"two", "three"}},
		{"a progress display", "start\n10%\r50%\r100%\r\ndone\n", 3, []string{"50%", "100%", "done"}},
		{"empty lines count", "one\n\n\n", 2, []string{"", ""}},
		{"empty lines with both ends", "one\r\n\r\ntwo", 2, []string{"", "two"}},
		{"a newline before a carriage return", "one\n\rtwo\n", 2, []string{"", "two"}},
		{"only line ends", "\n\n\n", 2, []string{"", ""}},
		{"one line end", "\r\n", 3, []string{""}},
		{"bytes that are not UTF-8", "ok\ncaf\xe9\n", 1, []string{"caf\uFFFD"}},
		{"as many lines as a number can say", "one\ntwo\n", math.MaxInt, []string{"one", "two"}},
		{"no lines asked for", "one\ntwo\n", 0, nil},
		{"a negative number of lines", "one\ntwo\n", -3, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Tail(writeLog(t, tt.content), tt.n)
			if err != nil {
				t.Fatalf("Tail: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Tail = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTailOfAMissingFile(t *testing.T) {
	_, err := Tail(filepath.Join(t.TempDir(), "no-such.log"), 10)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Tail: error = %v, want it to wrap fs.ErrNotExist", err)
	}
}

// randomLog returns a log with lines of random length and with all three
// kinds of line end, of about the given size.
func randomLog(rng *rand.Rand, size int) string {
	ends := []string{"\n", "\n", "\r\n", "\r\n", "\r"}
	var b strings.Builder
	for n := 0; b.Len() < size; n++ {
		fmt.Fprintf(&b, "line %d ", n)
		b.WriteString(strings.Repeat("\u00b7", rng.IntN(60)))
		b.WriteString(ends[rng.IntN(len(ends))])
		// Now and then an empty line, or a pair of them.
		for rng.IntN(10) == 0 {
			b.WriteString(ends[rng.IntN(len(ends))])
		}
	}
	return b.String()
}

// Tail reads the file backwards in blocks. A line end can lie on the border
// of two blocks, also between its carriage return and its newline. The lines
// must be the same as those of a read from the start of the file.
func TestTailAgreesWithAReadOfTheWholeFile(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 2026))
	for round := range 12 {
		// The sizes move the block borders over the content.
		content := randomLog(rng, 2*readBlock+round*997)
		if round%3 == 0 {
			// The last line has no end.
			content += "open line"
		}
		path := writeLog(t, content)
		all := splitAll(content)

		for _, n := range []int{1, 2, 3, 10, 257, len(all) - 1, len(all), len(all) + 1} {
			got, err := Tail(path, n)
			if err != nil {
				t.Fatalf("round %d: Tail(%d): %v", round, n, err)
			}
			want := all[max(0, len(all)-n):]
			if !slices.Equal(got, want) {
				t.Fatalf("round %d: Tail(%d) gave %d lines that differ from the last %d of the file.\nfirst got:  %q\nfirst want: %q",
					round, n, len(got), len(want), got[:min(len(got), 3)], want[:min(len(want), 3)])
			}
		}
	}
}

// endless is a file of the given size that holds one byte value and no line
// end. It counts the bytes that are read from it.
type endless struct {
	size  int64
	value byte
	read  int64
}

func (e *endless) ReadAt(p []byte, off int64) (int, error) {
	if off >= e.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), e.size-off))
	for i := range n {
		p[i] = e.value
	}
	e.read += int64(n)
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestTailReadsOnlyTheEndOfAFileWithoutLineEnds(t *testing.T) {
	const n = 3
	file := &endless{size: 1 << 40, value: 'x'}
	last := &lastLines{limit: n}
	lines := &splitter{emit: last.add}

	if err := readTail(file, file.size, n, lines); err != nil {
		t.Fatalf("readTail: %v", err)
	}
	lines.flush()

	got := last.list()
	if len(got) != n {
		t.Fatalf("got %d lines, want %d pieces of the endless line", len(got), n)
	}
	for i, line := range got {
		if len(line) > maxLineBytes {
			t.Errorf("piece %d has %d bytes, more than the limit of %d", i, len(line), maxLineBytes)
		}
	}
	// Once to find the start and once to read the lines.
	if limit := int64(2*n+2) * (maxLineBytes + 2); file.read > limit {
		t.Errorf("Tail read %d bytes of the file, want at most %d", file.read, limit)
	}
}

func TestTailStopsAtTheLinesItNeeds(t *testing.T) {
	// A large file of short lines: the search must end after a few blocks.
	line := "a line of the log\n"
	content := strings.Repeat(line, (40*readBlock)/len(line))
	reader := &countingReader{src: strings.NewReader(content)}
	last := &lastLines{limit: 5}
	lines := &splitter{emit: last.add}

	if err := readTail(reader, int64(len(content)), 5, lines); err != nil {
		t.Fatalf("readTail: %v", err)
	}
	if got := last.list(); len(got) != 5 || got[4] != "a line of the log" {
		t.Errorf("lines = %q, want five times the line", got)
	}
	if limit := int64(3 * readBlock); reader.read > limit {
		t.Errorf("Tail read %d bytes of a file of %d, want at most %d", reader.read, len(content), limit)
	}
}

// countingReader counts the bytes that are read from src.
type countingReader struct {
	src  io.ReaderAt
	read int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.src.ReadAt(p, off)
	c.read += int64(n)
	return n, err
}

func TestTailOfAFileThatGotShorter(t *testing.T) {
	// The size was read, and then the file was cut. The read must end and
	// not fail.
	content := "one\ntwo\nthree\n"
	last := &lastLines{limit: 10}
	lines := &splitter{emit: last.add}
	if err := readTail(strings.NewReader(content), int64(len(content))+500, 10, lines); err != nil {
		t.Fatalf("readTail: %v", err)
	}
	lines.flush()
	if got, want := last.list(), []string{"one", "two", "three"}; !slices.Equal(got, want) {
		t.Errorf("lines = %q, want %q", got, want)
	}
}
