package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
)

// gatedEngine is a probeEngine whose Capabilities waits until open is closed
// or its context ends. Each call is reported on entered first, so a test
// knows that a search is in its read.
type gatedEngine struct {
	*probeEngine
	open    chan struct{}
	entered chan struct{}
	runs    atomic.Int32
}

func newGatedEngine(p *probeEngine) *gatedEngine {
	return &gatedEngine{probeEngine: p, open: make(chan struct{}), entered: make(chan struct{}, 16)}
}

func (g *gatedEngine) Capabilities(ctx context.Context, _ engine.Installation) (engine.Capabilities, error) {
	g.runs.Add(1)
	g.entered <- struct{}{}
	select {
	case <-g.open:
		return engine.NewCapabilities([]string{"port"}, nil, nil), nil
	case <-ctx.Done():
		return engine.Capabilities{}, ctx.Err()
	}
}

// searchPanicValue is the value that faultyEngine panics with. The log must
// not hold it.
const searchPanicValue = "panic value 4f1c of a test"

// faultyEngine is a probeEngine whose next probe panics when fault is set.
type faultyEngine struct {
	*probeEngine
	fault atomic.Bool
}

func (e *faultyEngine) Probe(ctx context.Context, dir string) (engine.Installation, error) {
	if e.fault.Swap(false) {
		panic(searchPanicValue)
	}
	return e.probeEngine.Probe(ctx, dir)
}

// runnableCopy is a copy of the engine in dir that can run.
func runnableCopy(id engine.ID, dir string) engine.Installation {
	return engine.Installation{Engine: id, Root: dir, Version: "1.0.0", Health: engine.HealthOK}
}

// installAnswer is the answer of one call of Installation.
type installAnswer struct {
	in  engine.Installation
	err error
}

// installInBackground calls Installation on a goroutine and returns its answer
// on a channel that has room for it, so the goroutine never blocks.
func installInBackground(ctx context.Context, f *foundInstalls, id engine.ID) <-chan installAnswer {
	out := make(chan installAnswer, 1)
	go func() {
		in, _, err := f.Installation(ctx, id)
		out <- installAnswer{in: in, err: err}
	}()
	return out
}

// awaitAnswer waits for the answer of a call, or fails the test after
// scanWaitLimit.
func awaitAnswer(t *testing.T, ch <-chan installAnswer, what string) installAnswer {
	t.Helper()
	select {
	case a := <-ch:
		return a
	case <-time.After(scanWaitLimit):
		t.Fatalf("%s did not answer within %s", what, scanWaitLimit)
		return installAnswer{}
	}
}

// TestASearchGoesOnWhenItsClientLeaves: the caller that leaves gets its error at
// once, the search goes on, and the next caller gets the copy that it found
// without a second read (D1678-3).
func TestASearchGoesOnWhenItsClientLeaves(t *testing.T) {
	d1 := t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{d1: runnableCopy(engine.VLLM, d1)}})
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	release := sync.OnceFunc(func() { close(p.open) })
	t.Cleanup(func() { release(); _ = f.close(context.Background()) })

	ctx, leave := context.WithCancel(context.Background())
	first := installInBackground(ctx, f, engine.VLLM)
	awaitEvent(t, p.entered, "the read of the copy")
	leave()
	if a := awaitAnswer(t, first, "the caller that left"); !errors.Is(a.err, context.Canceled) {
		t.Fatalf("the caller that left got %v, want context.Canceled", a.err)
	}

	release()
	second := awaitAnswer(t, installInBackground(context.Background(), f, engine.VLLM), "the next caller")
	if second.err != nil || second.in.Root != d1 {
		t.Fatalf("the next caller got %+v, %v; want the copy in %s", second.in, second.err, d1)
	}
	if n := p.runs.Load(); n != 1 {
		t.Errorf("Capabilities ran %d times, want 1", n)
	}
}

