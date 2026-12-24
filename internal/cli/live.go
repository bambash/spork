package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// The control codes of a live screen. liveBegin opens the second screen of the
// terminal, hides the cursor and turns the wrapping of lines off. liveEnd takes
// all of it back, so the text from before the command is on the screen again.
const (
	liveBegin = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	liveEnd   = "\x1b[?7h\x1b[?25h\x1b[?1049l"
	// The size of a terminal that does not say its size.
	liveColumns, liveRows = 80, 24
)

// errNoLive says that the output cannot redraw a screen.
var errNoLive = errors.New("the terminal takes no control codes")

// liveTerminal is a terminal that takes control codes. size returns 0, 0 when
// the size is not known. restore gives the terminal its old mode back.
type liveTerminal struct {
	size    func() (columns, rows int)
	restore func() error
}

// openLiveTerminal turns the control codes of an output on. The error matches
// errNoLive when the output is no such terminal.
func openLiveTerminal(w io.Writer) (liveTerminal, error) {
	f, ok := w.(*os.File)
	if !ok {
		return liveTerminal{}, errNoLive
	}
	restore, err := controlCodesOn(f)
	if err != nil {
		return liveTerminal{}, fmt.Errorf("%w: %w", errNoLive, err)
	}
	return liveTerminal{size: func() (int, int) { return liveSize(w) }, restore: restore}, nil
}

// liveSize returns the size of the terminal of an output, or 0, 0.
func liveSize(w io.Writer) (columns, rows int) {
	f, ok := w.(*os.File)
	if !ok {
		return 0, 0
	}
	columns, rows, err := winsys.ConsoleSize(f.Fd())
	if err != nil || columns <= 0 || rows <= 0 {
		return 0, 0
	}
	return columns, rows
}

// runLive shows frames until the context ends, and then returns nil. frame
// returns the lines of one frame for a width. next waits for the time of the
// next frame, and returns false when the context has ended. The terminal gets
// its normal mode back on every way out, also after an error or a panic.
func runLive(ctx context.Context, w io.Writer, open func(io.Writer) (liveTerminal, error),
	next func(context.Context) bool, frame func(ctx context.Context, width int) ([]string, error)) (err error) {
	term, err := open(w)
	if err != nil {
		return err
	}
	s := &liveScreen{w: w, restore: term.restore}
	defer func() {
		if cerr := s.close(); err == nil {
			err = cerr
		}
	}()
	for {
		columns, rows := term.size()
		if columns <= 0 || rows <= 0 {
			columns, rows = liveColumns, liveRows
		}
		// The last column stays free: a terminal that has written its last
		// column holds the cursor there, and the erase would take that cell.
		width := max(columns-1, 1)
		lines, err := frame(ctx, width)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.draw(lines, width, rows); err != nil {
			return err
		}
		if !next(ctx) {
			return nil
		}
	}
}

// liveScreen draws frames over each other.
type liveScreen struct {
	w       io.Writer
	restore func() error
	begun   bool
}

// draw writes one frame in one write, so the terminal never shows a part of
// it. It clears only what the new line does not cover, so nothing flickers.
func (s *liveScreen) draw(lines []string, width, rows int) error {
	var b strings.Builder
	if !s.begun {
		s.begun = true
		b.WriteString(liveBegin)
	}
	b.WriteString("\x1b[H")
	for i, line := range lines[:min(len(lines), rows)] {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(cutCells(line, width) + "\x1b[K")
	}
	b.WriteString("\x1b[J")
	_, err := io.WriteString(s.w, b.String())
	return err
}

// close leaves the second screen when a frame was drawn, and then gives the
// terminal its old mode back. The mode comes last: it can turn the codes off.
func (s *liveScreen) close() error {
	var werr error
	if s.begun {
		_, werr = io.WriteString(s.w, liveEnd)
	}
	return errors.Join(werr, s.restore())
}

// untilEnd returns a context that ends at a Ctrl+C or at the end of the
// terminal, and the function that gives the signals back to the system.
func untilEnd(ctx context.Context) (context.Context, func()) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// waitFor returns a next that waits for a time. A context that ends stops the wait.
func waitFor(d time.Duration) func(context.Context) bool {
	return func(ctx context.Context) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	}
}

