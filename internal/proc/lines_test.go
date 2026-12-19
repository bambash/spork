package proc

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// splitAll returns the lines of a stream that is given to a splitter in the
// given pieces and then ends.
func splitAll(pieces ...string) []string {
	var lines []string
	s := splitter{emit: func(line string) { lines = append(lines, line) }}
	for _, piece := range pieces {
		s.write([]byte(piece))
	}
	s.flush()
	return lines
}

var splitTests = []struct {
	name string
	in   string
	want []string
}{
	{"nothing", "", nil},
	{"newline ends", "one\ntwo\n", []string{"one", "two"}},
	{"carriage return and newline ends", "one\r\ntwo\r\n", []string{"one", "two"}},
	{"carriage return ends", "one\rtwo\r", []string{"one", "two"}},
	{"a last line without an end", "one\ntwo", []string{"one", "two"}},
	{"empty lines", "one\n\n\ntwo\n", []string{"one", "", "", "two"}},
	{"empty lines with carriage returns", "one\r\r\rtwo\r", []string{"one", "", "", "two"}},
	{"empty lines with both", "one\r\n\r\ntwo\r\n", []string{"one", "", "two"}},
	{"a newline before a carriage return is two ends", "one\n\rtwo\n", []string{"one", "", "two"}},
	{"only a line end", "\r\n", []string{""}},
	{
		"a progress display",
		"loading 10%\rloading 55%\rloading 100%\r\nready\n",
		[]string{"loading 10%", "loading 55%", "loading 100%", "ready"},
	},
	{"all three ends", "a\rb\nc\r\nd", []string{"a", "b", "c", "d"}},
	{"characters of several bytes", "caf\u00e9 \u2713\n\u65e5\u672c\u8a9e\r", []string{"caf\u00e9 \u2713", "\u65e5\u672c\u8a9e"}},
	{"a byte that is not UTF-8", "caf\xe9\n", []string{"caf\uFFFD"}},
	{"a run of bytes that are not UTF-8", "a\xff\xfe\xfdb\n", []string{"a\uFFFDb"}},
	{"a cut-off UTF-8 sequence at the end of a line", "half \xe6\x97\nnext\n", []string{"half \uFFFD", "next"}},
	{"a NUL byte stays", "a\x00b\n", []string{"a\x00b"}},
}

func TestSplitterCutsLines(t *testing.T) {
	for _, tt := range splitTests {
		t.Run(tt.name, func(t *testing.T) {
			if got := splitAll(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("lines = %q, want %q", got, tt.want)
			}
		})
	}
}

