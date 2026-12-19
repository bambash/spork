package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"time"
)

const (
	// defaultFollowPoll is the time between two looks at a followed file.
	defaultFollowPoll = 200 * time.Millisecond
	// followFailures is the number of looks in a row that can fail before
	// Follow gives up. A file that is being replaced or removed can fail a
	// look for a moment.
	followFailures = 25
)

// FollowOptions sets how Follow reads a log file.
type FollowOptions struct {
	// Backlog is the number of complete lines already in the file that
	// Follow gives out before the new ones. Zero or less means only the
	// lines whose end is written after the call.
	Backlog int
	// Poll is the time between two looks at the file. Zero or less means
	// 200 milliseconds.
	Poll time.Duration
}

// Follow gives the lines of the log file at path to emit as they are
// written, until ctx ends. Then it returns nil.
//
// A line ends at "\n", at "\r", or at "\r\n", so each state of a progress
// display is a line. A line comes out when its end is written. A line longer
// than 64 KiB comes out in pieces. Bytes that are not UTF-8 become the
// replacement character.
//
// The file does not have to exist yet. When the file goes away, is emptied,
// or another file takes its place, Follow goes on at the first byte of the new
// content. Follow sees that a file was emptied when the file is shorter at a
// look than it was at the look before.
//
// Follow holds the file open only for the moment of a read, and never while
// emit runs, so it does not keep the file from being renamed or removed on
// Windows. Follow calls emit on the goroutine of the caller, one line at a
// time.
//
// Follow returns an error when it cannot read the file many times in a row.
func Follow(ctx context.Context, path string, opts FollowOptions, emit func(line string)) error {
	return follow(ctx, realClock{}, path, opts, emit)
}

func follow(ctx context.Context, clk clock, path string, opts FollowOptions, emit func(line string)) error {
	poll := opts.Poll
	if poll <= 0 {
		poll = defaultFollowPoll
	}
	f := &follower{
		path:    path,
		backlog: opts.Backlog,
		emit:    emit,
		lines:   splitter{emit: emit},
		buf:     make([]byte, readBlock),
	}
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		more, err := f.look()
		if err != nil {
			failures++
			if failures >= followFailures {
				return fmt.Errorf("follow the log %s: %w", path, err)
			}
		} else {
			failures = 0
		}
		// When the file holds more than one read took, catch up first.
		if !more {
			// A sleep ends early only when ctx ends. The check at the top
			// of the loop sees that.
			_ = clk.sleep(ctx, poll)
		}
	}
}

// follower is the state of one Follow call.
type follower struct {
	path    string
	backlog int
	emit    func(line string)
	lines   splitter
	buf     []byte

	// begun is set after the first look that found the file or found that
	// there is none. From then on every byte is new.
	begun bool
	// seen is the file that offset belongs to. It is nil while there is no
	// such file.
	seen os.FileInfo
	// offset is the place in the file up to which the bytes were read.
	offset int64
}

// fetched is what one look took from the file.
type fetched struct {
	// ended is set when the content that was read before has ended: the
	// file went away, was replaced, or was emptied.
	ended bool
	// backlog holds the lines that the file held before the first look.
	backlog []string
	// block holds the next bytes of the file. It is valid until the next
	// look.
	block []byte
}

// look reads the next block of the file and gives out the lines that are
// complete now. It reports whether the file can hold more bytes to read.
func (f *follower) look() (more bool, err error) {
	got, err := f.fetch()
	// The file is closed again here. emit can take as long as it likes.
	// What a failed fetch took before it failed counts all the same.
	if got.ended {
		// The open line of the old content gets no line end any more.
		f.lines.flush()
	}
	for _, line := range got.backlog {
		f.emit(line)
	}
	f.lines.write(got.block)
	return err == nil && len(got.block) == len(f.buf), err
}

// fetch opens the file, reads one block from it, and closes it again.
func (f *follower) fetch() (fetched, error) {
	var got fetched
	file, err := os.Open(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		// The file is not made yet, or it is between two versions. The file
		// that comes next is new from its first byte.
		f.begun = true
		got.ended = f.seen != nil
		f.seen = nil
		f.offset = 0
		return got, nil
	}
	if err != nil {
		return got, err
	}
	defer file.Close()
	// The size comes from the open file. The size in the folder entry can
	// be out of date on Windows while a process writes to the file.
	info, err := file.Stat()
	if err != nil {
		return got, err
	}

	switch {
	case !f.begun:
		backlog, err := f.skipToEnd(file, info.Size())
		if err != nil {
			return got, err
		}
		got.backlog = backlog
		f.begun = true
	case f.seen != nil && !os.SameFile(f.seen, info), info.Size() < f.offset:
		// Another file took the place of the old one, or the file was
		// emptied.
		got.ended = true
		f.offset = 0
	}
	f.seen = info

	n, err := file.ReadAt(f.buf, f.offset)
	f.offset += int64(n)
	got.block = f.buf[:n]
	if err != nil && !errors.Is(err, io.EOF) {
		return got, err
	}
	return got, nil
}

// skipToEnd moves the follower to the end of the content that the file holds
// at the first look. It returns the last complete lines of that content, as
// many as the backlog asks for.
//
// The line that is open at the end of the content is not part of the
// backlog. It stays open, and comes out whole when its end is written.
func (f *follower) skipToEnd(file *os.File, size int64) ([]string, error) {
	backlog := max(f.backlog, 0)
	last := &lastLines{limit: backlog}
	lines := splitter{emit: func(string) {}}
	if backlog > 0 {
		lines.emit = last.add
	}
	// One line more than the backlog: the last line can be the open one.
	n := backlog
	if n < math.MaxInt {
		n++
	}
	if err := readTail(file, size, n, &lines); err != nil {
		return nil, err
	}
	// Keep the open line and the line-end state for the bytes that follow.
	lines.emit = f.emit
	f.lines = lines
	f.offset = size
	return last.list(), nil
}
