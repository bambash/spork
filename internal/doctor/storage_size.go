package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// The limits of a walk in a check. The doctor gives a check DefaultTimeout
// in all, and a cache on a slow disk can hold many files. The walk stops
// well before that time, so the check can still report what it counted.
// The doctor runs only when the user asks, so the walk keeps no cache
// between runs.
const (
	walkMaxFiles = 200_000
	walkMaxTime  = 3 * time.Second
)

// walkLimits bound one walk of a folder.
type walkLimits struct {
	// maxFiles is the number of files after which the walk stops.
	maxFiles int
	// maxTime is the time after which the walk stops.
	maxTime time.Duration
	// now is the clock.
	now func() time.Time
}

// defaultWalkLimits returns the limits of a walk in a check. A nil now
// means time.Now.
func defaultWalkLimits(now func() time.Time) walkLimits {
	if now == nil {
		now = time.Now
	}
	return walkLimits{maxFiles: walkMaxFiles, maxTime: walkMaxTime, now: now}
}

// folderSize is the space on disk of the regular files under a folder.
type folderSize struct {
	// Bytes is the space on disk of the files that the walk counted.
	Bytes int64
	// Files is the number of regular files that the walk counted.
	Files int
	// Partial says that the walk stopped at a limit, so Bytes and Files
	// are lower bounds.
	Partial bool
}

// errWalkLimit stops a walk at a limit.
var errWalkLimit = errors.New("the walk reached its limit")

// measureFolder adds up the space on disk of the regular files under root.
// It does not follow a link or another reparse point, and it does not count
// one: its space belongs to the target, which can lie outside the folder.
// It leaves out a folder or a file that it cannot read. It stops at the
// limits, or when ctx ends, and then sets Partial.
//
// root must be a folder. A root that does not exist gives an error that is
// fs.ErrNotExist. A root that is a link is an error.
func measureFolder(ctx context.Context, root string, limits walkLimits) (folderSize, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return folderSize{}, fmt.Errorf("read the folder: %w", err)
	}
	if isLink(info) {
		return folderSize{}, errors.New("the folder is a link")
	}
	if !info.IsDir() {
		return folderSize{}, errors.New("the path is not a folder")
	}
	deadline := limits.now().Add(limits.maxTime)
	var size folderSize
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return skipUnreadable(d)
		}
		if ctx.Err() != nil || !limits.now().Before(deadline) || size.Files >= limits.maxFiles {
			size.Partial = true
			return errWalkLimit
		}
		if path == root {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return skipUnreadable(d)
		}
		if isLink(info) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		size.Files++
		size.Bytes += sizeOnDisk(path, info)
		return nil
	})
	if err != nil && !errors.Is(err, errWalkLimit) {
		return folderSize{}, fmt.Errorf("walk the folder: %w", err)
	}
	return size, nil
}

// isLink reports whether a file is a link or another reparse point, such as
// a junction. Go marks a reparse point that is not a symbolic link as
// irregular.
func isLink(info fs.FileInfo) bool {
	return info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// skipUnreadable leaves out an entry that the walk cannot read: a folder
// with what it holds, or a file.
func skipUnreadable(d fs.DirEntry) error {
	if d != nil && d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// sizeWords writes the size of a walk, with "at least" for a walk that
// stopped at a limit.
func sizeWords(s folderSize) string {
	if s.Partial {
		return "at least " + sizeText(s.Bytes)
	}
	return sizeText(s.Bytes)
}

// filesWords writes the file count of a walk, with "at least" for a walk
// that stopped at a limit.
func filesWords(s folderSize) string {
	if s.Partial {
		return "at least " + strconv.Itoa(s.Files)
	}
	return strconv.Itoa(s.Files)
}