// writeJSONLine prints v as JSON on one line.
func writeJSONLine(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(escapeJSON(buf.Bytes()))
	return err
}

// runeCells is the number of columns that a rune can take. It never returns too
// few: every rune from U+1100 counts two, except the Latin, Greek and
// punctuation blocks from U+1E00 to U+20FF. So a line never wraps.
func runeCells(r rune) int {
	if r < 0x1100 || (r >= 0x1e00 && r <= 0x20ff) {
		return 1
	}
	return 2
}

// textCells is the number of columns that a text can take.
func textCells(s string) int {
	n := 0
	for _, r := range s {
		n += runeCells(r)
	}
	return n
}

// cutCells cuts a text to a width, and marks the cut with three dots. A width
// of 0 or less is no limit.
func cutCells(s string, width int) string {
	if width <= 0 || textCells(s) <= width {
		return s
	}
	limit, dots := width, ""
	if width > 3 {
		limit, dots = width-3, "..."
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		c := runeCells(r)
		if used+c > limit {
			break
		}
		b.WriteRune(r)
		used += c
	}
	return b.String() + dots
}

// liveColumn is one column of a table of a live view. drop is its place in the
// order in which columns go when the table is too wide: 1 goes first, and 0
// never goes. most is the widest cell when the width has a limit, or 0.
type liveColumn struct {
	head       string
	drop, most int
}

// fitTable returns the lines of a table for a width. A width of 0 or less is no
// limit. When the table is too wide, the first column shrinks to firstMin.
// When that is not enough, the next column in the drop order goes, and the
// first column has its full width again for the next try.
func fitTable(cols []liveColumn, rows [][]string, firstMin, width int) []string {
	active := make([]bool, len(cols))
	for i := range active {
		active[i] = true
	}
	for {
		if lines, fits := layoutTable(cols, rows, active, width, false, firstMin); fits {
			return lines
		}
		lines, fits := layoutTable(cols, rows, active, width, true, firstMin)
		if fits {
			return lines
		}
		drop := -1
		for i, c := range cols {
			if active[i] && c.drop > 0 && (drop < 0 || c.drop < cols[drop].drop) {
				drop = i
			}
		}
		if drop < 0 {
			return lines // No column can go: the caller cuts the lines.
		}
		active[drop] = false
	}
}

// layoutTable lays out the active columns, the header first. With shrink, the
// first active column gives up the width that the table is too wide by, but not
// less than firstMin. It reports whether the lines fit the width.
func layoutTable(cols []liveColumn, rows [][]string, active []bool, width int, shrink bool, firstMin int) ([]string, bool) {
	var idx []int
	for i := range cols {
		if active[i] {
			idx = append(idx, i)
		}
	}
	all := append([][]string{headsOf(cols)}, rows...)
	widths := make([]int, len(idx))
	for k, i := range idx {
		for _, row := range all {
			cell := row[i]
			if width > 0 && cols[i].most > 0 {
				cell = cutCells(cell, cols[i].most)
			}
			widths[k] = max(widths[k], textCells(cell))
		}
	}
	total := func() int {
		n := 2 * max(len(idx)-1, 0)
		for _, w := range widths {
			n += w
		}
		return n
	}
	if shrink && width > 0 && len(idx) > 0 && total() > width {
		target := widths[0] - (total() - width)
		widths[0] = min(widths[0], max(target, firstMin))
	}
	fits := width <= 0 || total() <= width
	lines := make([]string, 0, len(all))
	for _, row := range all {
		var b strings.Builder
		for k, i := range idx {
			if k > 0 {
				b.WriteString("  ")
			}
			cell := row[i]
			if width > 0 && cols[i].most > 0 {
				cell = cutCells(cell, cols[i].most)
			}
			cell = cutCells(cell, widths[k])
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", max(widths[k]-textCells(cell), 0)))
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	return lines, fits
}

// headsOf returns the headers of the columns.
func headsOf(cols []liveColumn) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.head
	}
	return out
}
