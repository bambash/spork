package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

const (
	// psWatchHint is the last line of the live view.
	psWatchHint = "Press Ctrl+C to end the view. The models keep running."
	// psWatchBusy is the line that the view shows while Spork does not answer.
	psWatchBusy = "Spork does not answer at the moment. The list may be old."
	// psWatchLost is the message of the view when Spork stopped.
	psWatchLost = "Spork stopped, so the live view ended. Start it with spork start."
	// psWatchPlain is the line on standard error when the terminal cannot redraw.
	psWatchPlain = "This terminal cannot redraw a screen, so spork ps --watch printed the list once."
)

// psWatchTopics are the events after which the model list can differ.
func psWatchTopics() []string {
	return []string{apitypes.TopicFleetInstance, apitypes.TopicFleetPolicy}
}

// psWatch is the state of one live view of spork ps --watch. runLive calls next
// and then frame, one after the other, from one goroutine. The stream of events
// runs in another goroutine, which only sends on changed and on ended.
type psWatch struct {
	api   fleetAPI
	all   bool
	now   func() time.Time
	ticks <-chan time.Time
	// changed gets one mark for an event; ended gets the error of a stream
	// that ended. follow starts a stream.
	changed <-chan struct{}
	ended   <-chan error
	follow  func()

	list  psList
	shown bool // a list was read
	// dirty: the list must be read at the next frame.
	dirty bool
	// reopen: the stream ended, and it opens again at the next tick.
	reopen bool
	// reread: the last read failed, and the next tick reads again.
	reread bool
	busy   bool
	// fatal ends the view with its error at the next frame.
	fatal error
}

// next waits for an event, a tick, or the end of the context. It reports false
// when the context ended. A change of the stream marks the list for a read; a
// tick only moves the time, unless a stream or a read has to be tried again.
func (w *psWatch) next(ctx context.Context) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-w.changed:
			w.dirty = true
			return true
		case err := <-w.ended:
			if ctx.Err() != nil {
				return false
			}
			if stop := watchEnd(err, w.shown); stop != nil {
				w.fatal = stop
				return true
			}
			w.reopen = true
			// The next tick reads the list, so a stream that breaks again and
			// again still reads the list once per tick.
			w.reread = true
			if noAnswer(err) {
				w.busy = true
				return true
			}
		case <-w.ticks:
			if w.reopen {
				w.reopen = false
				w.follow()
			}
			if w.reread {
				w.dirty = true
			}
			return true
		}
	}
}

// frame returns the lines of the view for a width. It reads the list only when
// something changed since the last read. Otherwise it returns the last rows,
// with the time of now.
func (w *psWatch) frame(ctx context.Context, width int) ([]string, error) {
	if w.fatal != nil {
		return nil, w.fatal
	}
	if w.dirty {
		w.dirty = false
		got, err := readPs(ctx, w.api)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if stop := watchEnd(err, w.shown); stop != nil {
				return nil, stop
			}
			w.busy, w.reread = true, true
		} else {
			w.list, w.shown, w.busy = got, true, false
			// The pins are read again at the next tick while the policy does not answer.
			w.reread = !got.pinsKnown
		}
	}
	return psFrame(w.list, w.all, w.busy, w.now(), width)
}

// psFrame builds the lines of one frame: the busy line when Spork does not
// answer, the table, the notes folded to the width, and the hint.
func psFrame(l psList, all, busy bool, now time.Time, width int) ([]string, error) {
	var table, notes bytes.Buffer
	if err := writePsTable(&table, l, all, now); err != nil {
		return nil, err
	}
	if err := writePsNotes(&notes, l, all); err != nil {
		return nil, err
	}
	// The busy line comes before the table: a window that is too short for the
	// table cuts the lines at its bottom.
	var lines []string
	if busy {
		lines = append(lines, psWatchBusy)
	}
	lines = append(lines, splitLines(table.String())...)
	if notes.Len() > 0 {
		lines = append(lines, splitLines(foldLines(notes.String(), width))...)
	}
	return append(lines, "", psWatchHint), nil
}

