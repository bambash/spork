package daemon

import (
	"context"
	"log/slog"
	"time"
)

// slowScan is the time from which a scan of the model folders is logged at
// info level. A faster scan is logged at debug level, so a normal log does
// not grow.
const slowScan = 2 * time.Second

// scanTimes holds where the time of one scan went. It names no folder: the
// slowest model is named by its ID only. The fields are guarded by the lock
// of the scan.
type scanTimes struct {
	// wait is the time that the scan waited for the lock, and walk the time of
	// the walk of the model folders.
	wait, walk time.Duration
	// stamp is the time of the stamps of the candidates, and later the time of
	// the checks of the later files of GGUF split sets and pack parts.
	stamp, later time.Duration
	// writer is the time of the checks whether a program writes a file.
	writer time.Duration
	// read is the time of the reads of the formats, over reads reads.
	read  time.Duration
	reads int
	// reused counts the candidates that the scan took from the cache.
	reused int
	// slowest is the longest single read, with its format and the ID of the
	// model that it gave, if any.
	slowest       time.Duration
	slowestFormat string
	slowestID     string
}

// noteRead adds one read of a candidate to the times of the scan. rec is what
// the read gave, and d is the time that the read took.
func (l *modelLibrary) noteRead(c candidate, rec record, d time.Duration) {
	l.times.reads++
	l.times.read += d
	if d > l.times.slowest {
		l.times.slowest = d
		l.times.slowestFormat = string(c.format)
		l.times.slowestID = rec.entry.Ref.ID
	}
}

// logTimes logs one line with the times of a scan. total is the whole scan,
// with the wait for the lock, and models the number of models that it listed.
// complete is false when the scan ended early. The line never holds a path, a
// folder or a file name.
func (l *modelLibrary) logTimes(ctx context.Context, t scanTimes, total time.Duration, models int, complete bool) {
	level := slog.LevelDebug
	if total >= slowScan {
		level = slog.LevelInfo
	}
	attrs := []any{
		"complete", complete,
		"duration", total,
		"wait", t.wait,
		"walk", t.walk,
		"stamp", t.stamp,
		"later_files", t.later,
		"writer_check", t.writer,
		"read", t.read,
		"models", models,
		"reads", t.reads,
		"reused", t.reused,
		"slowest", t.slowest,
		"slowest_format", t.slowestFormat,
	}
	if t.slowestID != "" {
		attrs = append(attrs, "slowest_model", t.slowestID)
	}
	l.log.Log(ctx, level, "the model folders were scanned", attrs...)
}
