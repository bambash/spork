package fleet

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// thirdModel is a third demo model of the fake engine.
const thirdModel = "demo-garnish-2b-vision"

// saveFor saves launch settings for a model, and fails the test on an error.
func (h *harness) saveFor(model string, options map[string]any) {
	h.t.Helper()
	if _, err := h.m.SaveSettings(h.t.Context(), model, options); err != nil {
		h.t.Fatalf("SaveSettings %s: %v", model, err)
	}
}

// refuse makes every start of the model that names no settings fail at
// once, as an engine that cannot run the model does.
func (h *harness) refuse(model string) {
	h.t.Helper()
	h.saveFor(model, map[string]any{"fail": string(fake.FailRefuse)})
}

// newest returns the newest instance.
func (h *harness) newest() apitypes.Instance {
	h.t.Helper()
	list := h.m.List()
	if len(list) == 0 {
		h.t.Fatal("the fleet shows no instance")
	}
	return list[0]
}

// failOnDemand has Swap load the model with nothing to replace, lets its
// load fail, and returns the failed instance.
func (h *harness) failOnDemand(model string) apitypes.Instance {
	h.t.Helper()
	started, err := h.m.Swap(h.t.Context(), Want{Model: model}, "")
	if err != nil {
		h.t.Fatalf("Swap %s: %v", model, err)
	}
	failed := h.ended(started.ID)
	if failed.State != apitypes.InstanceFailed {
		h.t.Fatalf("the load on demand of %s ended as %s, want failed", model, failed.State)
	}
	return failed
}

// wantStarts checks the number of engine processes that the fleet started.
func (h *harness) wantStarts(want int) {
	h.t.Helper()
	if got := len(h.procs.specs()); got != want {
		h.t.Errorf("%d engine starts, want %d", got, want)
	}
}

// wantMarked checks that err is the marked LoadError of a model whose engine
// refused it.
func wantMarked(t *testing.T, err error, model string) *LoadError {
	t.Helper()
	var failed *LoadError
	if !errors.As(err, &failed) || !failed.Marked {
		t.Fatalf("error = %v, want a marked LoadError", err)
	}
	if failed.Model != model || failed.Code != apitypes.FailureEngineExited ||
		failed.Class != string(engine.ExitRefusedSetting) || failed.Reason == "" || failed.FailedAt.IsZero() {
		t.Errorf("LoadError = %+v, want the refused load of %s", failed, model)
	}
	return failed
}

// changingModels is the demo models with a stamp that a test changes.
type changingModels struct {
	inner *StaticModels
	mu    sync.Mutex
	stamp string
}

func (c *changingModels) setStamp(stamp string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stamp = stamp
}

