package proc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests run Stop on a fake process table and a fake clock. A grace time
// of minutes costs no real time here.

var testHelper = []string{"spork-test", "proc-signal"}

// asking returns the options of a stop that asks first. The fake Manager
// started none of the processes of its table, so the options say that the
// identity is a root from Start.
func asking(grace time.Duration) StopOptions {
	return StopOptions{Grace: grace, Helper: testHelper, FromStart: true}
}

// elapsed returns how far Stop moved the fake clock.
func elapsed(clk *fakeClock, start time.Time) time.Duration {
	return clk.now().Sub(start)
}

func TestStopRefusesAnotherCreationStamp(t *testing.T) {
	m, sys, clk := fakeManager(t)
	ours := sys.add(100, 1, 50)
	child := sys.add(101, 100, 60)
	start := clk.now()

	for _, other := range []Identity{
		{PID: 100, Created: 51},
		{PID: 100, Created: 49},
		{PID: 100},
	} {
		for _, opts := range []StopOptions{{}, asking(time.Minute)} {
			err := m.Stop(context.Background(), other, opts)
			if !errors.Is(err, ErrIdentityMismatch) {
				t.Errorf("Stop(%+v, grace %v): error = %v, want ErrIdentityMismatch", other, opts.Grace, err)
			}
		}
	}
	if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
	}
	if !sys.has(ours) || !sys.has(child) {
		t.Error("a process is gone after a Stop that was refused")
	}
	if took := elapsed(clk, start); took != 0 {
		t.Errorf("the refused Stop waited for %v", took)
	}
}

func TestStopOfAProcessThatIsGoneDoesNothing(t *testing.T) {
	m, sys, _ := fakeManager(t)
	sys.add(100, 1, 50)

	for _, id := range []Identity{
		{PID: 300, Created: 50},
		{},
		{PID: -100, Created: 50},
		{PID: -1},
	} {
		for _, opts := range []StopOptions{{}, asking(time.Minute)} {
			if err := m.Stop(context.Background(), id, opts); err != nil {
				t.Errorf("Stop(%+v, grace %v): %v", id, opts.Grace, err)
			}
		}
	}
	if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
	}
}

func TestStopWaitsForATreeThatLeavesWhenAsked(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	sys.add(102, 101, 30)
	sys.set(100, func(p *fakeProc) { p.leaves = 300 * time.Millisecond })
	sys.set(101, func(p *fakeProc) { p.leaves = 700 * time.Millisecond })
	sys.set(102, func(p *fakeProc) { p.leaves = 100 * time.Millisecond })
	start := clk.now()

	if err := m.Stop(context.Background(), root, asking(time.Minute)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !slices.Equal(sys.asked, []Identity{root}) {
		t.Errorf("asked %v, want only the root %v", sys.asked, root)
	}
	if len(sys.helpers) != 1 || !slices.Equal(sys.helpers[0], testHelper) {
		t.Errorf("the request used the helper %v, want %v", sys.helpers, testHelper)
	}
	if len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Stop ended %v and the groups %v, but every process left by itself", sys.killed, sys.groupKilled)
	}
	// Stop returns when the last process is gone, and does not sit out the
	// grace time.
	if took := elapsed(clk, start); took < 700*time.Millisecond || took > time.Second {
		t.Errorf("Stop took %v, want the 700ms that the slowest process needed", took)
	}
}

