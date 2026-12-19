package proc

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// stepClock lets a test run a follower one sleep at a time. The follower
// stops in each sleep until the test lets it go on.
type stepClock struct {
	// asleep gets a value when the follower begins a sleep.
	asleep chan struct{}
	// wake ends the sleep.
	wake chan struct{}
}

func (c *stepClock) now() time.Time { return time.Time{} }

func (c *stepClock) sleep(ctx context.Context, _ time.Duration) error {
	select {
	case c.asleep <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-c.wake:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// followRun is a follower that the test moves forward step by step.
type followRun struct {
	t     *testing.T
	path  string
	clock *stepClock
	stop  context.CancelFunc
	done  chan error

	mu    sync.Mutex
	lines []string
	// onLine runs for each line, on the goroutine of the follower.
	onLine func(line string)
}

// startFollow starts a follower on the file "engine.log" in a new folder and
// waits until its first look is over. The file is not made.
func startFollow(t *testing.T, opts FollowOptions) *followRun {
	t.Helper()
	return startFollowOn(t, filepath.Join(t.TempDir(), "engine.log"), opts, nil)
}

func startFollowOn(t *testing.T, path string, opts FollowOptions, onLine func(string)) *followRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &followRun{
		t:      t,
		path:   path,
		clock:  &stepClock{asleep: make(chan struct{}), wake: make(chan struct{})},
		stop:   cancel,
		done:   make(chan error, 1),
		onLine: onLine,
	}
	go func() {
		r.done <- follow(ctx, r.clock, path, opts, func(line string) {
			r.mu.Lock()
			r.lines = append(r.lines, line)
			r.mu.Unlock()
			if r.onLine != nil {
				r.onLine(line)
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(waitLimit):
			t.Error("the follower did not return after its context ended")
		}
	})
	r.waitAsleep()
	return r
}

// waitAsleep waits until the follower has read all it can and sleeps.
func (r *followRun) waitAsleep() {
	r.t.Helper()
	select {
	case <-r.clock.asleep:
	case err := <-r.done:
		r.done <- err
		r.t.Fatalf("the follower returned: %v", err)
	case <-time.After(waitLimit):
		r.t.Fatal("the follower did not come to its sleep")
	}
}

// step lets the follower look at the file again. It returns the lines that
// the follower has given out since the step before.
func (r *followRun) step() []string {
	r.t.Helper()
	select {
	case r.clock.wake <- struct{}{}:
	case <-time.After(waitLimit):
		r.t.Fatal("the follower does not sleep")
	}
	r.waitAsleep()
	return r.take()
}

// take returns the lines that came since the last call, and forgets them.
func (r *followRun) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := r.lines
	r.lines = nil
	return lines
}

// expect lets the follower look once and compares the new lines.
func (r *followRun) expect(what string, want ...string) {
	r.t.Helper()
	if got := r.step(); !slices.Equal(got, want) {
		r.t.Fatalf("%s: the follower gave %q, want %q", what, got, want)
	}
}

// write appends text to the followed file, and makes the file when it is
// missing.
func (r *followRun) write(text string) {
	r.t.Helper()
	appendTo(r.t, r.path, text)
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFollowGivesTheLinesAsTheyAreWritten(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	if got := r.take(); len(got) != 0 {
		t.Fatalf("the follower gave %q for a file that does not exist", got)
	}
	r.expect("no file yet")

	r.write("first\nsecond\n")
	r.expect("two lines", "first", "second")
	r.expect("nothing new")

	r.write("third\n")
	r.expect("one more line", "third")
}

func TestFollowGivesAProgressLineWhenItsCarriageReturnIsWritten(t *testing.T) {
	r := startFollow(t, FollowOptions{})

	r.write("loading 10%\r")
	r.expect("first state", "loading 10%")
	r.write("loading 55%\r")
	r.expect("second state", "loading 55%")
	r.write("loading 100%\r")
	r.expect("last state", "loading 100%")
	// The newline belongs to the carriage return before it. It ends no
	// line of its own.
	r.write("\nready\n")
	r.expect("after the display", "ready")
	r.write("\n")
	r.expect("a newline alone", "")
}

func TestFollowHoldsALineUntilItsEnd(t *testing.T) {
	r := startFollow(t, FollowOptions{})

	r.write("the line is not ")
	r.expect("half a line")
	r.write("complete")
	r.expect("still no end")
	r.write(" yet\nnext ")
	r.expect("the end came", "the line is not complete yet")
	r.write("line\r\n")
	r.expect("the second line", "next line")

	// A character can come in two writes.
	r.write("caf\xc3")
	r.expect("half a character")
	r.write("\xa9\n")
	r.expect("the whole character", "caf\u00e9")

	r.write("bad \xff byte\n")
	r.expect("a byte that is not UTF-8", "bad \uFFFD byte")
}

func TestFollowStartsAtTheEndOfTheFile(t *testing.T) {
	tests := []struct {
		name string
		// before is in the file when Follow starts.
		before  string
		backlog int
		// first is what the first look gives.
		first []string
		// after is written then, and gives the lines in then.
		after string
		then  []string
	}{
		{"no backlog", "old 1\nold 2\n", 0, nil, "new\n", []string{"new"}},
		{"a backlog of two lines", "old 1\nold 2\nold 3\n", 2, []string{"old 2", "old 3"}, "new\n", []string{"new"}},
		{"a backlog larger than the file", "old 1\nold 2\n", 50, []string{"old 1", "old 2"}, "new\n", []string{"new"}},
		{"the largest backlog", "old 1\nold 2\n", math.MaxInt, []string{"old 1", "old 2"}, "new\n", []string{"new"}},
		{"a negative backlog", "old 1\nold 2\n", -4, nil, "new\n", []string{"new"}},
		{"a backlog and an empty file", "", 5, nil, "new\n", []string{"new"}},
		// The line that is open at the start comes out whole.
		{"an open line and no backlog", "old\nhalf a ", 0, nil, "line\nnew\n", []string{"half a line", "new"}},
		{"an open line and a backlog", "old 1\nold 2\nhalf a ", 1, []string{"old 2"}, "line\n", []string{"half a line"}},
		{"only an open line", "half a ", 3, nil, "line\n", []string{"half a line"}},
		// The file ends with half of a line end.
		{"a carriage return at the end", "old\r", 0, nil, "\nnew\n", []string{"new"}},
		{"a carriage return at the end, with a backlog", "old\r", 5, []string{"old"}, "\nnew\n", []string{"new"}},
		{"progress lines in the backlog", "1%\r2%\r3%\r", 2, []string{"2%", "3%"}, "4%\r", []string{"4%"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeLog(t, tt.before)
			r := startFollowOn(t, path, FollowOptions{Backlog: tt.backlog}, nil)
			if got := r.take(); !slices.Equal(got, tt.first) {
				t.Fatalf("the first look gave %q, want %q", got, tt.first)
			}
			r.expect("nothing new")
			r.write(tt.after)
			r.expect("after the write", tt.then...)
		})
	}
}

func TestFollowReadsAFileThatIsMadeLaterFromItsStart(t *testing.T) {
	// The backlog is about the content at the start. A file that comes
	// later is new as a whole.
	for _, backlog := range []int{0, 1} {
		r := startFollow(t, FollowOptions{Backlog: backlog})
		r.expect("no file yet")
		r.write("one\ntwo\nthree\n")
		r.expect("the new file", "one", "two", "three")
	}
}

func TestFollowGoesOnWhenTheFileIsEmptied(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	r.write("one\ntwo\nopen")
	r.expect("before", "one", "two")

	if err := os.Truncate(r.path, 0); err != nil {
		t.Fatal(err)
	}
	r.write("new\n")
	// The open line of the old content comes out first. It has no end
	// any more.
	r.expect("after the file was emptied", "open", "new")
	r.write("more\n")
	r.expect("and on", "more")

	// The same when the look falls between the cut and the next write.
	if err := os.Truncate(r.path, 0); err != nil {
		t.Fatal(err)
	}
	r.expect("an empty file")
	r.write("again\n")
	r.expect("after the second cut", "again")
}

func TestFollowGoesOnWhenAnotherFileTakesThePlace(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	r.write("one\nopen")
	r.expect("before", "one")

	// The new file is longer than the old one. Only the identity of the
	// file shows that the content is new.
	fresh := r.path + ".new"
	appendTo(t, fresh, "fresh 1\nfresh 2\nfresh 3\n")
	if err := os.Rename(fresh, r.path); err != nil {
		t.Fatalf("put the new file in place: %v", err)
	}
	r.expect("after the new file", "open", "fresh 1", "fresh 2", "fresh 3")
	r.write("fresh 4\n")
	r.expect("and on", "fresh 4")
}

func TestFollowGoesOnWhenTheFileIsRemovedAndMadeAgain(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	r.write("one\nopen")
	r.expect("before", "one")

	// The follower holds the file open only during a look, so the file
	// can be removed, on Windows too.
	if err := os.Remove(r.path); err != nil {
		t.Fatalf("remove the followed file: %v", err)
	}
	r.expect("the file is gone", "open")
	r.expect("still gone")

	// The new file is longer than the old one was.
	r.write("again 1\nagain 2\nagain 3\n")
	r.expect("the file is back", "again 1", "again 2", "again 3")
}

func TestFollowHoldsNoFileWhileItGivesOutLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	moved := path + ".1"
	var moveErr error
	rotate := func(line string) {
		// A reader that rotates the log when it sees a line. The rename
		// fails on Windows while any handle of the file is open.
		if line == "rotate now" {
			moveErr = os.Rename(path, moved)
		}
	}
	r := startFollowOn(t, path, FollowOptions{}, rotate)

	r.write("before\nrotate now\nafter\n")
	r.expect("the lines before the rename", "before", "rotate now", "after")
	if moveErr != nil {
		t.Fatalf("the rename during emit failed: %v", moveErr)
	}
	r.write("in the new file\n")
	r.expect("the new file", "in the new file")
}

func TestFollowCatchesUpWithALargeWrite(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	var content strings.Builder
	var want []string
	for n := 0; content.Len() < 5*readBlock; n++ {
		line := fmt.Sprintf("line %d of a write that is larger than one read", n)
		want = append(want, line)
		content.WriteString(line + "\n")
	}
	r.write(content.String())

	// One look is not enough for the content. The follower does not sleep
	// between the reads.
	got := r.step()
	if !slices.Equal(got, want) {
		t.Fatalf("the follower gave %d lines before its next sleep, want all %d", len(got), len(want))
	}
}

func TestFollowReturnsWhenItsContextEnds(t *testing.T) {
	r := startFollow(t, FollowOptions{})
	r.write("one\nopen")
	r.expect("before", "one")

	r.stop()
	select {
	case err := <-r.done:
		r.done <- err
		if err != nil {
			t.Errorf("Follow returned %v, want nil", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("Follow did not return")
	}
	// The open line never got its end, so it does not come out.
	if got := r.take(); len(got) != 0 {
		t.Errorf("the follower gave %q when it ended", got)
	}
}

func TestFollowGivesUpWhenTheFileCannotBeRead(t *testing.T) {
	// A folder can be opened but not read as a file.
	dir := t.TempDir()
	clk := newFakeClock()
	start := clk.now()
	const poll = 250 * time.Millisecond

	err := follow(context.Background(), clk, dir, FollowOptions{Poll: poll}, func(line string) {
		t.Errorf("the follower gave the line %q", line)
	})
	if err == nil {
		t.Fatal("Follow returned nil for a path that cannot be read")
	}
	if !strings.Contains(err.Error(), "follow the log") {
		t.Errorf("the error does not say what was being done: %v", err)
	}
	// Each failed look but the last is followed by a sleep.
	if got, want := clk.now().Sub(start), (followFailures-1)*poll; got != want {
		t.Errorf("Follow slept for %v before it gave up, want %v", got, want)
	}
}

func TestFollowUsesItsDefaultPollTime(t *testing.T) {
	clk := newFakeClock()
	start := clk.now()
	err := follow(context.Background(), clk, t.TempDir(), FollowOptions{}, func(string) {})
	if err == nil {
		t.Fatal("Follow returned nil for a path that cannot be read")
	}
	if got, want := clk.now().Sub(start), (followFailures-1)*defaultFollowPoll; got != want {
		t.Errorf("Follow slept for %v, want %v", got, want)
	}
}

func TestFollowWithTheRealClock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines := make(chan string, 8)
	done := make(chan error, 1)
	go func() {
		// With the backlog, the line comes out also when the first look of
		// the follower is later than the write.
		opts := FollowOptions{Backlog: 10, Poll: 5 * time.Millisecond}
		done <- Follow(ctx, path, opts, func(line string) { lines <- line })
	}()

	time.Sleep(50 * time.Millisecond)
	appendTo(t, path, "hello\r")
	select {
	case got := <-lines:
		if got != "hello" {
			t.Errorf("Follow gave %q, want %q", got, "hello")
		}
	case <-time.After(waitLimit):
		t.Fatal("Follow did not give the line")
	}
	appendTo(t, path, "again\n")
	select {
	case got := <-lines:
		if got != "again" {
			t.Errorf("Follow gave %q, want %q", got, "again")
		}
	case <-time.After(waitLimit):
		t.Fatal("Follow did not give the second line")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Follow returned %v, want nil", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("Follow did not return after its context ended")
	}
}
