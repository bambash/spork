package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// watchFleet is a fleet of a test whose list and stream the test sets. Its
// stream sends hello when it opens, then the events that the test sends, and
// it ends when the test sends the error of its end.
type watchFleet struct {
	*fakeFleet

	mu    sync.Mutex
	insts []apitypes.Instance
	err   error
	reads int
	// streams counts the streams that were opened.
	streams int
	// quiet keeps the stream from sending hello, so that a test can count the
	// reads of the list exactly.
	quiet bool
	// hang makes each read of the list wait for its context; hung gets a value
	// when a read starts that waits.
	hang bool
	hung chan struct{}

	// policyFails is the number of the next reads of the policy that fail.
	policyFails int
	policyReads int

	events    chan client.Event
	streamEnd chan error
}

func newWatchFleet(insts ...apitypes.Instance) *watchFleet {
	return &watchFleet{
		fakeFleet: &fakeFleet{models: demoModels()},
		insts:     insts,
		hung:      make(chan struct{}, 1),
		events:    make(chan client.Event),
		streamEnd: make(chan error),
	}
}

// set replaces the list that the next read gives.
func (f *watchFleet) set(insts ...apitypes.Instance) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.insts = insts
}

// setErr replaces the error that the next read gives.
func (f *watchFleet) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// setQuiet sets whether the streams that open next send hello.
func (f *watchFleet) setQuiet(quiet bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quiet = quiet
}

// counts returns the reads of the list and the streams that were opened.
func (f *watchFleet) counts() (reads, streams int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads, f.streams
}

