package proc

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

const (
	// maxLineBytes is the longest line that the log readers give out. A
	// longer line is cut into pieces of at most this size, so that a log
	// without line ends cannot take all the memory.
	maxLineBytes = 64 << 10
	// readBlock is the size of one read from a log file.
	readBlock = 32 << 10
)

// splitter cuts a stream of log bytes into lines. A line ends at "\n", at
// "\r", or at "\r\n". A progress display ends its lines with "\r" alone, and
// each of its states must come out as a line.
type splitter struct {
	// emit gets each line, without its line end.
	emit func(line string)
	// open holds the bytes of the line that has no end yet.
	open []byte
	// afterCR is set when the last byte was "\r". A "\n" that comes next is
	// the second half of the same line end.
	afterCR bool
}

// write takes the next bytes of the stream.
func (s *splitter) write(p []byte) {
	for len(p) > 0 {
		if s.afterCR {
			s.afterCR = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		end := bytes.IndexAny(p, "\r\n")
		if end < 0 {
			s.add(p)
			return
		}
		s.add(p[:end])
		s.line()
		s.afterCR = p[end] == '\r'
		p = p[end+1:]
	}
}

// add puts bytes on the open line, and cuts the line when it is too long.
func (s *splitter) add(p []byte) {
	s.open = append(s.open, p...)
	for len(s.open) > maxLineBytes {
		cut := runeBoundary(s.open, maxLineBytes)
		s.emit(text(s.open[:cut]))
		s.open = append(s.open[:0], s.open[cut:]...)
	}
}

// line gives out the open line, also when it is empty, and starts a new one.
func (s *splitter) line() {
	s.emit(text(s.open))
	s.open = s.open[:0]
}

// flush gives out the open line when it holds bytes. It is for the place
// where a stream ends without a line end.
func (s *splitter) flush() {
	if len(s.open) > 0 {
		s.line()
	}
	s.afterCR = false
}

// runeBoundary returns the place at or just before limit where b can be cut
// without a cut through a UTF-8 sequence. limit must be less than len(b).
func runeBoundary(b []byte, limit int) int {
	for cut := limit; cut > limit-utf8.UTFMax && cut > 0; cut-- {
		if utf8.RuneStart(b[cut]) {
			return cut
		}
	}
	// These bytes are not UTF-8. Any place is as good as another.
	return limit
}

// text makes a string of the bytes of a line. Bytes that are not UTF-8
// become the replacement character, so that a log in another encoding is
// still shown and never fails a reader.
func text(b []byte) string {
	return strings.ToValidUTF8(string(b), string(utf8.RuneError))
}

// lastLines keeps the newest lines it gets, up to a fixed number.
type lastLines struct {
	// limit is the number of lines to keep. It is at least 1.
	limit int
	lines []string
	// oldest is the place of the oldest line once limit lines are held.
	oldest int
}

func (l *lastLines) add(line string) {
	if len(l.lines) < l.limit {
		l.lines = append(l.lines, line)
		return
	}
	l.lines[l.oldest] = line
	l.oldest = (l.oldest + 1) % l.limit
}

// list returns the kept lines, oldest first.
func (l *lastLines) list() []string {
	out := make([]string, 0, len(l.lines))
	out = append(out, l.lines[l.oldest:]...)
	return append(out, l.lines[:l.oldest]...)
}