// The lines must not depend on how the stream is cut into reads. A read can
// end between a carriage return and its newline, and inside a character.
func TestSplitterGivesTheSameLinesForEveryCutOfTheStream(t *testing.T) {
	for _, tt := range splitTests {
		t.Run(tt.name, func(t *testing.T) {
			for cut := 0; cut <= len(tt.in); cut++ {
				if got := splitAll(tt.in[:cut], tt.in[cut:]); !slices.Equal(got, tt.want) {
					t.Errorf("cut at byte %d: lines = %q, want %q", cut, got, tt.want)
				}
			}
			bytewise := make([]string, len(tt.in))
			for i := range len(tt.in) {
				bytewise[i] = tt.in[i : i+1]
			}
			if got := splitAll(bytewise...); !slices.Equal(got, tt.want) {
				t.Errorf("one byte at a time: lines = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSplitterHoldsTheOpenLineUntilItsEnd(t *testing.T) {
	var lines []string
	s := splitter{emit: func(line string) { lines = append(lines, line) }}

	s.write([]byte("first\nsec"))
	if want := []string{"first"}; !slices.Equal(lines, want) {
		t.Fatalf("after the first write: lines = %q, want %q", lines, want)
	}
	s.write([]byte("ond"))
	if len(lines) != 1 {
		t.Fatalf("a line came out before its end: %q", lines)
	}
	s.write([]byte("\r"))
	if want := []string{"first", "second"}; !slices.Equal(lines, want) {
		t.Fatalf("after the carriage return: lines = %q, want %q", lines, want)
	}
	// The newline that completes the line end gives no empty line.
	s.write([]byte("\nthird"))
	s.flush()
	if want := []string{"first", "second", "third"}; !slices.Equal(lines, want) {
		t.Errorf("at the end: lines = %q, want %q", lines, want)
	}
	// A flush with nothing open gives nothing.
	s.flush()
	if len(lines) != 3 {
		t.Errorf("a second flush gave a line: %q", lines)
	}
}

func TestSplitterCutsALineThatIsTooLong(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{"one-byte characters", strings.Repeat("x", 2*maxLineBytes+maxLineBytes/3)},
		// The limit falls into the middle of a character of two bytes.
		{"two-byte characters", "a" + strings.Repeat("\u00e9", maxLineBytes)},
		{"three-byte characters", "ab" + strings.Repeat("\u65e5", maxLineBytes/2)},
		{"four-byte characters", "abc" + strings.Repeat("\U0001F9EA", maxLineBytes/2)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The stream comes in reads of an odd size.
			var pieces []string
			stream := tt.line + "\nshort\n"
			for len(stream) > 0 {
				n := min(len(stream), 4099)
				pieces = append(pieces, stream[:n])
				stream = stream[n:]
			}
			lines := splitAll(pieces...)

			if len(lines) < 2 || lines[len(lines)-1] != "short" {
				t.Fatalf("got %d lines, want the pieces of the long line and then the short line", len(lines))
			}
			parts := lines[:len(lines)-1]
			if want := (len(tt.line) + maxLineBytes - 1) / maxLineBytes; len(parts) < want || len(parts) > want+1 {
				t.Errorf("the long line came out in %d pieces, want %d or %d", len(parts), want, want+1)
			}
			for i, part := range parts {
				if len(part) > maxLineBytes {
					t.Errorf("piece %d has %d bytes, more than the limit of %d", i, len(part), maxLineBytes)
				}
				if strings.ContainsRune(part, utf8.RuneError) {
					t.Errorf("piece %d holds a replacement character: a character was cut in two", i)
				}
			}
			if strings.Join(parts, "") != tt.line {
				t.Error("the pieces do not add up to the line")
			}
		})
	}
}

func TestSplitterSurvivesALongLineThatIsNotText(t *testing.T) {
	// Bytes that can never start a character.
	junk := strings.Repeat("\x80", 3*maxLineBytes)
	lines := splitAll(junk, "\nafter\n")

	if len(lines) != 4 || lines[3] != "after" {
		t.Fatalf("got %d lines, want three pieces and the line after them", len(lines))
	}
	for i, part := range lines[:3] {
		if part != "\uFFFD" {
			t.Errorf("piece %d = %q, want one replacement character for the run of bytes", i, part)
		}
	}
}

func TestSplitterKeepsItsMemorySmall(t *testing.T) {
	var s splitter
	s.emit = func(string) {}
	block := []byte(strings.Repeat("y", readBlock))
	for range 200 {
		s.write(block)
		if len(s.open) > maxLineBytes {
			t.Fatalf("the open line holds %d bytes, more than the limit of %d", len(s.open), maxLineBytes)
		}
	}
	if limit := 4 * maxLineBytes; cap(s.open) > limit {
		t.Errorf("the buffer of the open line grew to %d bytes, want at most %d", cap(s.open), limit)
	}
}

func TestLastLinesKeepsTheNewest(t *testing.T) {
	tests := []struct {
		limit int
		add   []string
		want  []string
	}{
		{3, nil, []string{}},
		{3, []string{"a"}, []string{"a"}},
		{3, []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{3, []string{"a", "b", "c", "d"}, []string{"b", "c", "d"}},
		{3, []string{"a", "b", "c", "d", "e", "f", "g"}, []string{"e", "f", "g"}},
		{1, []string{"a", "b", "c"}, []string{"c"}},
	}
	for _, tt := range tests {
		last := &lastLines{limit: tt.limit}
		for _, line := range tt.add {
			last.add(line)
		}
		if got := last.list(); !slices.Equal(got, tt.want) {
			t.Errorf("limit %d after %q: list = %q, want %q", tt.limit, tt.add, got, tt.want)
		}
	}
}
