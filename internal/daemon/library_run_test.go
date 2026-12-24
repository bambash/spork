package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/basaltpack"
)

// scanWaitLimit is the longest a test waits for one event. A deadlock fails the
// test after this time and does not hang the run.
const scanWaitLimit = 5 * time.Second

// gateReads makes the reader of packs wait for open before it reads. Each
// call is reported on entered first. The reader returns when its context
// ends, so a test that fails does not leave a reader behind after close.
func gateReads(l *modelLibrary, open <-chan struct{}, entered chan<- struct{}) *atomic.Int32 {
	var calls atomic.Int32
	inner := l.readPack
	l.readPack = func(ctx context.Context, path string) (*basaltpack.Info, error) {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-open:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return inner(ctx, path)
	}
	return &calls
}

// waitSignal is a context that closes waiting the first time its Done channel
// is asked for. scan asks for it only when it enters a select, so a test knows
// that a caller is at the select, and not before it.
type waitSignal struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func newWaitSignal(parent context.Context) *waitSignal {
	return &waitSignal{Context: parent, waiting: make(chan struct{})}
}

func (c *waitSignal) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// awaitEvent waits for one value on ch, or fails the test after scanWaitLimit.
func awaitEvent(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(scanWaitLimit):
		t.Fatalf("%s did not happen within %s", what, scanWaitLimit)
	}
}

// listInBackground runs List on a goroutine and returns its answer on a
// channel that has room for it, so the goroutine never blocks.
func listInBackground(ctx context.Context, l *modelLibrary) <-chan listAnswer {
	out := make(chan listAnswer, 1)
	go func() {
		models, err := l.List(ctx)
		out <- listAnswer{models: models, err: err}
	}()
	return out
}

type listAnswer struct {
	models []fleet.ModelEntry
	err    error
}

// awaitList waits for the answer of a background List, or fails the test
// after scanWaitLimit.
func awaitList(t *testing.T, ch <-chan listAnswer, what string) listAnswer {
	t.Helper()
	select {
	case a := <-ch:
		return a
	case <-time.After(scanWaitLimit):
		t.Fatalf("%s did not return within %s", what, scanWaitLimit)
	}
	return listAnswer{}
}

// newRunLibrary returns a library over one folder with the given packs. Its
// clock is an hour ahead, so every file is at rest, and it is closed at the
// end of the test.
func newRunLibrary(t *testing.T, packs ...string) (*modelLibrary, *syncBuffer) {
	t.Helper()
	root := t.TempDir()
	for _, name := range packs {
		writeTestPack(t, filepath.Join(root, name), testMeta(strings.TrimSuffix(name, packExt), "tern", 4096))
	}
	buf := &syncBuffer{}
	l := restedLibrary([]string{root}, testLogger(buf))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), scanWaitLimit)
		defer cancel()
		if err := l.close(ctx); err != nil {
			t.Errorf("close the library: %v", err)
		}
	})
	return l, buf
}

func TestAScanGoesOnWhenItsClientLeaves(t *testing.T) {
	l, _ := newRunLibrary(t, "tern-9b.basalt")
	open := make(chan struct{})
	entered := make(chan struct{}, 16)
	calls := gateReads(l, open, entered)

	ctx, leave := context.WithCancel(context.Background())
	first := listInBackground(ctx, l)
	awaitEvent(t, entered, "the first read")
	leave()
	a := awaitList(t, first, "the list of the client that left")
	if !errors.Is(a.err, context.Canceled) {
		t.Fatalf("the list of the client that left: error %v, want context.Canceled", a.err)
	}

	close(open)
	second := awaitList(t, listInBackground(context.Background(), l), "the next list")
	if second.err != nil {
		t.Fatalf("the next list: %v", second.err)
	}
	if len(second.models) != 1 {
		t.Errorf("the next list has %d models, want the one that the scan read", len(second.models))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the pack was read %d times, want once: the scan that the client left kept its read", n)
	}
}

func TestAWaitingClientLeavesAtOnce(t *testing.T) {
	l, _ := newRunLibrary(t, "tern-9b.basalt")
	open := make(chan struct{})
	entered := make(chan struct{}, 16)
	gateReads(l, open, entered)
	defer close(open)

	// The first scan runs and waits for its reader. Its answer is not read: the
	// channel has room, so the goroutine ends when close lets the reader go.
	listInBackground(context.Background(), l)
	awaitEvent(t, entered, "the first read")

	// The second caller waits for the turn of the first scan. Its own context
	// ends only after it is at that wait, and it must return before the reader
	// is let go.
	ctx, leave := context.WithCancel(context.Background())
	sig := newWaitSignal(ctx)
	second := listInBackground(sig, l)
	awaitEvent(t, sig.waiting, "the second caller at its wait for the turn")
	leave()
	a := awaitList(t, second, "the caller that left while it waited")
	if !errors.Is(a.err, context.Canceled) {
		t.Fatalf("the caller that left while it waited: error %v, want context.Canceled", a.err)
	}
}

