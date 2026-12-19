package proc

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	logSuffix = ".log"
	// logStamp is the form of the start time in a log file name. It is in
	// UTC, has a fixed width, and sorts by time.
	logStamp = "20060102T150405.000Z"
)

// LogName returns the file name of the log of one start of the instance
// name: "<name>-<start>.log", with the start time in UTC. Put a file of this
// name into the log folder and give its path as Spec.LogFile. Prune
// recognises the file by this name.
//
// In the name, only ASCII letters, digits, ".", "_" and "-" stay. Every other
// character becomes "_". Two instance names that differ only in such
// characters share their logs, as far as Prune can tell.
func LogName(name string, start time.Time) string {
	return safeLogName(name) + "-" + start.UTC().Format(logStamp) + logSuffix
}

// ParseLogName reads a file name that LogName made. ok is false for every
// other name.
func ParseLogName(file string) (name string, start time.Time, ok bool) {
	base, found := strings.CutSuffix(file, logSuffix)
	// The stamp has a fixed width. Before it come a name of at least one
	// character and the dash.
	split := len(base) - len(logStamp)
	if !found || split < 2 || base[split-1] != '-' {
		return "", time.Time{}, false
	}
	name = base[:split-1]
	if safeLogName(name) != name {
		return "", time.Time{}, false
	}
	start, err := time.Parse(logStamp, base[split:])
	// The time package also reads forms that LogName never writes, such as
	// a comma before the milliseconds.
	if err != nil || start.Format(logStamp) != base[split:] {
		return "", time.Time{}, false
	}
	return name, start, true
}

// safeLogName turns an instance name into a part of a file name that is
// valid on every system.
func safeLogName(name string) string {
	if name == "" {
		return "_"
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '.', r == '_', r == '-':
			return r
		}
		return '_'
	}, name)
}

// Prune removes old log files from the folder dir, and returns the paths of
// the files it removed.
//
// Prune first keeps the newest keepPerName logs of each instance name and
// removes the older ones. Then, while the logs that are left hold more than
// maxTotalBytes, it removes the oldest log, whatever its name. Zero or less
// turns a limit off. The age of a log is the start time in its name.
//
// Prune never removes the newest log of a name: that log can belong to a
// process that still runs. And it never touches a file that ParseLogName
// does not recognise, a folder, or a file in a folder below dir.
//
// A file that cannot be removed is left, and Prune goes on. On Windows that
// is a log which a process still holds open, also for a moment after the
// process has ended. The returned error names these files. The next call
// tries them again.
func Prune(dir string, keepPerName int, maxTotalBytes int64) (removed []string, err error) {
	return prune(dir, keepPerName, maxTotalBytes, os.Remove)
}

// prune is Prune with the function that removes a file. Tests give a
// function that fails.
func prune(dir string, keepPerName int, maxTotalBytes int64, removeFile func(path string) error) (removed []string, err error) {
	// The systems do not agree on the error of a listing of a path that is
	// not a folder, so look first.
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("prune logs: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("prune logs: %s is not a folder", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("prune logs: %w", err)
	}

	type logFile struct {
		path   string
		name   string
		start  time.Time
		size   int64
		newest bool
	}
	var logs []*logFile
	for _, entry := range entries {
		name, start, ok := ParseLogName(entry.Name())
		if !ok {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		// A file that is gone again, a folder and a link are not logs.
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		logs = append(logs, &logFile{path: path, name: name, start: start, size: info.Size()})
	}
	// Newest first. The path makes the order the same on every run.
	slices.SortFunc(logs, func(a, b *logFile) int {
		if c := b.start.Compare(a.start); c != 0 {
			return c
		}
		return cmp.Compare(a.path, b.path)
	})

	var failures []error
	remove := func(file *logFile) bool {
		if err := removeFile(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
			return false
		}
		removed = append(removed, file.path)
		return true
	}

	var kept []*logFile
	var total int64
	perName := make(map[string]int)
	for _, file := range logs {
		perName[file.name]++
		file.newest = perName[file.name] == 1
		if keepPerName > 0 && perName[file.name] > keepPerName && remove(file) {
			continue
		}
		kept = append(kept, file)
		total += file.size
	}
	if maxTotalBytes > 0 {
		for i := len(kept) - 1; i >= 0 && total > maxTotalBytes; i-- {
			if file := kept[i]; !file.newest && remove(file) {
				total -= file.size
			}
		}
	}
	if len(failures) > 0 {
		return removed, fmt.Errorf("prune logs: %w", errors.Join(failures...))
	}
	return removed, nil
}
