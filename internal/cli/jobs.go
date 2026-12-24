package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
)

// newTable returns the writer of a table for people. Every list command uses
// it, so the columns look the same. The caller flushes it.
func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}

// askYes asks a question and reports whether the answer is y or yes. An empty
// answer and the end of the input are a no. A command that asks more than one
// question passes one *bufio.Reader for all of them: bufio.NewReader returns
// such a reader as it is, so an answer that was read ahead is not lost.
func askYes(in io.Reader, out io.Writer, question string) bool {
	fmt.Fprint(out, question+" [y/N] ")
	answer, _ := bufio.NewReader(in).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// confirmNeeded is the refusal of a command that must ask and has no terminal.
func confirmNeeded(message string) error {
	return serveError{exit: ExitError, code: codeConfirmNeeded, message: message}
}

// untilInterrupt returns a context that ends at a Ctrl+C, and a function that
// releases the interrupt. The function may be called more than once: only the
// first call releases the interrupt, because the stop of the source may close
// a channel that a second call would close again.
func untilInterrupt(ctx context.Context, interrupts func() (<-chan struct{}, func())) (context.Context, func()) {
	ch, stop := interrupts()
	ictx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-ch:
			cancel()
		case <-ictx.Done():
		}
	}()
	return ictx, sync.OnceFunc(func() {
		cancel()
		stop()
	})
}

// errWaitInterrupted says that a Ctrl+C ended a wait. The job goes on.
var errWaitInterrupted = errors.New("the wait was interrupted")

// jobPoll is the wait for a job of the daemon.
type jobPoll[T any] struct {
	interrupts func() (<-chan struct{}, func())
	// every is the time between two looks.
	every time.Duration
	// read looks at the job once.
	read func(context.Context) (T, error)
	// show shows a look and reports whether the job has ended.
	show func(T) bool
	// busy, when set, runs when the daemon does not answer in time.
	busy func()
}

// pollJob looks at a job until it ends. It returns the last look. A Ctrl+C
// ends the wait with errWaitInterrupted and changes nothing in the daemon. A
// daemon that is only slow does not end the wait. seed is the job as its
// start answered it.
func pollJob[T any](ctx context.Context, p jobPoll[T], seed T) (T, error) {
	ictx, done := untilInterrupt(ctx, p.interrupts)
	defer done()
	last := seed
	for {
		callCtx, cancel := context.WithTimeout(ictx, pollCallTimeout)
		got, err := p.read(callCtx)
		cancel()
		switch {
		case err == nil:
			last = got
			if p.show(got) {
				return got, nil
			}
		case ictx.Err() != nil:
			return last, errWaitInterrupted
		case noAnswer(err):
			if p.busy != nil {
				p.busy()
			}
		default:
			return last, err
		}
		timer := time.NewTimer(p.every)
		select {
		case <-ictx.Done():
			timer.Stop()
			return last, errWaitInterrupted
		case <-timer.C:
		}
	}
}