func (c *changingModels) List(ctx context.Context) ([]ModelEntry, error) {
	entries, err := c.inner.List(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range entries {
		entries[i].Stamp = c.stamp
	}
	return entries, err
}

func (c *changingModels) Resolve(ctx context.Context, id string) (ModelEntry, error) {
	entry, err := c.inner.Resolve(ctx, id)
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.Stamp = c.stamp
	return entry, err
}

// changingInstalls is the built-in copy of the fake engine with a version
// that a test changes.
type changingInstalls struct {
	inner   *StaticInstalls
	mu      sync.Mutex
	version string
}

func (c *changingInstalls) setVersion(version string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version = version
}

func (c *changingInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	inst, caps, err := c.inner.Installation(ctx, id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.version != "" {
		inst.Version = c.version
	}
	return inst, caps, err
}

func TestAFailedSwapBringsTheEvictedModelBack(t *testing.T) {
	h := newHarness(t)
	old := h.untilState(h.start(map[string]any{"speed": 42.0}).ID, apitypes.InstanceReady)
	// A saved setting of the old model must not change the model that comes
	// back.
	h.save(map[string]any{"speed": 7.0})
	h.refuse(otherModel)

	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if swapped.StartReason != apitypes.StartReasonOnDemand {
		t.Errorf("the start reason of the load on demand = %q, want %q", swapped.StartReason, apitypes.StartReasonOnDemand)
	}
	failed := h.ended(swapped.ID)
	wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitRefusedSetting)

	back := h.newest()
	if back.Model != demoModel || back.StartReason != apitypes.StartReasonSwapFailed {
		t.Fatalf("the newest instance = %+v, want %s again with the start reason %s", back, demoModel, apitypes.StartReasonSwapFailed)
	}
	back = h.untilState(back.ID, apitypes.InstanceReady)
	if fmt.Sprint(back.Settings["speed"]) != "42" {
		t.Errorf("the model came back with the settings %v, want the speed 42 that it ran with", back.Settings)
	}
	if got := h.get(old.ID); got.StopReason != apitypes.StopReasonSwap {
		t.Errorf("the old instance has the stop reason %q, want swap", got.StopReason)
	}
	h.wantStarts(3)

	_, err = h.m.Ready(failed.ID)
	var loadErr *LoadError
	if !errors.As(err, &loadErr) || loadErr.Marked || loadErr.Code != apitypes.FailureEngineExited ||
		loadErr.Class != string(engine.ExitRefusedSetting) || loadErr.Reason == "" {
		t.Errorf("Ready of the failed instance = %v, want an unmarked LoadError with its failure", err)
	}
	announced := false
	for _, e := range h.events.all(back.ID) {
		announced = announced || e.StartReason == apitypes.StartReasonSwapFailed
	}
	if !announced {
		t.Error("no event of the instance that came back carries its start reason")
	}
}

func TestAFailedStartFromTheWorkbenchBringsNothingBack(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	if err := h.m.Stop(t.Context(), old.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.refuse(otherModel)
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.StartReason != "" {
		t.Errorf("the start reason of a start from the workbench = %q, want none", started.StartReason)
	}
	wantFailure(t, h.ended(started.ID), apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	if got := h.newest(); got.ID != started.ID {
		t.Errorf("the newest instance is %s of %s, want the failed start: nothing comes back", got.ID, got.Model)
	}
	h.wantStarts(2)
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Errorf("CheckLoad after a failed start from the workbench = %v, want nil: only a load on demand marks", err)
	}
}

func TestTheModelThatComesBackIsNotBroughtBackTwice(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.refuse(otherModel)
	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	h.eventually("the instance that comes back", func() bool { return h.newest().StartReason == apitypes.StartReasonSwapFailed })
	back := h.newest()
	// The model that comes back fails too, before it is ready.
	h.procs.exit(h.procs.last().id, fake.ExitRefused, refusedLine)
	wantFailure(t, h.ended(back.ID), apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	h.ended(swapped.ID)
	h.wantStarts(3)
	if got := h.newest(); got.ID != back.ID {
		t.Errorf("the newest instance is %s, want the one that came back and failed: nothing more starts", got.ID)
	}
}

func TestASecondLoadOnDemandOfAFailedModelStartsAndStopsNothing(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.refuse(otherModel)
	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	h.ended(swapped.ID)
	back := h.untilState(h.newest().ID, apitypes.InstanceReady)
	starts, stops := len(h.procs.specs()), len(h.procs.stops())

	_, err = h.m.Swap(t.Context(), Want{Model: otherModel}, back.ID)
	wantMarked(t, err, otherModel)
	wantMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
	h.wantStarts(starts)
	if n := len(h.procs.stops()); n != stops {
		t.Errorf("%d stops, want %d: a marked load unloads nothing", n, stops)
	}
	if got := h.get(back.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the model that came back is %s, want ready", got.State)
	}
	if err := h.m.CheckLoad(t.Context(), Want{Model: demoModel}); err != nil {
		t.Errorf("CheckLoad of the model that runs = %v, want nil", err)
	}
}

func TestAMarkedLoadIsTriedAgainWhenSomethingChanged(t *testing.T) {
	tests := []struct {
		name   string
		change func(h *harness, models *changingModels, installs *changingInstalls) *harness
	}{
		{"the model files", func(h *harness, models *changingModels, _ *changingInstalls) *harness {
			models.setStamp("after")
			return h
		}},
		{"the engine copy", func(h *harness, _ *changingModels, installs *changingInstalls) *harness {
			installs.setVersion("9.9.9-other")
			return h
		}},
		{"the launch settings", func(h *harness, _ *changingModels, _ *changingInstalls) *harness {
			h.saveFor(otherModel, map[string]any{"fail": string(fake.FailRefuse), "speed": 7.0})
			return h
		}},
		{"the age of the mark", func(h *harness, _ *changingModels, _ *changingInstalls) *harness {
			h.elapse(markAge)
			return h
		}},
		{"a restart of the daemon", func(h *harness, _ *changingModels, _ *changingInstalls) *harness {
			return h.restart()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var models *changingModels
			var installs *changingInstalls
			h := newHarness(t, func(d *Deps) {
				models = &changingModels{inner: demoModels(t), stamp: "before"}
				installs = &changingInstalls{inner: d.Installs.(*StaticInstalls)}
				d.Models, d.Installs = models, installs
			})
			h.refuse(otherModel)
			h.failOnDemand(otherModel)
			wantMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)

			h = tt.change(h, models, installs)
			starts := len(h.procs.specs())
			if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
				t.Fatalf("CheckLoad after the change = %v, want nil", err)
			}
			h.failOnDemand(otherModel)
			h.wantStarts(starts + 1)
		})
	}
}

func TestAStartFromTheWorkbenchTriesAMarkedModel(t *testing.T) {
	h := newHarness(t)
	h.refuse(otherModel)
	h.failOnDemand(otherModel)
	starts := len(h.procs.specs())
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("Start of a marked model: %v", err)
	}
	h.ended(started.ID)
	h.wantStarts(starts + 1)
	wantMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
}