func TestStopEndsWhatIsLeftAfterTheGraceTime(t *testing.T) {
	tests := []struct {
		name string
		// leaves holds the processes that leave when asked, and after what
		// time.
		leaves map[int]time.Duration
		want   []int
	}{
		{
			name: "every process ignores the request",
			want: []int{100, 101, 102, 103},
		},
		{
			name:   "only the root ignores the request",
			leaves: map[int]time.Duration{101: 100 * time.Millisecond, 102: 100 * time.Millisecond, 103: 100 * time.Millisecond},
			want:   []int{100},
		},
		{
			// The processes that the root started have no running parent
			// when the grace time ends. They are found all the same.
			name:   "only the root leaves",
			leaves: map[int]time.Duration{100: 100 * time.Millisecond},
			want:   []int{101, 102, 103},
		},
		{
			name:   "a process in the middle leaves",
			leaves: map[int]time.Duration{101: 100 * time.Millisecond},
			want:   []int{100, 102, 103},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, sys, clk := fakeManager(t)
			root := sys.add(100, 1, 10)
			sys.add(101, 100, 20)
			sys.add(102, 100, 30)
			sys.add(103, 101, 40)
			for pid, after := range tt.leaves {
				sys.set(pid, func(p *fakeProc) { p.leaves = after })
			}
			// Processes that have nothing to do with the tree.
			others := []Identity{sys.add(50, 1, 5), sys.add(200, 50, 60), sys.add(201, 1, 70)}
			start := clk.now()

			const grace = 10 * time.Second
			if err := m.Stop(context.Background(), root, asking(grace)); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if got := sys.killedPIDs(); !slices.Equal(got, tt.want) {
				t.Errorf("Stop ended the processes %v, want %v in this order", got, tt.want)
			}
			if !slices.Equal(sys.groupKilled, []Identity{root}) {
				t.Errorf("Stop ended the groups %v, want only the group of the root", sys.groupKilled)
			}
			if took := elapsed(clk, start); took < grace || took > grace+time.Second {
				t.Errorf("Stop took %v, want the grace time of %v first", took, grace)
			}
			for pid := 100; pid <= 103; pid++ {
				if _, err := sys.created(pid); err == nil {
					t.Errorf("process %d still runs after Stop", pid)
				}
			}
			for _, other := range others {
				if !sys.has(other) {
					t.Errorf("Stop ended process %d, which is not in the tree", other.PID)
				}
			}
		})
	}
}

// No process waits for a request that never came, so Stop ends the tree at
// once and does not sit out the grace time.
func TestStopEndsTheTreeWhenTheRequestCannotBeSent(t *testing.T) {
	for _, askErr := range []error{errNoHelper, errors.New("the helper failed")} {
		t.Run(askErr.Error(), func(t *testing.T) {
			m, sys, clk := fakeManager(t)
			root := sys.add(100, 1, 10)
			sys.add(101, 100, 20)
			sys.askErr = askErr
			start := clk.now()

			const grace = time.Minute
			if err := m.Stop(context.Background(), root, StopOptions{Grace: grace, FromStart: true}); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if !slices.Equal(sys.asked, []Identity{root}) {
				t.Errorf("asked %v, want one try to ask the root %v", sys.asked, root)
			}
			if got, want := sys.killedPIDs(), []int{100, 101}; !slices.Equal(got, want) {
				t.Errorf("Stop ended the processes %v, want %v", got, want)
			}
			// Only the poll of the hard end moves the clock.
			if took := elapsed(clk, start); took > time.Second {
				t.Errorf("Stop took %v, want it to end the tree at once and not wait for the grace time of %v", took, grace)
			}
		})
	}
}

// A request names a process group, so it is for a root from Start only. Any
// other process is ended at once.
func TestStopAsksOnlyARootFromStart(t *testing.T) {
	const grace = time.Minute
	plain := StopOptions{Grace: grace, Helper: testHelper}
	tests := []struct {
		name string
		// own is set when the Manager started the root itself.
		own bool
		// target is the process that the test stops.
		target  int
		opts    StopOptions
		wantAsk bool
	}{
		{name: "a root that this Manager started", own: true, target: 100, opts: plain, wantAsk: true},
		{name: "a root that the caller knows from an earlier run", target: 100, opts: asking(grace), wantAsk: true},
		{name: "a process that nobody knows as a root", target: 100, opts: plain},
		{name: "a process inside the tree of an own root", own: true, target: 101, opts: plain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, sys, clk := fakeManager(t)
			root := sys.add(100, 1, 10)
			inner := sys.add(101, 100, 20)
			sys.add(102, 101, 30)
			// Every process would leave when asked.
			for pid := 100; pid <= 102; pid++ {
				sys.set(pid, func(p *fakeProc) { p.leaves = 100 * time.Millisecond })
			}
			if tt.own {
				adopt(m, root)
			}
			target := root
			if tt.target == inner.PID {
				target = inner
			}
			start := clk.now()

			if err := m.Stop(context.Background(), target, tt.opts); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if tt.wantAsk {
				if !slices.Equal(sys.asked, []Identity{target}) {
					t.Errorf("asked %v, want only %v", sys.asked, target)
				}
				if len(sys.killed) != 0 {
					t.Errorf("Stop ended %v, but every process left by itself", sys.killed)
				}
				return
			}
			if len(sys.asked) != 0 {
				t.Errorf("Stop asked %v, want no request", sys.asked)
			}
			var want []int
			for pid := tt.target; pid <= 102; pid++ {
				want = append(want, pid)
			}
			if got := sys.killedPIDs(); !slices.Equal(got, want) {
				t.Errorf("Stop ended the processes %v, want %v", got, want)
			}
			// No request was sent, so there is nothing to wait for.
			if took := elapsed(clk, start); took > time.Second {
				t.Errorf("Stop took %v, want it to end the tree at once", took)
			}
			if tt.target == inner.PID && !sys.has(root) {
				t.Error("Stop ended the root, which is outside the tree of the process")
			}
		})
	}
}

