package prep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// waitBound is the longest a test waits for a step that it expects. It fails the
// test only when a step does not happen.
const waitBound = 10 * time.Second

// gate blocks a call while it is on, until the test opens it. entered receives
// once for each call that blocks.
type gate struct {
	on      atomic.Bool
	entered chan struct{}
	open    chan struct{}
}

func newGate() *gate {
	return &gate{entered: make(chan struct{}, 4), open: make(chan struct{})}
}

// wait returns at once while the gate is off. While it is on, wait reports the
// call and blocks until the test opens the gate.
func (g *gate) wait() {
	if !g.on.Load() {
		return
	}
	g.entered <- struct{}{}
	<-g.open
}

// slowSpace returns a FreeSpace function that passes the gate first.
func slowSpace(g *gate, h *harness) func(string) (uint64, error) {
	return func(dir string) (uint64, error) {
		g.wait()
		return h.space.Free(dir)
	}
}

// slowFreeSpace is an edit function that makes the free-space check pass the gate.
func slowFreeSpace(g *gate) func(*Options, *harness) {
	return func(o *Options, h *harness) { o.FreeSpace = slowSpace(g, h) }
}

// slowSources lists the models after it passes the gate.
type slowSources struct {
	*fakeSources
	g *gate
}

func (s slowSources) List(ctx context.Context) ([]Source, error) {
	s.g.wait()
	return s.fakeSources.List(ctx)
}

// awaitValue receives from ch, or fails the test when the bound ends first.
func awaitValue[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitBound):
		t.Fatalf("%s did not happen in time", what)
		var zero T
		return zero
	}
}

// startAsync runs Start in a goroutine and returns the channel of its result.
func startAsync(h *harness) <-chan startResult {
	out := make(chan startResult, 1)
	go func() {
		job, err := h.svc.Start(context.Background(), h.request())
		out <- startResult{job: job, err: err}
	}()
	return out
}

// startResult is the result of an asynchronous Start.
type startResult struct {
	job apitypes.PrepJob
	err error
}

func TestTwoStartsAtOnceRunOneJob(t *testing.T) {
	g := newGate()
	g.on.Store(true)
	h := newHarness(t, blockConverter, slowFreeSpace(g))
	first := startAsync(h)
	awaitValue(t, g.entered, "the first start reached the free-space check")

	const want = "p-000000000001"
	if busy, job := h.svc.Running(); !busy || job != want {
		t.Fatalf("Running = %v, %q; want true, %q", busy, job, want)
	}
	_, err := h.svc.Start(context.Background(), h.request())
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != apitypes.CodePrepJobRunning || pe.Detail["job"] != want {
		t.Fatalf("second start error = %v, want %s for %s", err, apitypes.CodePrepJobRunning, want)
	}

	g.on.Store(false)
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != apitypes.CodePrepJobRunning || plan.Blockers[0].Detail["job"] != want {
		t.Errorf("plan blockers = %+v, want job_running for %s", plan.Blockers, want)
	}

	close(g.open)
	res := awaitValue(t, first, "the first start returned")
	if res.err != nil || res.job.ID != want {
		t.Fatalf("first start = %+v, %v; want job %s", res.job, res.err, want)
	}
	<-h.procs.started
	if n := len(h.procs.startedSpecs()); n != 1 {
		t.Errorf("processes started = %d, want 1", n)
	}
	if _, err := h.svc.Cancel(context.Background(), want); err != nil {
		t.Fatal(err)
	}
}

func TestStartGivesUpItsSlotOnARefusal(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	h.fleet.busy.Store(1)
	_, err := h.svc.Start(context.Background(), h.request())
	if got := errorCode(err); got != apitypes.CodePrepModelLoaded {
		t.Fatalf("Start error code = %q (%v), want %s", got, err, apitypes.CodePrepModelLoaded)
	}
	if busy, _ := h.svc.Running(); busy {
		t.Fatal("a refused start still holds the slot")
	}
	h.fleet.busy.Store(0)
	job, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatalf("the second start was refused: %v", err)
	}
	<-h.procs.started
	if _, err := h.svc.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
}

// TestStartGivesUpItsSlotOnAPanic: a check that panics does not keep the slot.
func TestStartGivesUpItsSlotOnAPanic(t *testing.T) {
	var boom atomic.Bool
	h := newHarness(t, blockConverter, func(o *Options, h *harness) {
		o.FreeSpace = func(dir string) (uint64, error) {
			if boom.Load() {
				panic("invented: a check panics")
			}
			return h.space.Free(dir)
		}
	})
	boom.Store(true)
	func() {
		defer func() { _ = recover() }()
		_, _ = h.svc.Start(context.Background(), h.request())
	}()
	if busy, _ := h.svc.Running(); busy {
		t.Fatal("a start that panicked still holds the slot")
	}
	boom.Store(false)
	job, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatalf("the start after the panic was refused: %v", err)
	}
	<-h.procs.started
	if _, err := h.svc.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
}