// TestAKeptCopyDoesNotWaitForAnotherSearch: while the search of vLLM holds the
// lock, a kept Basalt copy answers at once, through Installation and known.
func TestAKeptCopyDoesNotWaitForAnotherSearch(t *testing.T) {
	dB, dV := t.TempDir(), t.TempDir()
	basalt := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{dB: runnableCopy(engine.Basalt, dB)}}
	vllm := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{dV: runnableCopy(engine.VLLM, dV)}})
	f := newFoundInstalls([]engine.Engine{basalt, vllm}, []string{dB, dV}, noEnv, testLogger(&syncBuffer{}))
	release := sync.OnceFunc(func() { close(vllm.open) })
	t.Cleanup(func() { release(); _ = f.close(context.Background()) })

	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	search := installInBackground(context.Background(), f, engine.VLLM)
	awaitEvent(t, vllm.entered, "the read of the vLLM copy")

	kept := awaitAnswer(t, installInBackground(context.Background(), f, engine.Basalt), "the kept Basalt copy")
	if kept.err != nil || kept.in.Root != dB {
		t.Fatalf("the kept Basalt copy = %+v, %v; want the copy in %s", kept.in, kept.err, dB)
	}
	known := make(chan bool, 1)
	go func() {
		_, ok := f.known(engine.Basalt)
		known <- ok
	}()
	select {
	case ok := <-known:
		if !ok {
			t.Error("known did not return the kept Basalt copy")
		}
	case <-time.After(scanWaitLimit):
		t.Fatalf("known waited for the search of vLLM")
	}

	release()
	if a := awaitAnswer(t, search, "the vLLM search"); a.err != nil || a.in.Root != dV {
		t.Errorf("the vLLM search = %+v, %v; want the copy in %s", a.in, a.err, dV)
	}
}

// TestTwoClientsShareOneSearch: a second client joins the running search, so
// the copy is read once for both.
func TestTwoClientsShareOneSearch(t *testing.T) {
	d := t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{d: runnableCopy(engine.VLLM, d)}})
	f := newFoundInstalls([]engine.Engine{p}, []string{d}, noEnv, testLogger(&syncBuffer{}))
	release := sync.OnceFunc(func() { close(p.open) })
	t.Cleanup(func() { release(); _ = f.close(context.Background()) })

	first := installInBackground(context.Background(), f, engine.VLLM)
	awaitEvent(t, p.entered, "the read of the copy")

	// The second client is at its wait when the signal of its context fires.
	second := newWaitSignal(context.Background())
	joined := installInBackground(second, f, engine.VLLM)
	awaitEvent(t, second.waiting, "the second client at its wait")

	release()
	for _, ch := range []<-chan installAnswer{first, joined} {
		if a := awaitAnswer(t, ch, "a client of the shared search"); a.err != nil || a.in.Root != d {
			t.Errorf("a client got %+v, %v; want the copy in %s", a.in, a.err, d)
		}
	}
	if n := p.runs.Load(); n != 1 {
		t.Errorf("Capabilities ran %d times, want 1", n)
	}
	if n := len(p.probes()); n != 1 {
		t.Errorf("the folder was probed %d times, want 1", n)
	}
}

// TestAChangeOfTheFoldersIsNeverAnsweredFromAnOldSearch: once setDirs returns,
// a call gets the copy of the new folder, never the copy of the old one.
func TestAChangeOfTheFoldersIsNeverAnsweredFromAnOldSearch(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{
		d1: runnableCopy(engine.VLLM, d1),
		d2: runnableCopy(engine.VLLM, d2),
	}})
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	release := sync.OnceFunc(func() { close(p.open) })
	t.Cleanup(func() { release(); _ = f.close(context.Background()) })

	old := installInBackground(context.Background(), f, engine.VLLM)
	awaitEvent(t, p.entered, "the read of the copy in the old folder")

	changed := make(chan struct{})
	go func() {
		f.setDirs([]string{d2})
		close(changed)
	}()
	release()
	awaitAnswer(t, old, "the call that began before the change")
	awaitEvent(t, changed, "setDirs")

	if a := awaitAnswer(t, installInBackground(context.Background(), f, engine.VLLM), "the call after the change"); a.err != nil || a.in.Root != d2 {
		t.Fatalf("the call after setDirs got %+v, %v; want the copy in %s", a.in, a.err, d2)
	}
}

// TestAFaultOfASearchDoesNotEndTheDaemon: a panic in a search gives its callers
// an error, the log holds the type and the stack and never the value, and the
// engine is searched again at the next call.
func TestAFaultOfASearchDoesNotEndTheDaemon(t *testing.T) {
	d := t.TempDir()
	e := &faultyEngine{probeEngine: &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d: runnableCopy(engine.Basalt, d)}}}
	e.fault.Store(true)
	buf := &syncBuffer{}
	f := newFoundInstalls([]engine.Engine{e}, []string{d}, noEnv, testLogger(buf))

	first := awaitAnswer(t, installInBackground(context.Background(), f, engine.Basalt), "the call of the panicking search")
	if !errors.Is(first.err, errSearchFault) {
		t.Fatalf("the call got %v, want errSearchFault", first.err)
	}
	logs := buf.String()
	if !strings.Contains(logs, "stack=") {
		t.Errorf("the log has no stack: %s", logs)
	}
	if strings.Contains(logs, searchPanicValue) {
		t.Errorf("the log holds the panic value: %s", logs)
	}

	second := awaitAnswer(t, installInBackground(context.Background(), f, engine.Basalt), "the call after the fault")
	if second.err != nil || second.in.Root != d {
		t.Fatalf("the call after the fault got %+v, %v; want the copy in %s", second.in, second.err, d)
	}
}