func TestStopWithoutGraceDoesNotAsk(t *testing.T) {
	for _, grace := range []time.Duration{0, -time.Second} {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		sys.set(100, func(p *fakeProc) { p.leaves = time.Millisecond })
		start := clk.now()

		if err := m.Stop(context.Background(), root, asking(grace)); err != nil {
			t.Fatalf("Stop with grace %v: %v", grace, err)
		}
		if len(sys.asked) != 0 {
			t.Errorf("grace %v: Stop asked %v, want no request", grace, sys.asked)
		}
		if got, want := sys.killedPIDs(), []int{100, 101}; !slices.Equal(got, want) {
			t.Errorf("grace %v: Stop ended the processes %v, want %v", grace, got, want)
		}
		if took := elapsed(clk, start); took > time.Second {
			t.Errorf("grace %v: Stop took %v, want it to end the tree at once", grace, took)
		}
	}
}

func TestStopEndsAProcessThatStartsDuringTheStop(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	// The system takes the order to end the root, and the root is gone
	// only some time later. Until then it starts one more process.
	sys.set(100, func(p *fakeProc) { p.deaf = true })
	clk.after(120*time.Millisecond, func() { sys.add(105, 100, 80) })
	clk.after(300*time.Millisecond, func() { sys.remove(100) })

	if err := m.Stop(context.Background(), root, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got, want := sys.killedPIDs(), []int{100, 105}; !slices.Equal(got, want) {
		t.Errorf("Stop ended the processes %v, want %v", got, want)
	}
	if _, err := sys.created(105); err == nil {
		t.Error("the process that started during the stop still runs")
	}
}

func TestStopDoesNotEndTheNewOwnerOfAnID(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	// During the grace time process 101 ends, and the system gives its ID
	// to a process that has nothing to do with the tree.
	var newOwner Identity
	clk.after(time.Second, func() {
		sys.remove(101)
		newOwner = sys.add(101, 1, 900)
	})

	if err := m.Stop(context.Background(), root, asking(5*time.Second)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !sys.has(newOwner) {
		t.Fatal("Stop ended the process that got the ID of a tree process")
	}
	if got, want := sys.killedPIDs(), []int{100}; !slices.Equal(got, want) {
		t.Errorf("Stop ended the processes %v, want %v", got, want)
	}
}

func TestStopReportsAProcessItCannotEnd(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	denied := errors.New("access is denied")
	sys.set(101, func(p *fakeProc) { p.killErr = denied })
	start := clk.now()

	err := m.Stop(context.Background(), root, StopOptions{})
	if !errors.Is(err, denied) {
		t.Fatalf("Stop: error = %v, want it to wrap %q", err, denied)
	}
	if !strings.Contains(err.Error(), "101") {
		t.Errorf("the error does not name process 101: %v", err)
	}
	// The root is ended all the same, and nothing is tried twice.
	if got, want := sys.killedPIDs(), []int{100, 101}; !slices.Equal(got, want) {
		t.Errorf("Stop tried to end the processes %v, want %v", got, want)
	}
	if took := elapsed(clk, start); took < stuckWait || took > stuckWait+time.Second {
		t.Errorf("Stop took %v, want about %v for a process that could still leave by itself", took, stuckWait)
	}
}

// The console host of a tree cannot be ended by the caller, and leaves by
// itself when the tree is gone.
func TestStopWaitsForAProcessThatLeavesAfterTheTree(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	sys.set(101, func(p *fakeProc) { p.killErr = errors.New("access is denied") })
	clk.after(500*time.Millisecond, func() { sys.remove(101) })

	if err := m.Stop(context.Background(), root, StopOptions{}); err != nil {
		t.Errorf("Stop: %v", err)
	}
}

func TestStopReportsAProcessThatStaysAfterTheHardEnd(t *testing.T) {
	m, sys, clk := fakeManager(t)
	root := sys.add(100, 1, 10)
	sys.add(101, 100, 20)
	sys.set(101, func(p *fakeProc) { p.deaf = true })
	start := clk.now()

	err := m.Stop(context.Background(), root, StopOptions{})
	if err == nil {
		t.Fatal("Stop returned no error although a process still runs")
	}
	if !strings.Contains(err.Error(), "101") {
		t.Errorf("the error does not name process 101: %v", err)
	}
	if took := elapsed(clk, start); took < defaultEndWait || took > defaultEndWait+time.Second {
		t.Errorf("Stop took %v, want it to wait %v for the process to go", took, defaultEndWait)
	}
	if got, want := sys.killedPIDs(), []int{100, 101}; !slices.Equal(got, want) {
		t.Errorf("Stop tried to end the processes %v, want each one once: %v", got, want)
	}
}

// A look can fail without an answer, for example when the system has no
// handle left. That must not read as "the tree has ended".
func TestStopReportsThatTheSystemCannotSayWhetherAProcessRuns(t *testing.T) {
	t.Run("the root", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		child := sys.add(101, 100, 20)
		sys.set(100, func(p *fakeProc) { p.lookErr = errShortage })
		start := clk.now()

		for _, opts := range []StopOptions{{}, asking(time.Minute)} {
			if err := m.Stop(context.Background(), root, opts); !errors.Is(err, errShortage) {
				t.Errorf("Stop with grace %v: error = %v, want it to wrap %q", opts.Grace, err, errShortage)
			}
		}
		// Nothing confirms that the ID still belongs to the process.
		if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
			t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
		}
		if !sys.has(root) || !sys.has(child) {
			t.Error("a process is gone after a Stop that could not tell whether the root runs")
		}
		if took := elapsed(clk, start); took != 0 {
			t.Errorf("Stop waited for %v", took)
		}
	})

	t.Run("a process that stays after the hard end", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		child := sys.add(101, 100, 20)
		sys.set(100, func(p *fakeProc) { p.leaves = 100 * time.Millisecond })
		// From this moment the system cannot say whether the child runs.
		clk.after(200*time.Millisecond, func() {
			sys.set(101, func(p *fakeProc) { p.lookErr, p.deaf = errShortage, true })
		})
		start := clk.now()

		const grace = 5 * time.Second
		err := m.Stop(context.Background(), root, asking(grace))
		if !errors.Is(err, errShortage) {
			t.Fatalf("Stop: error = %v, want it to wrap %q", err, errShortage)
		}
		if !strings.Contains(err.Error(), "101") {
			t.Errorf("the error does not name process 101: %v", err)
		}
		// The grace time ran out, and then the time for the hard end.
		if took := elapsed(clk, start); took < grace+defaultEndWait || took > grace+defaultEndWait+time.Second {
			t.Errorf("Stop took %v, want %v", took, grace+defaultEndWait)
		}
		if got, want := sys.killedPIDs(), []int{101}; !slices.Equal(got, want) {
			t.Errorf("Stop tried to end the processes %v, want %v", got, want)
		}
		if !sys.has(child) {
			t.Error("the process is gone from the table")
		}
	})

	t.Run("a process that the hard end ends", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		child := sys.add(101, 100, 20)
		clk.after(200*time.Millisecond, func() { sys.set(101, func(p *fakeProc) { p.lookErr = errShortage }) })

		if err := m.Stop(context.Background(), root, asking(time.Second)); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if got, want := sys.killedPIDs(), []int{100, 101}; !slices.Equal(got, want) {
			t.Errorf("Stop ended the processes %v, want %v", got, want)
		}
		if sys.has(root) || sys.has(child) {
			t.Error("a process still runs after Stop")
		}
	})

	t.Run("a process that the system refuses to end", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		refused := errors.New("the end was refused")
		clk.after(200*time.Millisecond, func() {
			sys.set(101, func(p *fakeProc) { p.lookErr, p.killErr = errShortage, refused })
		})
		start := clk.now()

		// The error of the end says more than the error of the look.
		const grace = time.Second
		err := m.Stop(context.Background(), root, asking(grace))
		if !errors.Is(err, refused) {
			t.Fatalf("Stop: error = %v, want it to wrap %q", err, refused)
		}
		if took := elapsed(clk, start); took < grace+stuckWait || took > grace+stuckWait+time.Second {
			t.Errorf("Stop took %v, want about %v", took, grace+stuckWait)
		}
	})

	t.Run("a look that fails for a moment", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		sys.set(100, func(p *fakeProc) { p.leaves = 100 * time.Millisecond })
		sys.set(101, func(p *fakeProc) { p.leaves = time.Second })
		clk.after(200*time.Millisecond, func() { sys.set(101, func(p *fakeProc) { p.lookErr = errShortage }) })
		clk.after(400*time.Millisecond, func() { sys.set(101, func(p *fakeProc) { p.lookErr = nil }) })
		start := clk.now()

		if err := m.Stop(context.Background(), root, asking(time.Minute)); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if len(sys.killed) != 0 {
			t.Errorf("Stop ended %v, but every process left by itself", sys.killed)
		}
		// Stop did not take the failed look for the end of the tree.
		if took := elapsed(clk, start); took < time.Second || took > 2*time.Second {
			t.Errorf("Stop took %v, want the 1s that the last process needed", took)
		}
	})
}

