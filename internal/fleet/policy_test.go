package fleet

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// setPolicy sets the policy of the fleet, and fails the test on an error.
func (h *harness) setPolicy(minutes int, pinned ...string) apitypes.FleetPolicy {
	h.t.Helper()
	if pinned == nil {
		pinned = []string{}
	}
	got, err := h.m.SetPolicy(apitypes.FleetPolicy{IdleUnloadMinutes: minutes, Pinned: pinned})
	if err != nil {
		h.t.Fatalf("SetPolicy: %v", err)
	}
	return got
}

// readyDemo starts the demo model and lets the time pass until it is ready.
func (h *harness) readyDemo() apitypes.Instance {
	h.t.Helper()
	started := h.start(nil)
	return h.untilState(started.ID, apitypes.InstanceReady)
}

// untilAsleep waits in real time until the clock has seen at least changes
// changes in all and a goroutine sleeps on it. It does not move the time.
func (h *harness) untilAsleep(changes int) {
	h.t.Helper()
	h.eventually("a sleep on the clock", func() bool {
		seen, asleep := h.clock.state()
		return seen >= changes && asleep >= 1
	})
}

// untilAwake waits in real time until the clock has seen at least changes
// changes in all and no goroutine sleeps on it.
func (h *harness) untilAwake(changes int) {
	h.t.Helper()
	h.eventually("no sleep on the clock", func() bool {
		seen, asleep := h.clock.state()
		return seen >= changes && asleep == 0
	})
}

// wantIdleStop lets the time pass until the instance has ended, and checks
// that idle unload stopped it at the given time with one stop.
func (h *harness) wantIdleStop(id string, at time.Time) {
	h.t.Helper()
	got := h.ended(id)
	if got.State != apitypes.InstanceStopped || got.Failure != nil || got.StopReason != apitypes.StopReasonIdle {
		h.t.Fatalf("the instance = state %s, failure %+v, stop reason %q; want stopped, no failure, the reason idle",
			got.State, got.Failure, got.StopReason)
	}
	if got.StoppedAt == nil || !got.StoppedAt.Equal(at) {
		h.t.Errorf("stopped at %v, want %v", got.StoppedAt, at)
	}
	if n := len(h.procs.stops()); n != 1 {
		h.t.Errorf("%d stops, want 1", n)
	}
}

func TestIdleUnloadStopsAReadyModelAfterTheIdleTime(t *testing.T) {
	h := newHarness(t)
	h.setPolicy(15)
	ready := h.readyDemo()
	h.wantIdleStop(ready.ID, ready.ReadyAt.Add(15*time.Minute))
	announced := false
	for _, e := range h.events.all(ready.ID) {
		if e.State == apitypes.InstanceStopping && e.StopReason == apitypes.StopReasonIdle {
			announced = true
		}
	}
	if !announced {
		t.Error("no event of the state stopping carries the reason idle")
	}
}

func TestIdleUnloadCountsFromTheLastUse(t *testing.T) {
	h := newHarness(t)
	h.setPolicy(15)
	ready := h.readyDemo()
	h.untilAsleep(0)
	h.elapse(10 * time.Minute)
	h.m.Touch(ready.ID)
	if used := h.get(ready.ID).LastUsedAt; used == nil || !used.Equal(ready.ReadyAt.Add(10*time.Minute)) {
		t.Fatalf("last used at %v, want 10 minutes after ready", used)
	}
	h.wantIdleStop(ready.ID, ready.ReadyAt.Add(25*time.Minute))
}

