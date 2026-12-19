package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// Tail returns the last n lines of the log file at path, oldest first.
//
// A line ends at "\n", at "\r", or at "\r\n". The last line counts also when
// it has no line end yet. A line longer than 64 KiB counts as several lines.
// Bytes that are not UTF-8 become the replacement character.
//
// Tail reads the file from its end, so its memory use depends on n and not
// on the size of the file.
func Tail(path string, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read the end of the log: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("read the end of the log: %w", err)
	}

	last := &lastLines{limit: n}
	lines := &splitter{emit: last.add}
	if err := readTail(file, info.Size(), n, lines); err != nil {
		return nil, fmt.Errorf("read the end of the log %s: %w", path, err)
	}
	lines.flush()
	return last.list(), nil
}

// readTail gives the splitter the part of the file that holds its last n
// lines. size is the size of the file. The line that is open at the end of
// the file stays open in the splitter.
func readTail(file io.ReaderAt, size int64, n int, lines *splitter) error {
	start, err := tailStart(file, size, n)
	if err != nil {
		return err
	}
	buf := make([]byte, readBlock)
	for start < size {
		want := min(int64(len(buf)), size-start)
		got, err := file.ReadAt(buf[:want], start)
		lines.write(buf[:got])
		start += int64(got)
		if errors.Is(err, io.EOF) {
			// The file got shorter since its size was read.
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// tailStart returns the place in the file where its last n lines start. It
// reads the file backwards and counts line ends.
func tailStart(file io.ReaderAt, size int64, n int) (int64, error) {
	if size <= 0 {
		return 0, nil
	}
	if n <= 0 {
		return size, nil
	}
	// A line longer than maxLineBytes counts as several lines, so the last
	// n lines never start before this place. The limit also bounds the
	// search in a file that has no line ends at all.
	const longestLine int64 = maxLineBytes + 2 // the line and "\r\n"
	var limit int64
	if int64(n) < size/longestLine {
		limit = size - int64(n)*longestLine
	}

	// A line end as the very last bytes closes the last line. It starts no
	// new line, so one more line end must be found.
	need := uint64(n)
	var last [1]byte
	if _, err := file.ReadAt(last[:], size-1); err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	if last[0] == '\n' || last[0] == '\r' {
		need++
	}

	buf := make([]byte, readBlock)
	var ends uint64
	// nextIsLF is set when the byte after the current one is "\n".
	nextIsLF := false
	for pos := size; pos > limit; {
		length := min(int64(len(buf)), pos-limit)
		pos -= length
		got, err := file.ReadAt(buf[:length], pos)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		for i := got - 1; i >= 0; i-- {
			b := buf[i]
			// "\r\n" is one line end, and its "\n" is counted already.
			isEnd := b == '\n' || (b == '\r' && !nextIsLF)
			nextIsLF = b == '\n'
			if !isEnd {
				continue
			}
			ends++
			if ends == need {
				return pos + int64(i) + 1, nil
			}
		}
	}
	return limit, nil
}