// A saved identity can outlive its process. When its ID has gone to a process
// that refuses a look, such as a service, Stop reports the mismatch and
// touches nothing.
func TestStopRefusesAnIDOfAProcessThatRefusesALook(t *testing.T) {
	m, sys, clk := fakeManager(t)
	// The process of the saved identity has ended. A process of someone
	// else has its ID now, and has started a process of its own.
	saved := Identity{PID: 100, Created: 10}
	stranger := sys.add(100, 1, 9000)
	child := sys.add(101, 100, 9010)
	sys.set(100, func(p *fakeProc) { p.lookErr = errRefused })
	// Not even a Manager that takes the identity for its own must ask.
	adopt(m, saved)
	start := clk.now()

	plain := StopOptions{Grace: time.Minute, Helper: testHelper}
	for _, opts := range []StopOptions{{}, plain, asking(time.Minute)} {
		// The second identity holds the creation stamp of the stranger. A
		// process that refuses a look is not ours with any stamp.
		for _, id := range []Identity{saved, stranger} {
			err := m.Stop(context.Background(), id, opts)
			if !errors.Is(err, ErrIdentityMismatch) {
				t.Errorf("Stop(%+v, grace %v): error = %v, want ErrIdentityMismatch", id, opts.Grace, err)
			}
		}
	}
	if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
		t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
	}
	if !sys.has(stranger) || !sys.has(child) {
		t.Error("a process of someone else is gone after Stop")
	}
	if took := elapsed(clk, start); took != 0 {
		t.Errorf("Stop waited for %v", took)
	}
}