// wantMemoryMarked checks that err is the marked LoadError of a model whose
// engine ran out of memory, and returns it.
func wantMemoryMarked(t *testing.T, err error, model string) *LoadError {
	t.Helper()
	var failed *LoadError
	if !errors.As(err, &failed) || !failed.Marked {
		t.Fatalf("error = %v, want a marked LoadError", err)
	}
	if failed.Model != model || failed.Class != string(engine.ExitOutOfMemory) || failed.FailedAt.IsZero() {
		t.Errorf("LoadError = %+v, want the load of %s that ran out of memory", failed, model)
	}
	return failed
}

// saveRAMFailure makes every load of the model run out of memory after two
// seconds of pretend time.
func (h *harness) saveRAMFailure(model string) {
	h.t.Helper()
	h.saveFor(model, map[string]any{"fail": string(fake.FailLoadRAM), "load-time": 2.0})
}

func TestALoadThatRanOutOfMemoryIsTriedAgainSooner(t *testing.T) {
	h := newHarness(t)
	h.saveRAMFailure(otherModel)
	h.failOnDemand(otherModel)
	failed := wantMemoryMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
	if want := memoryMarkAge - h.clock.Now().Sub(failed.FailedAt); failed.RetryAfter != want {
		t.Errorf("RetryAfter = %v, want %v", failed.RetryAfter, want)
	}

	h.elapse(memoryMarkAge - time.Second)
	left := wantMemoryMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
	if left.RetryAfter <= 0 || left.RetryAfter > time.Second {
		t.Errorf("RetryAfter one second before the end = %v, want more than 0 and at most 1 s", left.RetryAfter)
	}
	starts := len(h.procs.specs())

	h.elapse(time.Second)
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Fatalf("CheckLoad at the end of the wait = %v, want nil", err)
	}
	h.failOnDemand(otherModel)
	h.wantStarts(starts + 1)
	wantMemoryMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
}

func TestAClientThatRetriesEverySecondStartsFewLoads(t *testing.T) {
	h := newHarness(t)
	h.saveRAMFailure(otherModel)
	start := h.clock.Now()
	for h.clock.Now().Sub(start) < 15*time.Minute {
		if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err == nil {
			h.failOnDemand(otherModel)
		}
		h.elapse(time.Second)
	}
	h.wantStarts(3)
}