// TestTheCloseEndsASearch: close ends a running search and returns once it has
// ended. A call after close starts no search.
func TestTheCloseEndsASearch(t *testing.T) {
	d := t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{d: runnableCopy(engine.VLLM, d)}})
	f := newFoundInstalls([]engine.Engine{p}, []string{d}, noEnv, testLogger(&syncBuffer{}))

	first := installInBackground(context.Background(), f, engine.VLLM)
	awaitEvent(t, p.entered, "the read of the copy")

	ctx, cancel := context.WithTimeout(context.Background(), scanWaitLimit)
	defer cancel()
	closed := make(chan error, 1)
	go func() { closed <- f.close(ctx) }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("close = %v, want nil", err)
		}
	case <-time.After(scanWaitLimit):
		t.Fatalf("close did not return within %s", scanWaitLimit)
	}
	if a := awaitAnswer(t, first, "the call of the ended search"); !errors.Is(a.err, context.Canceled) {
		t.Errorf("the call of the ended search got %v, want context.Canceled", a.err)
	}

	after := awaitAnswer(t, installInBackground(context.Background(), f, engine.VLLM), "the call after close")
	if !errors.Is(after.err, context.Canceled) {
		t.Errorf("the call after close got %v, want context.Canceled", after.err)
	}
	if n := p.runs.Load(); n != 1 {
		t.Errorf("Capabilities ran %d times, want 1", n)
	}
}

// TestTheModelListDoesNotWaitForASearch: while the search of vLLM runs, Likely
// answers false at once and does not wait for it.
func TestTheModelListDoesNotWaitForASearch(t *testing.T) {
	d := t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{d: runnableCopy(engine.VLLM, d)}})
	f := newFoundInstalls([]engine.Engine{p}, []string{d}, noEnv, testLogger(&syncBuffer{}))
	release := sync.OnceFunc(func() { close(p.open) })
	t.Cleanup(func() { release(); _ = f.close(context.Background()) })

	search := installInBackground(context.Background(), f, engine.VLLM)
	awaitEvent(t, p.entered, "the read of the copy")

	likely := make(chan bool, 1)
	go func() {
		_, ok := f.Likely(engine.VLLM)
		likely <- ok
	}()
	select {
	case ok := <-likely:
		if ok {
			t.Error("Likely found a copy while a search runs")
		}
	case <-time.After(scanWaitLimit):
		t.Fatalf("Likely waited for the search")
	}

	release()
	awaitAnswer(t, search, "the vLLM search")
}

// TestAnEndedSearchIsNeverJoined: an ended search that holds an answer from
// the old folders is not joined. A call gets the copy of the current folder,
// read once by a new search.
func TestAnEndedSearchIsNeverJoined(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	p := newGatedEngine(&probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{
		d1: runnableCopy(engine.VLLM, d1),
		d2: runnableCopy(engine.VLLM, d2),
	}})
	close(p.open)
	f := newFoundInstalls([]engine.Engine{p}, []string{d2}, noEnv, testLogger(&syncBuffer{}))
	t.Cleanup(func() { _ = f.close(context.Background()) })

	// The entry of a search that ended with the answer of d1, as a search leaves
	// the map only after it gave mu back.
	ended := make(chan struct{})
	close(ended)
	f.searchMu.Lock()
	f.searches[engine.VLLM] = &engineSearch{
		done: ended,
		in:   fleet.Install{Installation: runnableCopy(engine.VLLM, d1)},
	}
	f.searchMu.Unlock()

	a := awaitAnswer(t, installInBackground(context.Background(), f, engine.VLLM), "the call after the ended search")
	if a.err != nil || a.in.Root != d2 {
		t.Fatalf("the call got %+v, %v; want the copy in %s", a.in, a.err, d2)
	}
	if n := p.runs.Load(); n != 1 {
		t.Errorf("Capabilities ran %d times, want 1", n)
	}
}
