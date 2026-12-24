package cli

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"
)

// liveLog records what the writer and the restore of a terminal did, in order.
type liveLog struct {
	events []string
}

// Write records the bytes of one write.
func (l *liveLog) Write(p []byte) (int, error) {
	l.events = append(l.events, string(p))
	return len(p), nil
}

// text is the output of the writes, in order.
func (l *liveLog) text() string {
	return strings.Join(l.events, "")
}

// fakeLiveTerm is a terminal of a test: its size, and a restore that records
// itself in the log.
type fakeLiveTerm struct {
	cols, rows int
	log        *liveLog
	restored   int
}

// open returns the fake terminal as a liveTerminal.
func (ft *fakeLiveTerm) open(io.Writer) (liveTerminal, error) {
	return liveTerminal{
		size: func() (int, int) { return ft.cols, ft.rows },
		restore: func() error {
			ft.restored++
			ft.log.events = append(ft.log.events, "<restore>")
			return nil
		},
	}, nil
}

// countNext returns a next that is true for n calls, then false.
func countNext(n int) func(context.Context) bool {
	calls := 0
	return func(context.Context) bool {
		calls++
		return calls < n
	}
}

// fixedFrames returns a frame function that gives the lines of each call in
// turn. The last set repeats.
func fixedFrames(sets ...[]string) func(context.Context, int) ([]string, error) {
	i := 0
	return func(_ context.Context, _ int) ([]string, error) {
		idx := min(i, len(sets)-1)
		i++
		return sets[idx], nil
	}
}

func TestLiveDrawsInPlace(t *testing.T) {
	log := &liveLog{}
	ft := &fakeLiveTerm{cols: 80, rows: 24, log: log}
	err := runLive(context.Background(), log, ft.open, countNext(2), fixedFrames([]string{"a", "b"}, []string{"c"}))
	if err != nil {
		t.Fatal(err)
	}
	out := log.text()
	if n := strings.Count(out, liveBegin); n != 1 {
		t.Errorf("liveBegin written %d times, want 1", n)
	}
	if n := strings.Count(out, "\x1b[H"); n != 2 {
		t.Errorf("frames start %d times, want 2", n)
	}
	if strings.Contains(out, "\x1b[2J") {
		t.Error("a frame clears the whole screen")
	}
	if len(log.events) < 3 {
		t.Fatalf("writes = %d, want one for each frame and the end", len(log.events))
	}
	if !strings.HasSuffix(out, liveEnd+"<restore>") {
		t.Errorf("output does not end with liveEnd and the restore: %q", out)
	}
	if ft.restored != 1 {
		t.Errorf("restore ran %d times, want 1", ft.restored)
	}
}

func TestLiveRestoresTheTerminal(t *testing.T) {
	cases := []struct {
		name  string
		frame func(ctx context.Context, width int) ([]string, error)
		next  func(context.Context) bool
	}{
		{
			name:  "the end of the context",
			frame: fixedFrames([]string{"a"}),
			next:  func(context.Context) bool { return false },
		},
		{
			name: "an error of the second frame",
			frame: func() func(context.Context, int) ([]string, error) {
				n := 0
				return func(context.Context, int) ([]string, error) {
					n++
					if n == 2 {
						return nil, errors.New("read failed")
					}
					return []string{"a"}, nil
				}
			}(),
			next: func(context.Context) bool { return true },
		},
		{
			name: "a panic in the second frame",
			frame: func() func(context.Context, int) ([]string, error) {
				n := 0
				return func(context.Context, int) ([]string, error) {
					n++
					if n == 2 {
						panic("the frame broke")
					}
					return []string{"a"}, nil
				}
			}(),
			next: func(context.Context) bool { return true },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := &liveLog{}
			ft := &fakeLiveTerm{cols: 80, rows: 24, log: log}
			func() {
				defer func() { _ = recover() }()
				_ = runLive(context.Background(), log, ft.open, tc.next, tc.frame)
			}()
			if !strings.HasSuffix(log.text(), liveEnd+"<restore>") {
				t.Errorf("output does not end with liveEnd and the restore: %q", log.text())
			}
			if ft.restored != 1 {
				t.Errorf("restore ran %d times, want 1", ft.restored)
			}
		})
	}
}

func TestLiveFirstErrorWritesNothing(t *testing.T) {
	log := &liveLog{}
	ft := &fakeLiveTerm{cols: 80, rows: 24, log: log}
	want := errors.New("the first read failed")
	err := runLive(context.Background(), log, ft.open, countNext(2),
		func(context.Context, int) ([]string, error) { return nil, want })
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if len(log.events) != 1 || log.events[0] != "<restore>" {
		t.Errorf("events = %q, want only the restore", log.events)
	}
	if ft.restored != 1 {
		t.Errorf("restore ran %d times, want 1", ft.restored)
	}
}