func TestIdleUnloadWaitsForARequestInFlight(t *testing.T) {
	var inFlight atomic.Int64
	h := newHarness(t, func(d *Deps) { d.InFlight = func(string) int { return int(inFlight.Load()) } })
	h.setPolicy(15)
	ready := h.readyDemo()
	h.untilAsleep(0)
	inFlight.Store(1)
	before, _ := h.clock.state()
	h.elapse(15 * time.Minute)
	// The watcher woke, saw the request, and sleeps the whole idle time again.
	h.untilAsleep(before + 2)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the instance is %s while a request is in flight, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Fatalf("%d stops while a request is in flight, want none", n)
	}
	inFlight.Store(0)
	h.m.Touch(ready.ID)
	h.wantIdleStop(ready.ID, ready.ReadyAt.Add(30*time.Minute))
}

func TestIdleUnloadOffLeavesTheModelLoaded(t *testing.T) {
	h := newHarness(t)
	if got := h.m.Policy(); got.IdleUnloadMinutes != 0 || got.Pinned == nil || len(got.Pinned) != 0 {
		t.Fatalf("the policy of a new fleet = %+v, want no idle time and an empty list", got)
	}
	h.setPolicy(15)
	ready := h.readyDemo()
	h.untilAsleep(0)
	before, _ := h.clock.state()
	h.setPolicy(0)
	// The change ends the sleep, and the watcher then waits on no clock.
	h.untilAwake(before + 1)
	h.elapse(48 * time.Hour)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

func TestAPinnedModelIsNeverUnloadedForIdleness(t *testing.T) {
	h := newHarness(t)
	h.setPolicy(15)
	ready := h.readyDemo()
	h.untilAsleep(0)
	before, _ := h.clock.state()
	h.setPolicy(15, demoModel)
	h.untilAwake(before + 1)
	h.elapse(24 * time.Hour)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Fatalf("the pinned instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Fatalf("%d stops of a pinned model, want none", n)
	}
	// Without the pin the model has been idle for a day, so it goes now.
	h.setPolicy(15)
	h.wantIdleStop(ready.ID, ready.ReadyAt.Add(24*time.Hour))
}

func TestAStopThatSomebodyAskedForHasNoStopReason(t *testing.T) {
	h := newHarness(t)
	h.setPolicy(15)
	ready := h.readyDemo()
	if _, err := h.m.RequestStop(ready.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	if got := h.ended(ready.ID); got.State != apitypes.InstanceStopped || got.StopReason != "" {
		t.Errorf("the instance = state %s, stop reason %q; want stopped with no reason", got.State, got.StopReason)
	}
}

func TestTouchSetsTheTimeOfTheLastUse(t *testing.T) {
	h := newHarness(t)
	ready := h.readyDemo()
	h.elapse(2 * time.Second)
	h.m.Touch(ready.ID)
	at := ready.ReadyAt.Add(2 * time.Second)
	if got := h.get(ready.ID).LastUsedAt; got == nil || !got.Equal(at) {
		t.Fatalf("last used at %v, want %v", got, at)
	}
	h.eventually("the event of the use", func() bool {
		events := h.events.all(ready.ID)
		last := events[len(events)-1]
		return last.LastUsedAt != nil && last.LastUsedAt.Equal(at)
	})
	// An instance that the fleet does not know, and one that has ended, are
	// left alone.
	h.m.Touch("i-nothing2")
	if _, err := h.m.RequestStop(ready.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.ended(ready.ID)
	h.elapse(time.Minute)
	h.m.Touch(ready.ID)
	if got := h.get(ready.ID).LastUsedAt; got == nil || !got.Equal(at) {
		t.Errorf("a use after the end set the time of the last use to %v, want %v", got, at)
	}
}

func TestSetPolicyRefusesAValueOutOfRange(t *testing.T) {
	h := newHarness(t)
	many := make([]string, apitypes.PinnedMax+1)
	for i := range many {
		many[i] = fmt.Sprintf("model-%d", i)
	}
	tests := []struct {
		name   string
		policy apitypes.FleetPolicy
		field  string
	}{
		{"a negative idle time", apitypes.FleetPolicy{IdleUnloadMinutes: -1}, "idle_unload_minutes"},
		{"an idle time over a day", apitypes.FleetPolicy{IdleUnloadMinutes: apitypes.IdleUnloadMinutesMax + 1}, "idle_unload_minutes"},
		{"an empty model ID", apitypes.FleetPolicy{Pinned: []string{""}}, "pinned"},
		{"a model ID that is too long", apitypes.FleetPolicy{Pinned: []string{strings.Repeat("m", apitypes.PinnedIDMaxBytes+1)}}, "pinned"},
		{"too many pinned models", apitypes.FleetPolicy{Pinned: many}, "pinned"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h.m.SetPolicy(tt.policy)
			coded := wantCode(t, err, apitypes.CodeInvalidRequest)
			if coded.Detail["field"] != tt.field {
				t.Errorf("detail = %v, want the field %s", coded.Detail, tt.field)
			}
		})
	}
	if got := h.m.Policy(); got.IdleUnloadMinutes != 0 || len(got.Pinned) != 0 {
		t.Errorf("a refused policy changed the policy to %+v", got)
	}
	if _, err := os.Stat(h.statePath()); err == nil {
		t.Error("a refused policy wrote the state file")
	}
}

func TestSetPolicySortsSavesAndAnnouncesThePolicy(t *testing.T) {
	h := newHarness(t)
	got := h.setPolicy(30, demoModel, otherModel, demoModel)
	want := apitypes.FleetPolicy{IdleUnloadMinutes: 30, Pinned: []string{otherModel, demoModel}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SetPolicy = %+v, want %+v", got, want)
	}
	if p := h.m.Policy(); !reflect.DeepEqual(p, want) {
		t.Errorf("Policy = %+v, want %+v", p, want)
	}
	if text := h.events.text(t); !strings.Contains(text, apitypes.TopicFleetPolicy+": apitypes.FleetPolicy") {
		t.Errorf("no event of the policy was published:\n%s", text)
	}
	// A daemon that starts again keeps the policy.
	again := h.restart()
	if p := again.m.Policy(); !reflect.DeepEqual(p, want) {
		t.Errorf("the policy after a restart = %+v, want %+v", p, want)
	}
}

func TestANewFleetDropsAPolicyItCannotUse(t *testing.T) {
	layout := newLayout(t)
	bad := apitypes.FleetPolicy{IdleUnloadMinutes: apitypes.IdleUnloadMinutesMax + 1, Pinned: []string{}}
	path := filepath.Join(layout.StateDir(), stateFileName)
	if err := store.WriteJSON(path, stateFile{Version: stateVersion, Instances: []savedInstance{}, Policy: &bad}, 0o600); err != nil {
		t.Fatalf("write the state file: %v", err)
	}
	h := newHarnessIn(t, layout)
	if got := h.m.Policy(); got.IdleUnloadMinutes != 0 || len(got.Pinned) != 0 {
		t.Errorf("the policy = %+v, want the empty policy", got)
	}
	if !strings.Contains(h.logs.String(), "does not take the policy") {
		t.Errorf("the log does not say why:\n%s", h.logs.String())
	}
}

func TestCloseWaitsForTheSaveOfAPolicy(t *testing.T) {
	h := newHarness(t)
	h.m.saveMu.Lock()
	release := sync.OnceFunc(h.m.saveMu.Unlock)
	defer release()
	set := make(chan error, 1)
	go func() {
		_, err := h.m.SetPolicy(apitypes.FleetPolicy{IdleUnloadMinutes: 30})
		set <- err
	}()
	h.eventually("the new policy", func() bool { return h.m.Policy().IdleUnloadMinutes == 30 })

	wantCloseWaits(h)
	release()
	h.close()
	if policy := h.savedState().Policy; policy == nil || policy.IdleUnloadMinutes != 30 {
		t.Errorf("the policy in the state file after Close = %+v, want 30 minutes", policy)
	}
	if err := <-set; err != nil {
		t.Errorf("SetPolicy: %v", err)
	}
}