// Fleet answers the list that the test holds, or waits for its context.
func (f *watchFleet) Fleet(ctx context.Context) ([]apitypes.Instance, error) {
	f.mu.Lock()
	f.reads++
	hang := f.hang
	f.mu.Unlock()
	if hang {
		f.hung <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.insts, f.err
}

// FleetPolicy answers the policy that the test holds, and fails the reads that
// the test asks for.
func (f *watchFleet) FleetPolicy(context.Context) (apitypes.FleetPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policyReads++
	if f.policyFails > 0 {
		f.policyFails--
		return apitypes.FleetPolicy{}, errors.New("the policy does not answer")
	}
	return f.policy, nil
}

// Events is the stream of the test.
func (f *watchFleet) Events(ctx context.Context, _ []string, each func(client.Event)) error {
	f.mu.Lock()
	f.streams++
	quiet := f.quiet
	f.mu.Unlock()
	if !quiet {
		each(client.Event{Topic: apitypes.TopicHello, Data: json.RawMessage(`{"version":"x1"}`)})
	}
	for {
		select {
		case ev := <-f.events:
			each(ev)
		case err := <-f.streamEnd:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// frameWriter sends each write, which is one frame, to a channel.
type frameWriter struct {
	frames chan string
}

// Write sends the frame.
func (w frameWriter) Write(p []byte) (int, error) {
	w.frames <- string(p)
	return len(p), nil
}

// watchRun is one run of spork ps --watch, started in a goroutine, with the
// clock, the ticks and the Ctrl+C of the test.
type watchRun struct {
	t          *testing.T
	f          *watchFleet
	term       *fakeLiveTerm
	frames     chan string
	ticks      chan time.Time
	interrupts chan struct{}
	done       chan error
	stderr     bytes.Buffer

	mu    sync.Mutex
	clock time.Time
}

// startWatch runs spork ps --watch on the fleet of the test. A terminal that
// takes control codes is fake, unless open says otherwise.
func startWatch(t *testing.T, f *watchFleet, all bool, open func(io.Writer) (liveTerminal, error)) *watchRun {
	t.Helper()
	log := &liveLog{}
	w := &watchRun{
		t:          t,
		f:          f,
		term:       &fakeLiveTerm{cols: 80, rows: 24, log: log},
		frames:     make(chan string, 1024),
		ticks:      make(chan time.Time),
		interrupts: make(chan struct{}),
		done:       make(chan error, 1),
		clock:      testNow,
	}
	if open == nil {
		open = w.term.open
	}
	deps := &serveDeps{
		layout:     func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:        func(config.Layout) (fleetAPI, error) { return f, nil },
		now:        w.now,
		open:       open,
		ticks:      func() (<-chan time.Time, func()) { return w.ticks, func() {} },
		interrupts: func() (<-chan struct{}, func()) { return w.interrupts, func() {} },
		isTerminal: func(any) bool { return true },
	}
	go func() {
		w.done <- runPsWatch(context.Background(), deps, all, frameWriter{w.frames}, &w.stderr)
	}()
	return w
}

// now returns the clock of the test.
func (w *watchRun) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clock
}

// setClock moves the clock of the test.
func (w *watchRun) setClock(at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = at
}

// event sends one event to the stream of the test. The stream must be open.
func (w *watchRun) event(topic string) {
	w.t.Helper()
	select {
	case w.f.events <- client.Event{Topic: topic, Data: json.RawMessage(`{}`)}:
	case <-time.After(processWait):
		w.t.Fatal("the stream did not take the event")
	}
}

// tick sends one tick of the second.
func (w *watchRun) tick() {
	w.t.Helper()
	select {
	case w.ticks <- w.now():
	case <-time.After(processWait):
		w.t.Fatal("the view did not take the tick")
	}
}

// interrupt sends one Ctrl+C.
func (w *watchRun) interrupt() {
	w.t.Helper()
	select {
	case w.interrupts <- struct{}{}:
	case <-time.After(processWait):
		w.t.Fatal("the view did not take the interrupt")
	}
}

// wait returns the first frame that holds what want accepts. It fails when the
// view ends first.
func (w *watchRun) wait(want func(string) bool) string {
	w.t.Helper()
	for {
		select {
		case fr := <-w.frames:
			if want(fr) {
				return fr
			}
		case err := <-w.done:
			w.t.Fatalf("the view ended before the frame came: %v", err)
		case <-time.After(processWait):
			w.t.Fatal("no frame came in time")
		}
	}
}

// end waits for the command to return, and returns its error.
func (w *watchRun) end() error {
	w.t.Helper()
	select {
	case err := <-w.done:
		return err
	case <-time.After(processWait):
		w.t.Fatal("the view did not end")
		return nil
	}
}

// has returns a check that a frame holds every text.
func has(texts ...string) func(string) bool {
	return func(fr string) bool {
		for _, s := range texts {
			if !strings.Contains(fr, s) {
				return false
			}
		}
		return true
	}
}

// readyAt returns a ready instance of the model, which became ready a minute
// before the clock of the tests.
func readyAt(id, model string) apitypes.Instance {
	return readyInst(id, model)
}

func TestPsWatchShowsALoadASwapAndAnUnload(t *testing.T) {
	const mirepoix, brioche = "demo-mirepoix-9b", "demo-brioche-27b"
	loading := fleetInst("i-m1", mirepoix, apitypes.InstanceLoading)
	loading.Progress = progressOf(0.42)
	f := newWatchFleet()
	w := startWatch(t, f, false, nil)
	w.wait(has("No model is loaded."))

	f.set(loading)
	w.event(apitypes.TopicFleetInstance)
	w.wait(has("loading 42%"))

	f.set(readyAt("i-m1", mirepoix))
	w.event(apitypes.TopicFleetInstance)
	w.wait(has("demo-mirepoix-9b", "ready"))

	// A swap: the new model waits in the queue while the old one still answers.
	queued := fleetInst("i-b1", brioche, apitypes.InstanceQueued)
	queued.Replaces = &apitypes.InstanceReplaces{Instance: "i-m1", Model: mirepoix, ModelName: "demo-mirepoix-9b"}
	f.set(queued, readyAt("i-m1", mirepoix))
	w.event(apitypes.TopicFleetInstance)
	w.wait(has("queued"))

	f.set(readyAt("i-b1", brioche))
	w.event(apitypes.TopicFleetInstance)
	w.wait(has("demo-brioche-27b", "ready"))

	f.set()
	w.event(apitypes.TopicFleetInstance)
	w.wait(has("No model is loaded. Load one with spork load MODEL."))

	w.interrupt()
	if code := exitOf(w.end()); code != exitInterrupted {
		t.Errorf("exit code = %d, want %d", code, exitInterrupted)
	}
}

func TestPsWatchRestoresTheTerminalAtCtrlC(t *testing.T) {
	t.Run("between two frames", func(t *testing.T) {
		f := newWatchFleet()
		w := startWatch(t, f, false, nil)
		w.wait(has("No model is loaded."))
		w.interrupt()
		err := w.end()
		if code := exitOf(err); code != exitInterrupted {
			t.Errorf("exit code = %d, want %d", code, exitInterrupted)
		}
		if err.Error() != "" {
			t.Errorf("the interrupt printed %q, want no text", err.Error())
		}
		if w.stderr.Len() != 0 {
			t.Errorf("standard error = %q, want none", w.stderr.String())
		}
		if w.term.restored != 1 {
			t.Errorf("the terminal was restored %d times, want 1", w.term.restored)
		}
	})
	t.Run("while a read of the fleet hangs", func(t *testing.T) {
		f := newWatchFleet()
		f.hang = true
		w := startWatch(t, f, false, nil)
		select {
		case <-f.hung:
		case <-time.After(processWait):
			t.Fatal("the read of the fleet did not start")
		}
		w.interrupt()
		if code := exitOf(w.end()); code != exitInterrupted {
			t.Errorf("exit code = %d, want %d", code, exitInterrupted)
		}
		if w.term.restored != 1 {
			t.Errorf("the terminal was restored %d times, want 1", w.term.restored)
		}
	})
}

func TestPsWatchTicksMoveTheTimeOnly(t *testing.T) {
	f := newWatchFleet(readyAt("i-m1", "demo-mirepoix-9b"))
	f.quiet = true // Without hello, the only read is the first one.
	w := startWatch(t, f, false, nil)
	w.wait(has("demo-mirepoix-9b", " 1m"))
	before, _ := f.counts()

	w.setClock(testNow.Add(2 * time.Minute))
	w.tick()
	w.wait(has("demo-mirepoix-9b", "3m"))
	if after, _ := f.counts(); after != before {
		t.Errorf("a tick read the list %d times, want none", after-before)
	}
	w.interrupt()
	w.end()
}

func TestPsWatchOpensALostStreamAgain(t *testing.T) {
	f := newWatchFleet()
	f.quiet = true // Without hello, the reads are the ones of the test.
	w := startWatch(t, f, false, nil)
	w.wait(has("No model is loaded."))

	// The stream ends without an error. Nothing reads until a tick opens it
	// again. The view may not have seen the end yet when a tick comes, so the
	// test sends ticks until the stream is open.
	f.streamEnd <- nil
	f.set(readyAt("i-m1", "demo-mirepoix-9b"))
	f.setQuiet(false)
	for i := 0; ; i++ {
		w.tick()
		// Yield, so that the goroutine of the new stream can start.
		runtime.Gosched()
		if _, streams := f.counts(); streams == 2 {
			break
		}
		if i == 1000 {
			t.Fatal("the stream did not open again at a tick")
		}
	}
	w.wait(has("demo-mirepoix-9b", "ready"))
	if _, streams := f.counts(); streams != 2 {
		t.Errorf("streams opened = %d, want 2", streams)
	}
	w.interrupt()
	w.end()
}

func TestPsWatchSaysThatSporkStopped(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "the daemon is gone", err: client.ErrNotRunning},
		{name: "the daemon refuses a new stream", err: &client.Error{
			Status: http.StatusServiceUnavailable, Code: apitypes.CodeNotAvailable, Message: "Spork is stopping."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWatchFleet()
			w := startWatch(t, f, false, nil)
			w.wait(has("No model is loaded."))
			f.streamEnd <- tc.err
			err := w.end()
			if code := exitOf(err); code != exitNotRunning {
				t.Errorf("exit code = %d, want %d", code, exitNotRunning)
			}
			if !strings.HasPrefix(err.Error(), psWatchLost) || !strings.Contains(err.Error(), "[not_running]") {
				t.Errorf("the error = %q", err.Error())
			}
			if w.term.restored != 1 {
				t.Errorf("the terminal was restored %d times, want 1", w.term.restored)
			}
		})
	}
}

func TestPsWatchStaysWhileSporkIsBusy(t *testing.T) {
	t.Run("the stream does not answer", func(t *testing.T) {
		f := newWatchFleet(readyAt("i-m1", "demo-mirepoix-9b"))
		f.quiet = true
		w := startWatch(t, f, false, nil)
		w.wait(has("demo-mirepoix-9b"))

		f.streamEnd <- client.ErrNoAnswer
		w.wait(has("demo-mirepoix-9b", psWatchBusy))

		f.setQuiet(false)
		w.tick() // The stream opens again, and its hello reads the list.
		w.wait(func(fr string) bool {
			return !strings.Contains(fr, psWatchBusy) && strings.Contains(fr, "demo-mirepoix-9b")
		})
		w.interrupt()
		w.end()
	})
	t.Run("the read does not answer", func(t *testing.T) {
		f := newWatchFleet(readyAt("i-m1", "demo-mirepoix-9b"))
		w := startWatch(t, f, false, nil)
		w.wait(has("demo-mirepoix-9b"))

		f.setErr(client.ErrNoAnswer)
		w.event(apitypes.TopicFleetInstance)
		w.wait(has("demo-mirepoix-9b", psWatchBusy))

		f.setErr(nil)
		w.tick() // The failed read is tried again.
		w.wait(func(fr string) bool {
			return !strings.Contains(fr, psWatchBusy) && strings.Contains(fr, "demo-mirepoix-9b")
		})
		w.interrupt()
		w.end()
	})
}

func TestPsWatchErrorsBeforeTheFirstList(t *testing.T) {
	cases := []struct {
		name string
		err  error
		exit int
	}{
		{name: "the daemon is not running", err: client.ErrNotRunning, exit: exitNotRunning},
		{name: "the daemon does not answer", err: client.ErrNoAnswer, exit: exitNoAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWatchFleet()
			f.setErr(tc.err)
			w := startWatch(t, f, false, nil)
			err := w.end()
			if code := exitOf(err); code != tc.exit {
				t.Errorf("exit code = %d, want %d (%v)", code, tc.exit, err)
			}
			if len(w.frames) != 0 {
				t.Errorf("%d frames were drawn before the first list", len(w.frames))
			}
		})
	}
}

