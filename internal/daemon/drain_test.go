package daemon

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeDrainer is the gateway of the drain tests. Total gives the counts in
// order and repeats the last one. calls records the order of the calls.
type fakeDrainer struct {
	mu     sync.Mutex
	counts []int
	begun  int
	cuts   int
	calls  []string
}

func (f *fakeDrainer) Total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "total")
	n := f.counts[0]
	if len(f.counts) > 1 {
		f.counts = f.counts[1:]
	}
	return n
}

func (f *fakeDrainer) BeginStop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begun++
	f.calls = append(f.calls, "begin")
}

func (f *fakeDrainer) CutAll() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cuts++
	f.calls = append(f.calls, "cut")
	return f.counts[0]
}

// drainWiring is a wiring with only what drain reads.
func drainWiring(t *testing.T, s *stopper, g drainer, clk clock) *wiring {
	s.setGateway(g)
	return &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
}

// The first count of a fakeDrainer belongs to the stop request, which reads
// the requests in flight as the handler does. The counts that follow are
// the ones that drain reads.

func TestAStopWithNothingInFlightDoesNotWait(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{0}}
	s.setGateway(g)
	s.RequestStop(2*time.Minute, false)
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if clk.count() != 0 {
		t.Errorf("the stop slept %d times with nothing in flight, want 0", clk.count())
	}
	if g.begun < 1 || g.cuts != 1 {
		t.Errorf("begun = %d, cuts = %d, want at least 1 and 1", g.begun, g.cuts)
	}
}

func TestAStopWaitsUntilTheRequestsInFlightEnd(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{2, 2, 2, 1, 0}}
	s.setGateway(g)
	s.RequestStop(time.Minute, false)
	before := clk.Now()
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if clk.count() != 2 {
		t.Errorf("the stop slept %d times, want 2", clk.count())
	}
	if got := clk.Now().Sub(before); got != 2*drainPoll {
		t.Errorf("the clock moved %v, want %v", got, 2*drainPoll)
	}
	if g.cuts != 1 {
		t.Errorf("cuts = %d, want 1", g.cuts)
	}
}

func TestAStopCutsWhatStillRunsAfterTheWait(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{1}}
	s.setGateway(g)
	s.RequestStop(time.Second, false)
	before := clk.Now()
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if got := clk.Now().Sub(before); got != time.Second {
		t.Errorf("the clock moved %v, want exactly 1s", got)
	}
	if clk.count() != 10 {
		t.Errorf("the stop slept %d times, want 10", clk.count())
	}
	if g.cuts != 1 {
		t.Errorf("cuts = %d, want 1", g.cuts)
	}
}

func TestASecondStopRequestEndsTheWaitAtOnce(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{1}}
	s.setGateway(g)
	s.RequestStop(time.Hour, false)
	clk.onSleep = func(n int) {
		if n == 3 {
			s.RequestStop(time.Hour, false)
		}
	}
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if clk.count() != 3 {
		t.Errorf("the stop slept %d times, want 3", clk.count())
	}
	if g.cuts != 1 {
		t.Errorf("cuts = %d, want 1", g.cuts)
	}
}

func TestASignalDoesNotWait(t *testing.T) {
	t.Run("no stop request", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		g := &fakeDrainer{counts: []int{1}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		drainWiring(t, s, g, clk).drain(ctx)
		if clk.count() != 0 {
			t.Errorf("the signal slept %d times, want 0", clk.count())
		}
		if g.cuts != 1 || g.begun != 1 {
			t.Errorf("cuts = %d, begun = %d, want 1 and 1", g.cuts, g.begun)
		}
	})
	t.Run("with a stop request", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		g := &fakeDrainer{counts: []int{1}}
		s.setGateway(g)
		s.RequestStop(time.Hour, false)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
		w.drain(ctx)
		if clk.count() != 0 {
			t.Errorf("the signal slept %d times, want 0", clk.count())
		}
		if g.cuts != 1 {
			t.Errorf("cuts = %d, want 1", g.cuts)
		}
	})
}