// TestARetryTimeNeverPassesTheAgeOfItsClass: the harness clock moves forward
// only, so a clock that was corrected back after a failure is tested on the
// computation. The time left stays at the age of the class.
func TestARetryTimeNeverPassesTheAgeOfItsClass(t *testing.T) {
	failedAt := testStart()
	backAnHour := failedAt.Add(-time.Hour)
	if got := retryLeft(string(engine.ExitOutOfMemory), failedAt, backAnHour); got != memoryMarkAge {
		t.Errorf("time left after the clock moved back = %v, want %v", got, memoryMarkAge)
	}
	if got := retryLeft(string(engine.ExitRefusedSetting), failedAt, backAnHour); got != markAge {
		t.Errorf("time left of another class after the clock moved back = %v, want %v", got, markAge)
	}
	if got := retryLeft(string(engine.ExitOutOfMemory), failedAt, failedAt.Add(time.Minute)); got != memoryMarkAge-time.Minute {
		t.Errorf("time left one minute after the failure = %v, want %v", got, memoryMarkAge-time.Minute)
	}
}

func TestTheOtherFailureClassesKeepTheirTime(t *testing.T) {
	tests := []struct {
		class engine.ExitClass
		want  time.Duration
	}{
		{engine.ExitClean, markAge},
		{engine.ExitRefusedSetting, markAge},
		{engine.ExitOutOfMemory, memoryMarkAge},
		{engine.ExitMissingLibrary, markAge},
		{engine.ExitPortInUse, markAge},
		{engine.ExitCrash, markAge},
		{engine.ExitUnknown, markAge},
	}
	for _, tt := range tests {
		if got := markAgeOf(string(tt.class)); got != tt.want {
			t.Errorf("markAgeOf(%s) = %v, want %v", tt.class, got, tt.want)
		}
	}

	h := newHarness(t)
	h.refuse(otherModel)
	h.failOnDemand(otherModel)
	h.elapse(memoryMarkAge)
	got := wantMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
	if got.RetryAfter != 0 {
		t.Errorf("RetryAfter = %v, want 0 for a refused setting", got.RetryAfter)
	}
}

func TestAStartFromTheWorkbenchTriesALoadThatRanOutOfMemory(t *testing.T) {
	h := newHarness(t)
	h.saveRAMFailure(otherModel)
	h.failOnDemand(otherModel)
	starts := len(h.procs.specs())
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel})
	if err != nil {
		t.Fatalf("Start of a model that ran out of memory: %v", err)
	}
	h.ended(started.ID)
	h.wantStarts(starts + 1)
	wantMemoryMarked(t, h.m.CheckLoad(t.Context(), Want{Model: otherModel}), otherModel)
}

func TestALoadThatBecomesReadyClearsTheMark(t *testing.T) {
	h := newHarness(t)
	h.refuse(otherModel)
	h.failOnDemand(otherModel)
	started, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Options: map[string]any{"fail": string(fake.FailNone)}})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Errorf("CheckLoad after a load that became ready = %v, want nil", err)
	}
	starts := len(h.procs.specs())
	h.failOnDemand(otherModel)
	h.wantStarts(starts + 1)
}

func TestAStopOfALoadOnDemandBringsNothingBackAndMarksNothing(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.saveFor(otherModel, map[string]any{"load-time": 600.0})
	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if _, err := h.m.RequestStop(swapped.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	if got := h.ended(swapped.ID); got.State != apitypes.InstanceStopped {
		t.Errorf("the stopped load is %s, want stopped", got.State)
	}
	h.wantStarts(2)
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Errorf("CheckLoad after a stop = %v, want nil", err)
	}
}