func TestPsWatchUsage(t *testing.T) {
	deps := func(f *fakeFleet, tty bool) *serveDeps {
		d := fakeServeDeps(f)
		d.isTerminal = func(any) bool { return tty }
		return d
	}
	cases := []struct {
		name string
		tty  bool
		args []string
	}{
		{name: "with --json", tty: true, args: []string{"--watch", "--json"}},
		{name: "without a terminal", tty: false, args: []string{"--watch"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFleet{models: demoModels()}
			got := runCmd(t, newPsCmd(deps(f, tc.tty)), tc.args...)
			got.wantCode(t, ExitUsage)
			if got.stdout != "" {
				t.Errorf("stdout = %q, want none", got.stdout)
			}
			if f.fleetCalls != 0 {
				t.Errorf("the command read the list %d times, want none", f.fleetCalls)
			}
		})
	}
}

func TestPsWatchPrintsNoTextOfTheEngine(t *testing.T) {
	const sentinel = "SENTINEL-engine-text"
	loading := fleetInst("i-m1", "demo-mirepoix-9b", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.1)
	loading.Detail = sentinel
	failed := failedInst("i-b1", "demo-brioche-27b", &apitypes.InstanceFailure{
		Code: "load_failed", Message: sentinel, LogTail: []string{sentinel}})
	ready := readyAt("i-r1", "demo-mirepoix-9b")
	ready.ServedName = "x1\x1b[31m"
	for _, all := range []bool{false, true} {
		l := psList{fleet: []apitypes.Instance{loading, failed, ready}, pinsKnown: true}
		frame, err := psFrame(l, all, false, testNow, 80)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(frame, "\n")
		if strings.Contains(text, sentinel) {
			t.Errorf("all=%v: the frame holds the text of the engine:\n%s", all, text)
		}
		assertNoEscape(t, text)
		if !strings.Contains(text, `x1\u001b[31m`) {
			t.Errorf("all=%v: the escape is not shown as a plain escape:\n%s", all, text)
		}
	}

	f := newWatchFleet(loading, failed)
	w := startWatch(t, f, true, nil)
	w.wait(has("demo-brioche-27b", "failed"))
	w.interrupt()
	w.end()
	for {
		select {
		case fr := <-w.frames:
			if strings.Contains(fr, sentinel) {
				t.Fatalf("a frame holds the text of the engine:\n%s", fr)
			}
			continue
		default:
		}
		break
	}
}

