package daemon

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// logFileName is the name of the daemon log in the logs folder.
const logFileName = "daemon.log"

// logFileMode is the mode of a log file. A log can name models and folders
// of the user, so it is the user's alone.
const logFileMode = 0o600

// newLogger returns the logger of a daemon run and the function that closes
// it. The daemon log takes JSON lines and rotates by size. A foreground run
// also gets readable text on its console. Options.Logger takes the place of
// both.
func newLogger(opts Options, logsDir string, maxBytes int64, keep int) (*slog.Logger, func(), error) {
	if opts.Logger != nil {
		return opts.Logger, func() {}, nil
	}
	file, err := openRotating(filepath.Join(logsDir, logFileName), maxBytes, keep)
	if err != nil {
		return nil, nil, err
	}
	level := &slog.HandlerOptions{Level: slog.LevelInfo}
	handlers := []slog.Handler{slog.NewJSONHandler(file, level)}
	if opts.Console != nil {
		handlers = append(handlers, slog.NewTextHandler(opts.Console, level))
	}
	return slog.New(slog.NewMultiHandler(handlers...)), func() { _ = file.Close() }, nil
}

// rotatingWriter appends to a log file and rotates it by size. When a write
// would take the file past the limit, the file becomes name.1, an older
// name.1 becomes name.2, and so on. The writer keeps that many rotated files
// and removes the oldest one. It is safe for use by many goroutines.
type rotatingWriter struct {
	path  string
	limit int64
	keep  int

	mu     sync.Mutex
	file   *os.File
	size   int64
	closed bool
}

// openRotating opens the log file at path for append, and creates it when
// it is missing. limit is the size in bytes at which the file rotates, and
// keep is the number of rotated files to keep.
func openRotating(path string, limit int64, keep int) (*rotatingWriter, error) {
	if limit < 1 || keep < 1 {
		return nil, fmt.Errorf("open the log %s: a size limit of %d bytes and %d files cannot hold a log", path, limit, keep)
	}
	w := &rotatingWriter{path: path, limit: limit, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingWriter) open() error {
	file, err := os.OpenFile(w.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, logFileMode)
	if err != nil {
		return fmt.Errorf("open the log %s: %w", w.path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("open the log %s: %w", w.path, err)
	}
	w.file, w.size = file, info.Size()
	return nil
}

// Write appends p to the log. One call is one log line, so a line is never
// split between two files.
func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, fmt.Errorf("write the log %s: %w", w.path, os.ErrClosed)
	}
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.limit {
		w.rotate()
		if w.file == nil {
			return 0, fmt.Errorf("write the log %s: the file could not be opened again", w.path)
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotate moves the files one place on and opens a new log file. Windows
// renames no file that is open, so the log file closes first.
//
// A rename can fail, for example while another program reads a rotated file.
// The log then goes on in the file that it has, and the next rotation comes
// after another limit of bytes: a try on every line would cost more than the
// file that grows.
func (w *rotatingWriter) rotate() {
	_ = w.file.Close()
	w.file = nil
	err := os.Remove(w.rotated(w.keep))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.reopen()
		return
	}
	for i := w.keep - 1; i >= 1; i-- {
		err := os.Rename(w.rotated(i), w.rotated(i+1))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			w.reopen()
			return
		}
	}
	if err := os.Rename(w.path, w.rotated(1)); err != nil {
		w.reopen()
		return
	}
	_ = w.open()
}

// reopen opens the log file again after a rotation that failed, and starts
// the count of its size again.
func (w *rotatingWriter) reopen() {
	if err := w.open(); err == nil {
		w.size = 0
	}
}

// rotated returns the path of the rotated file with number n.
func (w *rotatingWriter) rotated(n int) string {
	return w.path + "." + strconv.Itoa(n)
}

// Close closes the log file. A later Write fails, so a goroutine that logs
// late does not hold the file open again.
func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

var _ io.WriteCloser = (*rotatingWriter)(nil)
