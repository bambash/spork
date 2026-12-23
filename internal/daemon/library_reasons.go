package daemon

import (
	"context"
	"slices"
	"time"
)

// skipReason says why the scan leaves out a model file or folder that it
// found. The API does not send it yet.
type skipReason string

const (
	// reasonChanging: a program writes a file of the model, or the file
	// changed a moment ago and has a problem.
	reasonChanging skipReason = "changing"
	// reasonIncomplete: a part of the model is missing or cut short.
	reasonIncomplete skipReason = "incomplete"
	// reasonUnreadable: the model cannot be read, or has no known format.
	reasonUnreadable skipReason = "unreadable"
)

// quietTime is how long the time of a file with a problem must be past before
// the scan calls the file damaged.
const quietTime = 30 * time.Second

// writerRecheck is the wait before the scan asks a second time whether a
// program writes a file. A child process that is being started holds the open
// files of its parent for a moment, and that is no writer.
const writerRecheck = 20 * time.Millisecond

// maxWriterWait is the most time that one scan waits for the rechecks of all
// its files. A sync tool that holds many files would otherwise delay every
// list. Past the cap, the first answer stands.
const maxWriterWait = 200 * time.Millisecond

// stillWritten reports whether a program writes the file (D1575-2). An unknown
// answer is "no": a model is never hidden because the system cannot say whether
// a program writes it.
//
// A "yes" is confirmed by a second ask after writerRecheck, while wait has
// time left. The wait is taken from wait and ends when ctx is done. When wait
// is used up, the first "yes" stands and no second ask is made.
func (l *modelLibrary) stillWritten(ctx context.Context, path string, wait *time.Duration) bool {
	held, err := l.held(path)
	if err != nil || !held {
		return false
	}
	if *wait < writerRecheck {
		return true
	}
	*wait -= writerRecheck
	timer := time.NewTimer(writerRecheck)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-timer.C:
	}
	held, err = l.held(path)
	return err == nil && held
}

// fresh reports whether a file changed less than quietTime ago. A time in the
// future by less than quietTime counts as fresh too, because the clock of a
// network share can be a little ahead.
func (l *modelLibrary) fresh(at time.Time) bool {
	age := l.now().Sub(at)
	return age < quietTime && age > -quietTime
}

// settle turns a record into "still being written" when a program writes one
// of the files of the model, or when a file with a problem changed a moment
// ago. A changing record has no problem, so the scan logs nothing for it. The
// known warning comes once the file is at rest.
func (l *modelLibrary) settle(ctx context.Context, rec record, st stamp, wait *time.Duration) record {
	if rec.changing {
		return rec
	}
	if !rec.usable && rec.problem == "" {
		return rec // no model of its own, or no room in this scan
	}
	bad := rec.problem != ""
	changing := bad && l.fresh(st.modTime)
	for _, f := range slices.Concat(rec.others, rec.set) {
		if changing || !f.present {
			continue
		}
		changing = l.stillWritten(ctx, f.path, wait) || (bad && l.fresh(f.stamp.modTime))
	}
	if !changing {
		return rec
	}
	return record{reason: reasonChanging, changing: true, others: rec.others, set: rec.set}
}