func TestAListAfterAChangeIsNotOld(t *testing.T) {
	l, _ := newRunLibrary(t, "tern-9b.basalt")
	open := make(chan struct{})
	entered := make(chan struct{}, 16)
	gateReads(l, open, entered)

	first := listInBackground(context.Background(), l)
	// The walk of the first scan is done when its reader runs, so a pack that
	// is written now is not in that scan.
	awaitEvent(t, entered, "the first read")
	writeTestPack(t, filepath.Join(l.dirs[0], "plover-3b.basalt"), testMeta("Plover 3B", "plover", 4096))

	// This list begins after the change, while the first scan still runs. It
	// must not take the answer of that scan. It is at its wait for the turn
	// before the reader is let go.
	sig := newWaitSignal(context.Background())
	later := listInBackground(sig, l)
	awaitEvent(t, sig.waiting, "the list that began after the change, at its wait for the turn")
	close(open)
	if a := awaitList(t, first, "the first list"); a.err != nil {
		t.Fatalf("the first list: %v", a.err)
	}
	a := awaitList(t, later, "the list that began after the change")
	if a.err != nil {
		t.Fatalf("the list that began after the change: %v", a.err)
	}
	if len(a.models) != 2 {
		t.Errorf("the list that began after the change has %d models, want 2: it must hold the new pack", len(a.models))
	}
}

func TestAFaultOfAReaderDoesNotEndTheDaemon(t *testing.T) {
	l, buf := newRunLibrary(t, "tern-9b.basalt")
	var panicked atomic.Bool
	inner := l.readPack
	l.readPack = func(ctx context.Context, path string) (*basaltpack.Info, error) {
		if panicked.CompareAndSwap(false, true) {
			panic("a fault of the test reader")
		}
		return inner(ctx, path)
	}

	a := awaitList(t, listInBackground(context.Background(), l), "the list with the fault")
	if !errors.Is(a.err, errScanFault) {
		t.Fatalf("the list with the fault: error %v, want errScanFault", a.err)
	}
	if strings.Contains(buf.String(), "a fault of the test reader") {
		t.Errorf("the log holds the value of the fault:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "stack=") || !strings.Contains(buf.String(), "goroutine ") {
		t.Errorf("the log of the fault has no stack:\n%s", buf.String())
	}

	b := awaitList(t, listInBackground(context.Background(), l), "the list after the fault")
	if b.err != nil || len(b.models) != 1 {
		t.Errorf("the list after the fault = %d models, %v; want one model and no error", len(b.models), b.err)
	}
}

func TestTheLibraryCloseEndsAScan(t *testing.T) {
	l, _ := newRunLibrary(t, "tern-9b.basalt")
	entered := make(chan struct{}, 16)
	// This reader waits for its context only, so only close can end it.
	l.readPack = func(ctx context.Context, path string) (*basaltpack.Info, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}

	running := listInBackground(context.Background(), l)
	awaitEvent(t, entered, "the read")

	ctx, cancel := context.WithTimeout(context.Background(), scanWaitLimit)
	defer cancel()
	if err := l.close(ctx); err != nil {
		t.Fatalf("close while a scan runs: %v", err)
	}
	a := awaitList(t, running, "the list that the close ended")
	if !errors.Is(a.err, context.Canceled) {
		t.Errorf("the list that the close ended: error %v, want context.Canceled", a.err)
	}
}

func TestTheLibraryScansAtTheStart(t *testing.T) {
	l, buf := newRunLibrary(t, "tern-9b.basalt")
	open := make(chan struct{})
	close(open)
	entered := make(chan struct{}, 16)
	calls := gateReads(l, open, entered)

	l.start()
	awaitEvent(t, entered, "the scan at the start")
	// The scan at the start logs its line when it ends. Wait for that line, so
	// the list below runs after it.
	deadline := time.Now().Add(scanWaitLimit)
	for len(scanLines(buf)) < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("the scan at the start did not end within %s", scanWaitLimit)
		}
		time.Sleep(5 * time.Millisecond)
	}

	a := awaitList(t, listInBackground(context.Background(), l), "the list after the start")
	if a.err != nil || len(a.models) != 1 {
		t.Fatalf("the list after the start = %d models, %v; want one model", len(a.models), a.err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the pack was read %d times, want once: the list after the start reads nothing", n)
	}
}

func TestTheLibraryCloseWithEndedContextAndNoScan(t *testing.T) {
	l, _ := newRunLibrary(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.close(ctx); err != nil {
		t.Errorf("close with an ended context and no scan = %v, want nil", err)
	}
}

func TestTheLibraryCloseWaitsForAReaderThatLifeEnds(t *testing.T) {
	l, _ := newRunLibrary(t, "tern-9b.basalt")
	entered := make(chan struct{}, 16)
	returned := make(chan struct{})
	// This reader ends only when life ends, so close with an ended context must
	// wait for it and then return nil.
	l.readPack = func(ctx context.Context, path string) (*basaltpack.Info, error) {
		entered <- struct{}{}
		<-ctx.Done()
		close(returned)
		return nil, ctx.Err()
	}
	listInBackground(context.Background(), l)
	awaitEvent(t, entered, "the read")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.close(ctx); err != nil {
		t.Fatalf("close with an ended context while a reader runs = %v, want nil", err)
	}
	select {
	case <-returned:
	default:
		t.Error("close returned before the reader ended")
	}
}