// TestAStopRequestDecidesTheWaitOnce checks the answer of the stop request
// against the wait that the drain uses. The gateway refuses the new requests
// before it reads the count.
func TestAStopRequestDecidesTheWaitOnce(t *testing.T) {
	t.Run("nothing in flight", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		g := &fakeDrainer{counts: []int{0}}
		s.setGateway(g)
		inFlight, waitFor := s.RequestStop(2*time.Minute, false)
		if inFlight != 0 || waitFor != 0 {
			t.Fatalf("answer = %d and %v, want 0 and no wait", inFlight, waitFor)
		}
		if len(g.calls) < 2 || g.calls[0] != "begin" || g.calls[1] != "total" {
			t.Errorf("calls = %q, want the refusal before the count", g.calls)
		}
		if got := s.waitLimit(); got != waitFor {
			t.Errorf("drain waits %v, the answer says %v", got, waitFor)
		}
		w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
		w.drain(context.Background())
		if clk.count() != 0 {
			t.Errorf("the stop slept %d times, want 0", clk.count())
		}
	})
	t.Run("requests in flight", func(t *testing.T) {
		s := newStopper()
		g := &fakeDrainer{counts: []int{2}}
		s.setGateway(g)
		inFlight, waitFor := s.RequestStop(time.Minute, true)
		if inFlight != 2 || waitFor != time.Minute {
			t.Errorf("answer = %d and %v, want 2 and 1m0s", inFlight, waitFor)
		}
		if got := s.waitLimit(); got != waitFor {
			t.Errorf("drain waits %v, the answer says %v", got, waitFor)
		}
		s.setUnloader(func(context.Context) error { return nil })
		if s.unloaderIfAsked() == nil {
			t.Error("the stop with engines does not ask for the unload")
		}
	})
}

func TestTheStopperKeepsTheFirstWait(t *testing.T) {
	s := newStopper()
	s.setGateway(&fakeDrainer{counts: []int{1}})
	s.RequestStop(5*time.Second, false)
	if got := s.waitLimit(); got != 5*time.Second {
		t.Errorf("waitLimit = %v, want 5s", got)
	}
	s.mu.Lock()
	asked := s.asked
	s.mu.Unlock()
	if !asked {
		t.Error("the stop is not asked after a stop request")
	}
	select {
	case <-s.requested:
	default:
		t.Error("requested is not closed after a stop request")
	}
	inFlight, waitFor := s.RequestStop(5*time.Second, false)
	if inFlight != 1 || waitFor != 0 {
		t.Errorf("a second stop answered %d and %v, want 1 and no wait", inFlight, waitFor)
	}
	if got := s.waitLimit(); got != 0 {
		t.Errorf("waitLimit after a second stop = %v, want 0", got)
	}
	select {
	case <-s.cutNow:
	default:
		t.Error("cutNow is not closed after a second stop request")
	}

	zero := newStopper()
	if _, waitFor := zero.RequestStop(0, false); waitFor != 0 {
		t.Errorf("a stop with no wait answered %v", waitFor)
	}
	if got := zero.waitLimit(); got != 0 {
		t.Errorf("waitLimit of a stop with no wait = %v, want 0", got)
	}
	select {
	case <-zero.cutNow:
	default:
		t.Error("cutNow is not closed for a stop with no wait")
	}
}

// TestUnloadWaitsForTheDrain checks the order of a stop with engines: the
// wait and the cut come first, and the unload comes after them.
func TestUnloadWaitsForTheDrain(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{2, 2, 1, 0}}
	s.setGateway(g)
	s.RequestStop(time.Minute, true)
	s.setUnloader(func(context.Context) error {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.calls = append(g.calls, "unload")
		return nil
	})
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	w.unloadEngines(context.Background())
	if clk.count() == 0 {
		t.Error("the stop did not wait for the replies in flight before the unload")
	}
	cut, unload := slices.Index(g.calls, "cut"), slices.Index(g.calls, "unload")
	if cut < 0 || unload < 0 || cut > unload {
		t.Errorf("calls = %q, want the cut and then the unload", g.calls)
	}
}

