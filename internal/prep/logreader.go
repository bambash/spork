package prep

import (
	"io"
	"os"
	"strings"
)

const (
	// readBlock is the most bytes that one read takes from the converter log.
	readBlock = 32 << 10
	// maxLogLine is the most bytes that one line keeps. The rest of a longer line
	// is dropped up to its end.
	maxLogLine = 64 << 10
)

// logReader reads the lines that a process writes to its log file. It keeps its
// position between reads, and the part of a line that has no end yet.
//
// It is not proc.Follow, because Follow can stop before the last lines of a process
// are read. Its limits are the limits of Follow: a read takes at most readBlock
// bytes, a line keeps at most maxLogLine bytes, and a file that became shorter is
// read again from its start.
type logReader struct {
	path     string
	off      int64
	line     []byte // the open line, at most maxLogLine bytes
	dropping bool   // the open line is over the limit: drop bytes up to its end
	afterCR  bool   // the last byte was a carriage return: skip a following "\n"
	buf      []byte
}

// read emits the complete lines that were written since the last read. A missing
// file is not an error: the process may not have written yet.
//
// One pass reads up to the size that Stat gave at its start. A writer that never
// stops cannot hold the pass; the rest is read on the next tick.
func (r *logReader) read(emit func(string)) {
	f, err := os.Open(r.path)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return
	}
	size := st.Size()
	if size < r.off {
		// The file was truncated or replaced by a shorter one.
		r.off = 0
		r.reset()
	}
	if _, err := f.Seek(r.off, io.SeekStart); err != nil {
		return
	}
	if r.buf == nil {
		r.buf = make([]byte, readBlock)
	}
	for r.off < size {
		want := min(int64(len(r.buf)), size-r.off)
		n, err := f.Read(r.buf[:want])
		if n > 0 {
			r.off += int64(n)
			r.feed(r.buf[:n], emit)
		}
		if err != nil || n == 0 {
			return
		}
	}
}

// flush emits the unfinished last line, if there is one. The process has ended.
func (r *logReader) flush(emit func(string)) {
	if len(r.line) > 0 || r.dropping {
		r.endLine(emit)
	}
	r.afterCR = false
}

// feed splits data into lines. A line ends at "\n", at "\r", or at "\r\n".
func (r *logReader) feed(data []byte, emit func(string)) {
	for _, c := range data {
		if r.afterCR {
			r.afterCR = false
			if c == '\n' {
				continue
			}
		}
		switch c {
		case '\n', '\r':
			r.endLine(emit)
			r.afterCR = c == '\r'
		default:
			if r.dropping {
				continue
			}
			if len(r.line) == maxLogLine {
				r.dropping = true
				continue
			}
			r.line = append(r.line, c)
		}
	}
}

// endLine emits the open line with invalid UTF-8 replaced, and starts a new one.
func (r *logReader) endLine(emit func(string)) {
	emit(strings.ToValidUTF8(string(r.line), "\uFFFD"))
	r.line = r.line[:0]
	r.dropping = false
}

// reset drops the open line and the state of a line end.
func (r *logReader) reset() {
	r.line = r.line[:0]
	r.dropping = false
	r.afterCR = false
}
