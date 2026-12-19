package models

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The limits of one measure of the model folders. They are the limits of
// the walk of the doctor's storage check. The storage route keeps a measure
// for a short time, so a slow disk costs a few seconds once.
const (
	// SizeMaxFiles is the number of files after which a measure stops.
	SizeMaxFiles = 200_000
	// SizeMaxTime is the time after which a measure stops.
	SizeMaxTime = 3 * time.Second
)

// errMeasureLimit stops a walk at a limit of the meter.
var errMeasureLimit = errors.New("the measure reached its limit")

// SizeMeter adds up the space on disk of the files of models, under one
// budget of files and time for all of them. It reads folder entries and
// sizes only, and opens no file. It never follows a link or another reparse
// point, such as a junction, and never counts one: its space belongs to the
// target, which can lie outside the model folders. A SizeMeter is for one
// goroutine.
type SizeMeter struct {
	maxFiles int
	deadline time.Time
	now      func() time.Time
	// files is the number of files counted so far.
	files int
	// sizeOf returns the space on disk of a regular file. Tests replace it
	// with the length.
	sizeOf func(path string, info fs.FileInfo) int64
}

// NewSizeMeter returns a meter with a budget of maxFiles files, and of
// maxTime from now on. A nil now means time.Now.
func NewSizeMeter(maxFiles int, maxTime time.Duration, now func() time.Time) *SizeMeter {
	if now == nil {
		now = time.Now
	}
	return &SizeMeter{maxFiles: maxFiles, deadline: now().Add(maxTime), now: now, sizeOf: sizeOnDisk}
}

// spent reports whether the budget is used up or ctx has ended.
func (m *SizeMeter) spent(ctx context.Context) bool {
	return ctx.Err() != nil || m.files >= m.maxFiles || !m.now().Before(m.deadline)
}

// Files returns the space on disk of the files at paths. A path that is not
// a regular file now, such as a link or a path that is gone, counts
// nothing. partial says that the budget ran out before every path was
// counted, so bytes is a lower bound.
func (m *SizeMeter) Files(ctx context.Context, paths []string) (bytes int64, partial bool) {
	for _, path := range paths {
		if m.spent(ctx) {
			return bytes, true
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		m.files++
		bytes += m.sizeOf(path, info)
	}
	return bytes, false
}

// Folder returns the space on disk of the regular files under dir. It
// leaves out a link, another reparse point, and a folder or a file that it
// cannot read. A dir that is not a plain folder counts nothing. partial says
// that the budget ran out, so bytes is a lower bound.
func (m *SizeMeter) Folder(ctx context.Context, dir string) (bytes int64, partial bool) {
	info, err := os.Lstat(dir)
	if err != nil || info.Mode().Type() != fs.ModeDir {
		return 0, false
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return skipUnreadable(d)
		}
		if m.spent(ctx) {
			partial = true
			return errMeasureLimit
		}
		if path == dir {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return skipUnreadable(d)
		}
		switch info.Mode().Type() {
		case 0:
			m.files++
			bytes += m.sizeOf(path, info)
		case fs.ModeDir:
		default:
			// A link or another reparse point. WalkDir does not enter it,
			// and its space is not counted.
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	return bytes, partial
}

// skipUnreadable leaves out an entry that the walk cannot read: a folder
// with what it holds, or a file.
func skipUnreadable(d fs.DirEntry) error {
	if d != nil && d.IsDir() {
		return fs.SkipDir
	}
	return nil
}