func TestPsWatchWithoutControlCodesPrintsOnce(t *testing.T) {
	f := newWatchFleet(readyAt("i-m1", "demo-mirepoix-9b"))
	w := startWatch(t, f, false, func(io.Writer) (liveTerminal, error) {
		return liveTerminal{}, errNoLive
	})
	if err := w.end(); err != nil {
		t.Fatalf("the list printed once, but the command ended with %v", err)
	}
	if w.stderr.String() != psWatchPlain+"\n" {
		t.Errorf("standard error = %q, want the one line that says why", w.stderr.String())
	}
	var out strings.Builder
	for len(w.frames) > 0 {
		out.WriteString(<-w.frames)
	}
	if !strings.Contains(out.String(), "demo-mirepoix-9b") || strings.Contains(out.String(), "\x1b") {
		t.Errorf("stdout = %q, want the plain list", out.String())
	}
}

func TestFoldLines(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		width int
		want  string
	}{
		{name: "no limit", text: "aa bb cc", width: 0, want: "aa bb cc"},
		{name: "a width of 80 keeps a short line", text: "aa bb cc\n", width: 80, want: "aa bb cc\n"},
		{name: "a width of 20 breaks at a space", text: "aaaa bbbb cccc dddd eeee ffff", width: 20,
			want: "aaaa bbbb cccc dddd\neeee ffff\n"},
		{name: "a word wider than the width stays whole", text: "abcdefghij kl", width: 4,
			want: "abcdefghij\nkl\n"},
		{name: "each line folds on its own", text: "aa bb\ncc dd", width: 5, want: "aa bb\ncc dd\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := foldLines(tc.text, tc.width); got != tc.want {
				t.Errorf("foldLines = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPsWatchAgainstDemoDaemon runs the live view against a demo daemon of this
// process: a load, a swap and an unload each reach the view.
func TestPsWatchAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2})
	setModelOptions(t, d, "demo-brioche-27b", map[string]any{"load-time": 0.2})

	log := &liveLog{}
	term := &fakeLiveTerm{cols: 80, rows: 24, log: log}
	frames := make(chan string, 1024)
	interrupts := make(chan struct{})
	deps := fastDeps()
	deps.open = term.open
	deps.isTerminal = func(any) bool { return true }
	deps.ticks = func() (<-chan time.Time, func()) { return make(chan time.Time), func() {} }
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupts, func() {} }
	done := make(chan error, 1)
	go func() { done <- runPsWatch(context.Background(), deps, false, frameWriter{frames}, io.Discard) }()
	w := &watchRun{t: t, frames: frames, done: done, interrupts: interrupts}

	runLoad := func(args ...string) {
		t.Helper()
		got := runCmd(t, newLoadCmd(fastDeps()), args...)
		got.wantCode(t, ExitOK)
	}
	runLoad("demo-mirepoix-9b")
	w.wait(has("demo-mirepoix-9b", "ready"))

	// The test daemon has one engine port, so a swap cannot run here. The fake
	// of the other test covers the swap.
	got := runCmd(t, newUnloadCmd(fastDeps()), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	w.wait(has("No model is loaded."))

	runLoad("demo-brioche-27b")
	w.wait(has("demo-brioche-27b", "ready"))

	got = runCmd(t, newUnloadCmd(fastDeps()), "demo-brioche-27b")
	got.wantCode(t, ExitOK)
	w.wait(has("No model is loaded."))

	w.interrupt()
	if code := exitOf(w.end()); code != exitInterrupted {
		t.Errorf("exit code = %d, want %d", code, exitInterrupted)
	}
	if term.restored != 1 {
		t.Errorf("the terminal was restored %d times, want 1", term.restored)
	}
}