func TestTheFleetRemembersAtMostMarkLimitFailedLoads(t *testing.T) {
	h := newHarness(t)
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	for i := range markLimit + 1 {
		h.m.markLocked(Want{Model: fmt.Sprintf("model-%03d", i)}, loadMark{failure: LoadError{FailedAt: testStart().Add(time.Duration(i) * time.Second)}})
	}
	if n := len(h.m.marks); n != markLimit {
		t.Errorf("%d marks, want %d", n, markLimit)
	}
	if _, ok := h.m.marks[Want{Model: "model-000"}]; ok {
		t.Error("the oldest mark stays")
	}
	if _, ok := h.m.marks[Want{Model: fmt.Sprintf("model-%03d", markLimit)}]; !ok {
		t.Error("the newest mark is missing")
	}
}

func TestOnlyAFailureThatRepeatsMarksTheModel(t *testing.T) {
	tests := []struct {
		code  string
		class engine.ExitClass
		want  bool
	}{
		{apitypes.FailureEngineExited, engine.ExitRefusedSetting, true},
		{apitypes.FailureEngineExited, engine.ExitOutOfMemory, true},
		{apitypes.FailureEngineExited, engine.ExitMissingLibrary, true},
		{apitypes.FailureEngineExited, engine.ExitCrash, true},
		{apitypes.FailureEngineExited, engine.ExitClean, true},
		{apitypes.FailureEngineExited, engine.ExitUnknown, true},
		{apitypes.FailureLoadFailed, engine.ExitOutOfMemory, true},
		{apitypes.FailureEngineExited, engine.ExitPortInUse, false},
		{apitypes.FailureReadyTimeout, engine.ExitUnknown, false},
		{apitypes.FailureStopFailed, engine.ExitUnknown, false},
		{apitypes.FailureDaemonRestarted, engine.ExitUnknown, false},
		{apitypes.FailureEndedWhileAway, engine.ExitUnknown, false},
		{apitypes.FailureLeftRunning, engine.ExitUnknown, false},
	}
	for _, tt := range tests {
		if got := marksLoad(&apitypes.InstanceFailure{Code: tt.code, Class: string(tt.class)}); got != tt.want {
			t.Errorf("marksLoad(%s, %s) = %v, want %v", tt.code, tt.class, got, tt.want)
		}
	}
	if marksLoad(nil) {
		t.Error("marksLoad(nil) = true, want false")
	}
}

func TestALoadReasonIsOneSentenceWithNoPath(t *testing.T) {
	classes := []engine.ExitClass{engine.ExitClean, engine.ExitRefusedSetting, engine.ExitOutOfMemory,
		engine.ExitMissingLibrary, engine.ExitPortInUse, engine.ExitCrash, engine.ExitUnknown}
	codes := []string{apitypes.FailureEngineExited, apitypes.FailureLoadFailed, apitypes.FailureReadyTimeout}
	for _, class := range classes {
		for _, code := range codes {
			reason := loadReason(code, string(class))
			if reason == "" || !strings.HasSuffix(reason, ".") || strings.ContainsAny(reason, `/\:`) {
				t.Errorf("loadReason(%s, %s) = %q, want one sentence with no path", code, class, reason)
			}
		}
	}
}

func TestTwoLoadsOnDemandAtOnceBringTheEvictedModelBackOnce(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.refuse(otherModel)
	h.refuse(thirdModel)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.startGate = gate })
	first := make(chan error, 1)
	go func() {
		_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
		first <- err
	}()
	h.eventually("the start of the first load on demand", func() bool { return len(h.procs.specs()) == 2 })
	// The second load finds the place taken.
	_, err := h.m.Swap(t.Context(), Want{Model: thirdModel}, old.ID)
	wantCode(t, err, apitypes.CodeBusy)
	h.procs.set(func(p *fakeProcs) { p.startGate = nil })
	close(gate)
	if err := <-first; err != nil {
		t.Fatalf("the first Swap: %v", err)
	}
	h.eventually("the model that comes back", func() bool { return h.newest().StartReason == apitypes.StartReasonSwapFailed })
	back := h.untilState(h.newest().ID, apitypes.InstanceReady)
	if back.Model != demoModel {
		t.Errorf("the model that came back is %s, want %s", back.Model, demoModel)
	}
	h.wantStarts(3)
	comebacks := 0
	for _, in := range h.m.List() {
		if in.StartReason == apitypes.StartReasonSwapFailed {
			comebacks++
		}
	}
	if comebacks != 1 {
		t.Errorf("%d instances came back, want 1", comebacks)
	}
}