// ansi is an escape sequence of a control code.
var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func TestLiveCutsToTheWindow(t *testing.T) {
	log := &liveLog{}
	// The terminal is 21 columns wide, so a line may take 20.
	ft := &fakeLiveTerm{cols: 21, rows: 10, log: log}
	var lines []string
	for i := range 40 {
		lines = append(lines, "a line of the frame number "+strings.Repeat("x", i%3))
	}
	err := runLive(context.Background(), log, ft.open, countNext(1), fixedFrames(lines))
	if err != nil {
		t.Fatal(err)
	}
	out := strings.TrimSuffix(log.text(), liveEnd+"<restore>")
	out = strings.Replace(out, liveBegin, "", 1)
	frame := strings.TrimPrefix(out, "\x1b[H")
	if n := strings.Count(frame, "\r\n"); n != 9 {
		t.Errorf("line feeds = %d, want 9 for 10 rows", n)
	}
	if strings.HasSuffix(strings.TrimSuffix(frame, "\x1b[J"), "\r\n") {
		t.Error("the frame ends with a line feed")
	}
	for _, row := range strings.Split(frame, "\r\n") {
		visible := ansi.ReplaceAllString(row, "")
		if n := textCells(strings.TrimSuffix(visible, "\x1b[J")); n > 20 {
			t.Errorf("line %q is %d columns, want at most 20", visible, n)
		}
	}
}

func TestLiveFollowsTheSize(t *testing.T) {
	log := &liveLog{}
	sizes := []int{40, 20}
	calls := 0
	term := liveTerminal{
		size: func() (int, int) {
			calls++
			return sizes[min(calls-1, len(sizes)-1)], 10
		},
		restore: func() error { return nil },
	}
	var widths []int
	frame := func(_ context.Context, width int) ([]string, error) {
		widths = append(widths, width)
		return []string{"a"}, nil
	}
	err := runLive(context.Background(), log, func(io.Writer) (liveTerminal, error) { return term, nil },
		countNext(2), frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(widths) != 2 || widths[0] != 39 || widths[1] != 19 {
		t.Errorf("widths = %v, want [39 19]", widths)
	}
}

func TestFitTable(t *testing.T) {
	cols := []liveColumn{
		{head: "MODEL"},
		{head: "STATE"},
		{head: "RECIPE", drop: 2, most: 16},
		{head: "PINNED", drop: 1},
		{head: "IN FLIGHT", drop: 4},
		{head: "LAST SPEED", drop: 3},
	}
	rows := [][]string{{"Sourdough 7B Long Name", "ready", "long-context-recipe", "yes", "2", "41.3 tok/s"}}
	headers := []string{"PINNED", "RECIPE", "LAST SPEED", "IN FLIGHT"}

	t.Run("no limit keeps every column", func(t *testing.T) {
		head := fitTable(cols, rows, 20, 0)[0]
		for _, h := range headers {
			if !strings.Contains(head, h) {
				t.Errorf("header %q lacks %s", head, h)
			}
		}
	})
	t.Run("the columns go in the drop order", func(t *testing.T) {
		// The headers are in drop order: PINNED goes first. A column that
		// is shown has every later column of the order shown too.
		for width := 80; width >= 20; width-- {
			head := fitTable(cols, rows, 20, width)[0]
			present := make([]bool, len(headers))
			for i, h := range headers {
				present[i] = strings.Contains(head, h)
			}
			for i := range present {
				for j := i + 1; j < len(present); j++ {
					if present[i] && !present[j] {
						t.Errorf("width %d: %s is shown without %s", width, headers[i], headers[j])
					}
				}
			}
		}
	})
	t.Run("no line is wider than the width", func(t *testing.T) {
		for width := 80; width >= 30; width-- {
			for _, line := range fitTable(cols, rows, 20, width) {
				if n := textCells(line); n > width {
					t.Errorf("width %d: line %q is %d columns", width, line, n)
				}
			}
		}
	})
	t.Run("the first column shrinks before a column goes", func(t *testing.T) {
		// The full table is 78 columns. One column less than that shrinks the
		// first column by one, and no column goes.
		lines := fitTable(cols, rows, 20, 77)
		for _, h := range headers {
			if !strings.Contains(lines[0], h) {
				t.Errorf("at 77 columns, header %q lacks %s", lines[0], h)
			}
		}
		if strings.Contains(lines[1], "Sourdough 7B Long Name") {
			t.Errorf("at 77 columns, the first column did not shrink: %q", lines[1])
		}
	})
}

func TestCutCells(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{name: "fits", in: "abc", width: 5, want: "abc"},
		{name: "no limit", in: "abcdef", width: 0, want: "abcdef"},
		{name: "two columns, no dots", in: "abcdef", width: 2, want: "ab"},
		{name: "three columns, no dots", in: "abcdef", width: 3, want: "abc"},
		{name: "five columns, with dots", in: "abcdef", width: 5, want: "ab..."},
		{name: "a wide rune at the cut", in: "中文字", width: 5, want: "中..."},
		{name: "a wide rune that does not fit", in: "中文字", width: 4, want: "..."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cutCells(tc.in, tc.width); got != tc.want {
				t.Errorf("cutCells(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
		})
	}
}