// TestPsWatchReadsThePolicyAgainAtTheTick checks that a policy that does not
// answer is read again at the next tick, and that the pin shows once it answers.
// A tick after that reads nothing.
func TestPsWatchReadsThePolicyAgainAtTheTick(t *testing.T) {
	f := newWatchFleet(readyAt("i-m1", "demo-mirepoix-9b"))
	f.quiet = true
	f.policy = apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}}
	f.policyFails = 1
	w := startWatch(t, f, false, nil)
	w.wait(has("demo-mirepoix-9b", "?"))

	w.tick()
	w.wait(has("demo-mirepoix-9b", "yes"))
	reads, _ := f.counts()

	w.setClock(testNow.Add(time.Minute))
	w.tick()
	w.wait(has("demo-mirepoix-9b", "2m"))
	if after, _ := f.counts(); after != reads {
		t.Errorf("a tick with known pins read the list %d times, want none", after-reads)
	}
	w.interrupt()
	w.end()
}

// TestPsWatchReadsTheListOncePerTickWhileTheStreamBreaks checks a stream that
// breaks before its first event, again and again. Each tick reads the list once,
// the new list shows, and the stream end itself reads nothing.
func TestPsWatchReadsTheListOncePerTickWhileTheStreamBreaks(t *testing.T) {
	f := newWatchFleet()
	f.quiet = true // A stream without hello: its first event never comes.
	w := startWatch(t, f, false, nil)
	w.wait(has("No model is loaded."))

	for i, model := range []string{"demo-mirepoix-9b", "demo-brioche-27b", "demo-mirepoix-9b"} {
		f.streamEnd <- client.ErrNoAnswer
		w.wait(has(psWatchBusy))
		reads, _ := f.counts()

		f.set(readyAt(fmt.Sprintf("i-%d", i), model))
		w.tick()
		w.wait(has(model, "ready"))
		if after, _ := f.counts(); after != reads+1 {
			t.Fatalf("round %d: a tick read the list %d times, want once", i, after-reads)
		}
	}
	w.interrupt()
	w.end()
}

// TestPsWatchKeepsTheBusyLineInAShortWindow checks that the busy line is drawn
// in a window that is too short for the table, so that the line is not cut.
func TestPsWatchKeepsTheBusyLineInAShortWindow(t *testing.T) {
	var insts []apitypes.Instance
	for i := range 30 {
		insts = append(insts, readyAt(fmt.Sprintf("i-%02d", i), "demo-mirepoix-9b"))
	}
	f := newWatchFleet(insts...)
	w := startWatch(t, f, true, nil) // --all, so that the table is longer than the window
	w.wait(has("i-00"))

	f.setErr(client.ErrNoAnswer)
	w.event(apitypes.TopicFleetInstance)
	w.wait(has(psWatchBusy))
	w.interrupt()
	w.end()
}