func TestALoadOnDemandOfTheFailedModelWhileTheEvictedModelComesBack(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.refuse(otherModel)
	first, second := make(chan struct{}), make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.startGate = first })
	swapped := make(chan error, 1)
	go func() {
		_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
		swapped <- err
	}()
	h.eventually("the start of the load on demand", func() bool { return len(h.procs.specs()) == 2 })
	// The start of the model that comes back waits at the second gate.
	h.procs.set(func(p *fakeProcs) { p.startGate = second })
	close(first)
	if err := <-swapped; err != nil {
		t.Fatalf("Swap: %v", err)
	}
	h.eventually("the start of the model that comes back", func() bool { return len(h.procs.specs()) == 3 })

	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, "")
	wantMarked(t, err, otherModel)
	h.wantStarts(3)

	h.procs.set(func(p *fakeProcs) { p.startGate = nil })
	close(second)
	h.eventually("the instance that comes back", func() bool { return h.newest().StartReason == apitypes.StartReasonSwapFailed })
	back := h.untilState(h.newest().ID, apitypes.InstanceReady)
	if back.Model != demoModel {
		t.Errorf("the model that came back is %s, want %s", back.Model, demoModel)
	}
	h.wantStarts(3)
}

func TestAStopWhileTheEvictedModelComesBackEndsIt(t *testing.T) {
	h := newHarness(t)
	old := h.readyDemo()
	h.refuse(otherModel)
	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	h.eventually("the instance that comes back", func() bool { return h.newest().StartReason == apitypes.StartReasonSwapFailed })
	back := h.newest()
	if _, err := h.m.RequestStop(back.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	if got := h.ended(back.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance that came back = %s with %+v, want stopped with no failure", got.State, got.Failure)
	}
	h.ended(swapped.ID)
	h.wantStarts(3)
	if got := h.newest(); got.ID != back.ID {
		t.Errorf("the newest instance is %s, want the stopped one: nothing more starts", got.ID)
	}
}

// servedName returns the name that the engine serves a demo model under.
func servedName(t *testing.T, model string) string {
	t.Helper()
	for _, m := range fake.DemoModels() {
		if m.Ref.ID == model {
			return m.Ref.Name
		}
	}
	t.Fatalf("the fake engine has no model %s", model)
	return ""
}

func TestMarkRefusedStartMarksOnlyALoadOnDemand(t *testing.T) {
	h := newHarness(t)
	found, err := h.m.resolve(t.Context(), otherModel)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	schema := found.adapter.Schema(found.capabilities)
	options := launchOptions(nil, h.m.saved.get(found.model.Ref.ID), nil, schema, found.model.Ref.ContextLength).Options

	h.m.markRefusedStart(startNote{}, found, options, "")
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Fatalf("CheckLoad after a start that is no load on demand = %v, want nil", err)
	}

	h.m.markRefusedStart(startNote{onDemand: true}, found, options, "")
	var failed *LoadError
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); !errors.As(err, &failed) || !failed.Marked {
		t.Fatalf("CheckLoad after a refused load on demand = %v, want a marked LoadError", err)
	}
	if failed.Code != apitypes.FailureLoadFailed || failed.Class != string(engine.ExitRefusedSetting) {
		t.Errorf("LoadError = %+v, want the code load_failed and the class refused_setting", failed)
	}
}