// TestCancelAndCloseDoNotWaitForASlowPlan: a Plan that is held in a disk read does
// not hold the lock, so Cancel and Close return while it waits.
func TestCancelAndCloseDoNotWaitForASlowPlan(t *testing.T) {
	ends := map[string]func(h *harness, id string) error{
		"cancel": func(h *harness, id string) error {
			_, err := h.svc.Cancel(context.Background(), id)
			return err
		},
		"close": func(h *harness, _ string) error {
			return h.svc.Close(context.Background())
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			g := newGate()
			h := newHarness(t, blockConverter, slowFreeSpace(g))
			job, err := h.svc.Start(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			<-h.procs.started

			g.on.Store(true)
			planDone := make(chan error, 1)
			go func() {
				_, err := h.svc.Plan(context.Background(), h.request())
				planDone <- err
			}()
			awaitValue(t, g.entered, "the plan reached the free-space check")

			endDone := make(chan error, 1)
			go func() { endDone <- end(h, job.ID) }()
			if err := awaitValue(t, endDone, name+" returned while the plan waits"); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			close(g.open)
			if err := awaitValue(t, planDone, "the plan returned"); err != nil {
				t.Fatalf("plan: %v", err)
			}
		})
	}
}

func TestOverviewDoesNotHoldTheLock(t *testing.T) {
	g := newGate()
	g.on.Store(true)
	h := newHarness(t, nil, func(o *Options, h *harness) {
		o.Sources = slowSources{fakeSources: h.sources, g: g}
	})
	overview := make(chan error, 1)
	var got apitypes.PrepOverview
	go func() {
		var err error
		got, err = h.svc.Overview(context.Background())
		overview <- err
	}()
	awaitValue(t, g.entered, "the overview reached the library")

	jobs := make(chan error, 1)
	go func() {
		_, err := h.svc.Jobs(context.Background())
		jobs <- err
	}()
	if err := awaitValue(t, jobs, "Jobs returned while the overview waits"); err != nil {
		t.Fatal(err)
	}

	close(g.open)
	if err := awaitValue(t, overview, "the overview returned"); err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != 1 {
		t.Errorf("sources = %d, want 1", len(got.Sources))
	}
}

// TestCloseDuringAStartLeavesNoJob: a start that is in its checks when Close runs
// starts no job, and it gives its slot back.
func TestCloseDuringAStartLeavesNoJob(t *testing.T) {
	g := newGate()
	g.on.Store(true)
	h := newHarness(t, blockConverter, slowFreeSpace(g))
	start := startAsync(h)
	awaitValue(t, g.entered, "the start reached the free-space check")

	closed := make(chan error, 1)
	go func() { closed <- h.svc.Close(context.Background()) }()
	if err := awaitValue(t, closed, "Close returned while the start waits"); err != nil {
		t.Fatalf("Close: %v", err)
	}

	close(g.open)
	res := awaitValue(t, start, "the start returned")
	if !errors.Is(res.err, errClosed) {
		t.Fatalf("start error = %v, want errClosed", res.err)
	}
	if busy, _ := h.svc.Running(); busy {
		t.Error("Running after the start was refused")
	}
	if list, _ := h.svc.Jobs(context.Background()); len(list.Jobs) != 0 {
		t.Errorf("jobs = %+v, want none", list.Jobs)
	}
	if st := stateOf(t, h); st.Running != nil {
		t.Errorf("the state holds a running job: %+v", st.Running)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("processes started = %d, want 0", n)
	}
	entries, err := os.ReadDir(filepath.Join(h.models, workFolder))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if jobFolder.MatchString(e.Name()) {
			t.Errorf("a job folder was made: %s", e.Name())
		}
	}
}