// splitLines returns the lines of a text, without the empty line after the last
// line feed.
func splitLines(text string) []string {
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// foldLines breaks each line of a text at spaces, so that no line is wider than
// width cells. A word that is wider than width stays whole. A width below 1
// returns the text as it is.
func foldLines(text string, width int) string {
	if width < 1 {
		return text
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		cur := ""
		for _, word := range strings.Fields(line) {
			switch {
			case cur == "":
				cur = word
			case textCells(cur)+1+textCells(word) <= width:
				cur += " " + word
			default:
				out = append(out, cur)
				cur = word
			}
		}
		out = append(out, cur)
	}
	return strings.Join(out, "\n") + "\n"
}

// followFleet reads the event stream until it ends, and marks a change for each
// event. The first list can be read before the stream is open. The hello event
// that the stream sends when it opens marks the list again, so no change is
// lost. It gives up when no event arrives within the limit of one call.
func followFleet(ctx context.Context, api fleetAPI, changed chan<- struct{}) error {
	sctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	limit := time.AfterFunc(serveCallTimeout, func() { cancel(context.DeadlineExceeded) })
	defer limit.Stop()
	err := api.Events(sctx, psWatchTopics(), func(client.Event) {
		limit.Stop()
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	if ctx.Err() == nil && errors.Is(context.Cause(sctx), context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return err
}

// watchEnd returns the error that ends the live view, or nil when the view goes
// on and tries again. Before the first list, every error ends it. After that, a
// machine that is busy or a stream that broke does not.
func watchEnd(err error, shown bool) error {
	if err == nil {
		return nil
	}
	if !shown {
		return apiError(err)
	}
	var ce *client.Error
	refused := errors.As(err, &ce)
	// A daemon that shuts down refuses a new stream with not_available.
	if errors.Is(err, client.ErrNotRunning) || (refused && ce.Code == apitypes.CodeNotAvailable) {
		return serveError{exit: exitNotRunning, code: codeNotRunning, message: psWatchLost}
	}
	if refused {
		return apiError(err)
	}
	return nil
}

// runPsWatch shows the model list on the terminal and redraws it at each
// change, until Ctrl+C or until Spork stops. Before the first list, every error
// is returned as spork ps returns it. After that, an error that the view can
// wait out is shown as a line, and the terminal is restored at every end.
func runPsWatch(ctx context.Context, deps *serveDeps, all bool, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()
	ictx, done := interruptible(ctx, deps)
	defer done()
	ticks, stopTicks := deps.ticks()
	defer stopTicks()

	changed := make(chan struct{}, 1)
	ended := make(chan error, 1)
	w := &psWatch{api: api, all: all, now: deps.now, ticks: ticks,
		changed: changed, ended: ended, dirty: true}
	w.follow = func() {
		go func() { ended <- followFleet(ictx, api, changed) }()
	}
	w.follow()

	err = runLive(ictx, stdout, deps.open, w.next, w.frame)
	if ictx.Err() != nil {
		return exitOnly(exitInterrupted)
	}
	if !errors.Is(err, errNoLive) {
		return err
	}
	return psPrintOnce(ictx, deps, api, all, stdout, stderr)
}

// psPrintOnce prints the list once, for a terminal that cannot redraw a screen.
// The line on standard error says why the list is not live.
func psPrintOnce(ctx context.Context, deps *serveDeps, api fleetAPI, all bool, stdout, stderr io.Writer) error {
	list, err := readPs(ctx, api)
	if ctx.Err() != nil {
		return exitOnly(exitInterrupted)
	}
	if err != nil {
		return apiError(err)
	}
	if _, err := fmt.Fprintln(stderr, psWatchPlain); err != nil {
		return err
	}
	if err := writePsTable(stdout, list, all, deps.now()); err != nil {
		return err
	}
	return writePsNotes(stdout, list, all)
}