func TestARefusedPlanOfALoadOnDemandMarksTheModel(t *testing.T) {
	served := servedName(t, otherModel)
	// The plan of the other model breaks a rule of the engine contract, so
	// CheckPlan refuses it before any process starts.
	script := &scriptedEngine{plan: func(plan engine.LaunchPlan) engine.LaunchPlan {
		if slices.Contains(plan.Args, served) {
			return engine.MaskSecrets(plan)
		}
		return plan
	}}
	h := newHarness(t, scripted(t, script))
	old := h.readyDemo()

	_, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	wantCode(t, err, apitypes.CodeLaunchRefused)
	h.eventually("the model that comes back", func() bool { return h.newest().StartReason == apitypes.StartReasonSwapFailed })
	back := h.untilState(h.newest().ID, apitypes.InstanceReady)
	if back.Model != demoModel {
		t.Errorf("the model that came back is %s, want %s", back.Model, demoModel)
	}

	starts, stops := len(h.procs.specs()), len(h.procs.stops())
	_, err = h.m.Swap(t.Context(), Want{Model: otherModel}, back.ID)
	var failed *LoadError
	if !errors.As(err, &failed) || !failed.Marked || failed.Code != apitypes.FailureLoadFailed ||
		failed.Class != string(engine.ExitRefusedSetting) {
		t.Fatalf("second Swap = %v, want a marked LoadError with the code load_failed and the class refused_setting", err)
	}
	h.wantStarts(starts)
	if n := len(h.procs.stops()); n != stops {
		t.Errorf("%d stops, want %d: a marked load stops nothing", n, stops)
	}
}

func TestAModelThatComesBackReadsNoSavedSettings(t *testing.T) {
	h := newHarness(t)
	old := h.untilState(h.start(map[string]any{}).ID, apitypes.InstanceReady)
	// Settings saved after the old instance started must not reach the model
	// that comes back.
	h.save(map[string]any{"speed": 7.0})
	h.refuse(otherModel)

	swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel}, old.ID)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	h.ended(swapped.ID)
	back := h.untilState(h.newest().ID, apitypes.InstanceReady)
	if back.StartReason != apitypes.StartReasonSwapFailed {
		t.Fatalf("the newest instance has the start reason %q, want %q", back.StartReason, apitypes.StartReasonSwapFailed)
	}
	if _, saved := back.Settings["speed"]; saved {
		t.Errorf("the model came back with the saved speed %v, want none", back.Settings["speed"])
	}
	if _, from := back.SettingSources["speed"]; from {
		t.Errorf("the setting speed comes from %q, want no source", back.SettingSources["speed"])
	}
}

func TestComebackOptionsGivesTheOptionsOfTheInstance(t *testing.T) {
	shown := map[string]any{"speed": 42.0}
	out, exact := comebackOptions(nil, shown)
	if exact || !maps.Equal(out, shown) {
		t.Errorf("comebackOptions(nil, shown) = %v, %v; want a copy of shown and false", out, exact)
	}
	out["speed"] = 1.0
	if shown["speed"] != 42.0 {
		t.Error("changing the result changed the shown settings")
	}

	out, exact = comebackOptions(nil, nil)
	if out == nil || len(out) != 0 || exact {
		t.Errorf("comebackOptions(nil, nil) = %v, %v; want an empty map and false", out, exact)
	}

	out, exact = comebackOptions(engine.Options{}, shown)
	if out == nil || len(out) != 0 || !exact {
		t.Errorf("comebackOptions(empty, shown) = %v, %v; want an empty map and true", out, exact)
	}

	sent := engine.Options{
		"flag":  engine.Bool(true),
		"count": engine.Int(3),
		"ratio": engine.Float(0.5),
		"name":  engine.String("pretend"),
	}
	out, exact = comebackOptions(sent, shown)
	if !exact {
		t.Error("comebackOptions(sent, shown) is not exact")
	}
	if b, ok := out["flag"].(bool); !ok || !b {
		t.Errorf("flag = %#v, want true as bool", out["flag"])
	}
	if n, ok := out["count"].(int64); !ok || n != 3 {
		t.Errorf("count = %#v, want 3 as int64", out["count"])
	}
	if f, ok := out["ratio"].(float64); !ok || f != 0.5 {
		t.Errorf("ratio = %#v, want 0.5 as float64", out["ratio"])
	}
	if s, ok := out["name"].(string); !ok || s != "pretend" {
		t.Errorf("name = %#v, want pretend as string", out["name"])
	}
	if _, ok := out["speed"]; ok {
		t.Error("the shown settings leak into the options that the instance sent")
	}
}