// During a Stop a process of the tree can end, and its ID can pass to a
// process that refuses a look. That process is not part of the tree: Stop
// does not wait for it and does not end it.
func TestStopCountsAnIDThatWentToAProcessThatRefusesALookAsGone(t *testing.T) {
	stranger := Identity{PID: 101, Created: 9000}
	changeHands := func(sys *fakeSystem) {
		sys.remove(101)
		sys.add(stranger.PID, 1, stranger.Created)
		sys.set(101, func(p *fakeProc) { p.lookErr = errRefused })
	}

	t.Run("during the grace time", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		sys.set(100, func(p *fakeProc) { p.leaves = 100 * time.Millisecond })
		clk.after(200*time.Millisecond, func() { changeHands(sys) })
		start := clk.now()

		if err := m.Stop(context.Background(), root, asking(time.Minute)); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if len(sys.killed) != 0 {
			t.Errorf("Stop ended %v, but the tree left by itself", sys.killed)
		}
		if !sys.has(stranger) {
			t.Error("the process of someone else is gone after Stop")
		}
		if took := elapsed(clk, start); took > time.Second {
			t.Errorf("Stop took %v, want it to return when the tree was gone", took)
		}
	})

	t.Run("during the hard end", func(t *testing.T) {
		m, sys, _ := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		// Stop has recorded the tree when the ID changes hands.
		sys.beforeSnapshot = func(n int) {
			if n == 3 {
				changeHands(sys)
			}
		}

		if err := m.Stop(context.Background(), root, StopOptions{}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if got, want := sys.killedPIDs(), []int{100}; !slices.Equal(got, want) {
			t.Errorf("Stop ended the processes %v, want %v", got, want)
		}
		if !sys.has(stranger) {
			t.Error("the process of someone else is gone after Stop")
		}
	})
}