func TestStartAfterCloseIsRefused(t *testing.T) {
	h := newHarness(t, nil, nil)
	// The daemon runs Recover before it offers the service, so the state is known.
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Start(context.Background(), h.request()); !errors.Is(err, errClosed) {
		t.Fatalf("Start after Close = %v, want errClosed", err)
	}
	if _, err := h.svc.Plan(context.Background(), h.request()); err != nil {
		t.Errorf("Plan after Close: %v", err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("processes started = %d, want 0", n)
	}
}

func TestRunningFollowsTheJob(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	if busy, _ := h.svc.Running(); busy {
		t.Fatal("Running before any start")
	}
	job, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	if busy, id := h.svc.Running(); !busy || id != job.ID {
		t.Fatalf("Running = %v, %q; want true, %q", busy, id, job.ID)
	}
	if _, err := h.svc.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	if busy, _ := h.svc.Running(); busy {
		t.Fatal("Running after the job ended")
	}
}

// TestCloseEndsTheRemovalWait: a removal that keeps failing waits through the clock.
// When Close gives up its wait, the wait ends, and the entry waits for Recover.
func TestCloseEndsTheRemovalWait(t *testing.T) {
	h := newHarness(t, blockConverter, func(o *Options, h *harness) {
		o.RemoveAll = func(string) error { return errors.New("invented: file in use") }
		h.clock.holdWaits = true
	})
	job, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.svc.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close = %v, want context.Canceled", err)
	}
	end := h.waitEnd()
	if end.ID != job.ID || end.State != apitypes.PrepJobCancelled {
		t.Fatalf("job ended as %+v", end)
	}
	st := stateOf(t, h)
	if len(st.Pending) != 1 || st.Pending[0].JobID != job.ID {
		t.Errorf("pending = %+v, want the job kept for Recover", st.Pending)
	}
}

// TestReservedSlotIsSeenByEveryRead: while a start holds the slot and has not
// committed its job, the other calls see the reservation as a running job, except
// Overview, which lists only committed jobs. Cancel of the reserved ID answers as for
// an unknown job, and it leaves the reservation alone.
func TestReservedSlotIsSeenByEveryRead(t *testing.T) {
	g := newGate()
	g.on.Store(true)
	h := newHarness(t, blockConverter, slowFreeSpace(g))
	settleMissingState(t, h)
	ctx := context.Background()
	const reserved = "p-000000000001"
	start := startAsync(h)
	awaitValue(t, g.entered, "the start reached the free-space check")

	if busy, job := h.svc.Running(); !busy || job != reserved {
		t.Fatalf("Running = %v, %q; want true, %q", busy, job, reserved)
	}

	if _, err := h.svc.Cancel(ctx, reserved); errorCode(err) != apitypes.CodePrepJobNotFound {
		t.Errorf("Cancel of the reserved ID = %v, want %s", err, apitypes.CodePrepJobNotFound)
	}
	if _, err := h.svc.Cancel(ctx, "p-00000000ffff"); errorCode(err) != apitypes.CodePrepJobNotFound {
		t.Errorf("Cancel of an unknown ID = %v, want %s", err, apitypes.CodePrepJobNotFound)
	}
	if busy, job := h.svc.Running(); !busy || job != reserved {
		t.Fatalf("Running after Cancel = %v, %q; the reservation was touched", busy, job)
	}

	if err := h.svc.Recover(ctx); err == nil {
		t.Error("Recover ran while a start holds the slot")
	}
	if _, err := os.Stat(filepath.Join(h.home, "state", "prep.json")); !os.IsNotExist(err) {
		t.Errorf("Recover changed the state while a start holds the slot: %v", err)
	}
	if busy, job := h.svc.Running(); !busy || job != reserved {
		t.Fatalf("Running after Recover = %v, %q; the reservation was touched", busy, job)
	}

	ov, err := h.svc.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Jobs) != 0 {
		t.Errorf("Overview jobs = %+v, want none: a reservation is not a job yet", ov.Jobs)
	}
	if len(ov.Sources) != 1 {
		t.Errorf("Overview sources = %d, want 1", len(ov.Sources))
	}

	// Plan reads the free space too. The gate is off for it, so only the start blocks.
	g.on.Store(false)
	plan, err := h.svc.Plan(ctx, h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 || plan.Blockers[0].Code != apitypes.CodePrepJobRunning || plan.Blockers[0].Detail["job"] != reserved {
		t.Errorf("Plan blockers = %+v, want job_running for %s", plan.Blockers, reserved)
	}

	// A bad recipe or model ID is refused as a running job, before it is looked up.
	badRecipe := apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "gguf-no-such-recipe"}
	if _, err := h.svc.Start(ctx, badRecipe); errorCode(err) != apitypes.CodePrepJobRunning {
		t.Errorf("Start with a bad recipe during a reservation = %v, want %s", err, apitypes.CodePrepJobRunning)
	}
	badModel := apitypes.PrepRequest{ModelID: "no-such-model", RecipeID: "gguf-deepseek41"}
	if _, err := h.svc.Start(ctx, badModel); errorCode(err) != apitypes.CodePrepJobRunning {
		t.Errorf("Start with a bad model during a reservation = %v, want %s", err, apitypes.CodePrepJobRunning)
	}

	close(g.open)
	res := awaitValue(t, start, "the start returned")
	if res.err != nil || res.job.ID != reserved {
		t.Fatalf("start = %+v, %v; want job %s", res.job, res.err, reserved)
	}
	<-h.procs.started
	if _, err := h.svc.Cancel(ctx, reserved); err != nil {
		t.Fatal(err)
	}
}
