package daemon

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/bambash/spork/internal/fleet"
)

// scanned is the result of one scan. unlisted and dirs are copies, so the
// caller reads them without the lock.
type scanned struct {
	models   *fleet.StaticModels
	unlisted []skipped
	dirs     []string
}

// errScanFault is the result of a scan that panicked. The log holds the type of
// the fault, never a value.
var errScanFault = errors.New("the scan of the model folders failed")

// scanAnswer carries the result of a scan from its goroutine to its caller.
type scanAnswer struct {
	out scanned
	err error
}

// scan runs one scan of the model folders and waits for it or for ctx. The
// scan runs under the life of the library, not of ctx, so it goes on when the
// caller leaves, and the next scan uses what it read (D1678-2). A caller
// waits for turn, and it stops waiting at once when ctx ends.
func (l *modelLibrary) scan(ctx context.Context) (scanned, error) {
	began := l.now()
	if err := ctx.Err(); err != nil {
		return scanned{}, fmt.Errorf("scan the model folders: %w", err)
	}
	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		return scanned{}, fmt.Errorf("scan the model folders: %w", ctx.Err())
	}
	wait := l.now().Sub(began)
	// done has room for the answer, so the goroutine never blocks on a caller
	// that left.
	done := make(chan scanAnswer, 1)
	go func() {
		defer func() { <-l.turn }()
		out, err := l.scanSafely(began, wait)
		done <- scanAnswer{out: out, err: err}
	}()
	select {
	case a := <-done:
		return a.out, a.err
	case <-ctx.Done():
		return scanned{}, fmt.Errorf("scan the model folders: %w", ctx.Err())
	}
}

// scanSafely runs scanTurn and recovers a panic of a reader. Without the
// recovery, a panic in the goroutine of a scan would end the daemon. The
// caller holds turn.
func (l *modelLibrary) scanSafely(began time.Time, wait time.Duration) (out scanned, err error) {
	defer func() {
		if r := recover(); r != nil {
			// The stack tells where the fault is. The value does not go in the log:
			// it can hold a path or a name of the model.
			l.log.Error("a scan of the model folders failed", "fault", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
			out, err = scanned{}, errScanFault
		}
	}()
	return l.scanTurn(l.life, began, wait)
}

// start begins one scan of the model folders in the background, so the first
// list does not read them all. The scan ends with the library.
func (l *modelLibrary) start() {
	go func() {
		if _, err := l.scan(l.life); err != nil && l.life.Err() == nil {
			l.log.Warn("the model folders could not be scanned at the start; the next list scans them again")
		}
	}()
}

// closeGrace is the time that close waits for a running scan, even when its
// context has ended. A scan sees the end of life between models, so a scan
// that is not in a read ends within about one model.
const closeGrace = 2 * time.Second

// close ends the scans that run and waits for the running one to give its
// turn back. When no scan runs, it returns at once. Otherwise the wait ends
// when both ctx and closeGrace have ended, and then it returns an error if the
// scan still runs.
func (l *modelLibrary) close(ctx context.Context) error {
	l.end()
	select {
	case l.turn <- struct{}{}:
		<-l.turn
		return nil
	default:
	}
	ctxDone := ctx.Done()
	grace := time.NewTimer(closeGrace)
	defer grace.Stop()
	graceDone := grace.C
	for ctxDone != nil || graceDone != nil {
		select {
		case l.turn <- struct{}{}:
			<-l.turn
			return nil
		case <-ctxDone:
			ctxDone = nil
		case <-graceDone:
			graceDone = nil
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait for the scan of the model folders: %w", err)
	}
	return errors.New("wait for the scan of the model folders: the scan did not end in time")
}