func TestStopReturnsWhenItsContextEnds(t *testing.T) {
	t.Run("during the grace time", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		child := sys.add(101, 100, 20)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		clk.after(2*time.Second, cancel)
		start := clk.now()

		err := m.Stop(ctx, root, asking(time.Minute))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stop: error = %v, want context.Canceled", err)
		}
		if len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
			t.Errorf("Stop ended %v after its context ended", sys.killed)
		}
		if !sys.has(root) || !sys.has(child) {
			t.Error("a process is gone although Stop was called off")
		}
		if took := elapsed(clk, start); took > 3*time.Second {
			t.Errorf("Stop went on for %v after its context ended at 2s", took)
		}
	})
	t.Run("before the call", func(t *testing.T) {
		m, sys, _ := fakeManager(t)
		root := sys.add(100, 1, 10)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := m.Stop(ctx, root, StopOptions{})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stop: error = %v, want context.Canceled", err)
		}
		if len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
			t.Errorf("Stop ended %v although its context had ended", sys.killed)
		}
	})
	t.Run("while it waits for the processes to go", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.set(100, func(p *fakeProc) { p.deaf = true })
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		clk.after(time.Second, cancel)

		err := m.Stop(ctx, root, StopOptions{})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stop: error = %v, want context.Canceled", err)
		}
	})
}

func TestStopNeverEndsTheCallingProcess(t *testing.T) {
	t.Run("as the root", func(t *testing.T) {
		m, sys, _ := fakeManager(t)
		self := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		sys.selfPID = 100

		for _, opts := range []StopOptions{{}, asking(time.Second)} {
			if err := m.Stop(context.Background(), self, opts); !errors.Is(err, errStopSelf) {
				t.Errorf("Stop of the calling process: error = %v, want errStopSelf", err)
			}
		}
		if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
			t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
		}
	})
	t.Run("inside a tree", func(t *testing.T) {
		m, sys, _ := fakeManager(t)
		// A wrong identity makes the caller a part of the tree: here the
		// identity names the process that started the caller.
		root := sys.add(100, 1, 10)
		sys.add(101, 100, 20)
		sys.add(102, 101, 30)
		sys.add(103, 100, 40)
		sys.selfPID = 102

		for _, opts := range []StopOptions{{}, asking(time.Second)} {
			if err := m.Stop(context.Background(), root, opts); !errors.Is(err, errStopSelf) {
				t.Errorf("Stop: error = %v, want errStopSelf", err)
			}
		}
		if len(sys.asked) != 0 || len(sys.killed) != 0 || len(sys.groupKilled) != 0 {
			t.Errorf("Stop touched processes: asked %v, ended %v, group ended %v", sys.asked, sys.killed, sys.groupKilled)
		}
	})
	t.Run("found in the tree during the stop", func(t *testing.T) {
		m, sys, clk := fakeManager(t)
		root := sys.add(100, 1, 10)
		sys.set(100, func(p *fakeProc) { p.deaf = true })
		sys.selfPID = 101
		var self Identity
		clk.after(100*time.Millisecond, func() { self = sys.add(101, 100, 20) })
		clk.after(300*time.Millisecond, func() { sys.remove(100) })

		err := m.Stop(context.Background(), root, StopOptions{})
		if !errors.Is(err, errStopSelf) {
			t.Errorf("Stop: error = %v, want errStopSelf", err)
		}
		if slices.Contains(sys.killedPIDs(), 101) {
			t.Error("Stop tried to end the calling process")
		}
		if !sys.has(self) {
			t.Error("the calling process is gone from the table")
		}
	})
}

func TestStopGoesOnWhenTheTableCannotBeRead(t *testing.T) {
	m, sys, _ := fakeManager(t)
	root := sys.add(100, 1, 10)
	child := sys.add(101, 100, 20)
	sys.listErr = errors.New("the table is closed")

	// The root is known without the table, so it is ended.
	if err := m.Stop(context.Background(), root, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if sys.has(root) {
		t.Error("the root still runs after Stop")
	}
	if !sys.has(child) {
		t.Error("Stop ended a process that it could not have found")
	}
}

func TestWaitForAProcessOfAnotherStarter(t *testing.T) {
	m, sys, clk := fakeManager(t)
	id := sys.add(100, 1, 10)
	clk.after(time.Second, func() { sys.remove(100) })
	start := clk.now()

	code, known, err := m.Wait(context.Background(), id)
	if err != nil || known || code != 0 {
		t.Errorf("Wait = %d, %v, %v; want 0, false, nil", code, known, err)
	}
	if took := elapsed(clk, start); took < time.Second {
		t.Errorf("Wait returned after %v, before the process ended", took)
	}

	// A process that does not run is not waited for.
	for _, gone := range []Identity{id, {PID: 100, Created: 11}, {}, {PID: -5}} {
		if _, known, err := m.Wait(context.Background(), gone); err != nil || known {
			t.Errorf("Wait(%+v) = known %v, %v; want false, nil", gone, known, err)
		}
	}
}