// drainHome returns a layout in a new temporary home, with the run folder
// that the stop record goes into.
func drainHome(t *testing.T) config.Layout {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	if err := os.MkdirAll(layout.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	return layout
}

// readStopRecord reads the stop record that a drain wrote in layout.
func readStopRecord(t *testing.T, layout config.Layout) apitypes.DaemonStopRecord {
	t.Helper()
	rec, err := client.ReadStopRecord(layout)
	if err != nil {
		t.Fatalf("read the stop record: %v", err)
	}
	return rec
}

// TestTheStopRecordHoldsTheOutcomeOfTheWait checks the record of each kind
// of stop: one that a reply ends inside, one that cuts, and one with nothing
// in flight. The fake clock gives the time the wait took.
func TestTheStopRecordHoldsTheOutcomeOfTheWait(t *testing.T) {
	t.Run("a reply ends inside the wait", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		// The first count belongs to the stop request. Then the drain reads
		// one request in flight, which ends after one poll.
		s.setGateway(&fakeDrainer{counts: []int{1, 1, 1, 0}})
		s.RequestStop(time.Minute, false)
		layout := drainHome(t)
		w := &wiring{layout: layout, pid: 4242, daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
		before := clk.Now()
		w.drain(context.Background())
		want := apitypes.DaemonStopRecord{PID: 4242, InFlight: 1, Cut: 0, WaitedMS: clk.Now().Sub(before).Milliseconds()}
		if got := readStopRecord(t, layout); got != want {
			t.Errorf("record = %+v, want %+v", got, want)
		}
		if want.WaitedMS != drainPoll.Milliseconds() {
			t.Errorf("waited %d ms, want one poll of %v", want.WaitedMS, drainPoll)
		}
	})
	t.Run("the stop cuts the reply", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		s.setGateway(&fakeDrainer{counts: []int{1}})
		s.RequestStop(time.Second, false)
		layout := drainHome(t)
		w := &wiring{layout: layout, pid: 4242, daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
		w.drain(context.Background())
		want := apitypes.DaemonStopRecord{PID: 4242, InFlight: 1, Cut: 1, WaitedMS: time.Second.Milliseconds()}
		if got := readStopRecord(t, layout); got != want {
			t.Errorf("record = %+v, want %+v", got, want)
		}
	})
	t.Run("nothing in flight", func(t *testing.T) {
		clk := newFakeClock()
		s := newStopper()
		s.setGateway(&fakeDrainer{counts: []int{0}})
		s.RequestStop(2*time.Minute, false)
		layout := drainHome(t)
		w := &wiring{layout: layout, pid: 4242, daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
		w.drain(context.Background())
		want := apitypes.DaemonStopRecord{PID: 4242}
		if got := readStopRecord(t, layout); got != want {
			t.Errorf("record = %+v, want %+v", got, want)
		}
	})
	t.Run("no gateway", func(t *testing.T) {
		layout := drainHome(t)
		w := &wiring{layout: layout, pid: 4242, daemon: newStopper(), clock: newFakeClock(), log: slog.New(slog.DiscardHandler)}
		w.drain(context.Background())
		want := apitypes.DaemonStopRecord{PID: 4242}
		if got := readStopRecord(t, layout); got != want {
			t.Errorf("record = %+v, want %+v", got, want)
		}
	})
}

// TestAFailedStopRecordDoesNotStopTheDrain checks that a stop whose record
// cannot be written still cuts the replies.
func TestAFailedStopRecordDoesNotStopTheDrain(t *testing.T) {
	s := newStopper()
	g := &fakeDrainer{counts: []int{1}}
	s.setGateway(g)
	s.RequestStop(time.Second, false)
	// The run folder is a file, so the record cannot be written into it.
	home := t.TempDir()
	if err := os.WriteFile(config.Layout{Home: home}.RunDir(), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &wiring{layout: config.Layout{Home: home}, daemon: s, clock: newFakeClock(), log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if g.cuts != 1 {
		t.Errorf("cuts = %d, want 1", g.cuts)
	}
}
