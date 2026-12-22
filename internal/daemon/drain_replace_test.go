package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestDrainCancelsAQueuedLoadFirst: the drain of a stop cancels the queued
// load before it reads the gateway. Otherwise the end of the last reply could
// start the load while the daemon stops.
func TestDrainCancelsAQueuedLoadFirst(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{0}}
	s.setGateway(g)
	s.setLoadCanceler(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.calls = append(g.calls, "cancel")
	})
	s.RequestStop(2*time.Minute, false)
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())

	// The stop request reads the gateway first (begin, total). The drain then
	// cancels the queued load before it reads the gateway again.
	g.mu.Lock()
	defer g.mu.Unlock()
	want := []string{"begin", "total", "cancel", "begin", "total", "cut"}
	if fmt.Sprint(g.calls) != fmt.Sprint(want) {
		t.Fatalf("the calls are %v, want %v: the cancel of the queued load comes first in the drain", g.calls, want)
	}
}

// TestDrainWithNoLoadCancelerStillDrains: before the fleet is built there is
// no queued load to cancel, and the drain goes on as before.
func TestDrainWithNoLoadCancelerStillDrains(t *testing.T) {
	clk := newFakeClock()
	s := newStopper()
	g := &fakeDrainer{counts: []int{0}}
	s.setGateway(g)
	s.RequestStop(2*time.Minute, false)
	w := &wiring{layout: drainHome(t), daemon: s, clock: clk, log: slog.New(slog.DiscardHandler)}
	w.drain(context.Background())
	if g.begun < 1 || g.cuts != 1 {
		t.Errorf("begun = %d, cuts = %d, want the drain to run", g.begun, g.cuts)
	}
}

// TestDemoStopDuringAReplaceCancelsIt: a stop of the daemon during the wait of
// a replacement cancels the queued load first. The loaded model is not
// unloaded for it. The stop waits for the reply in flight, as any stop does,
// and a second stop cuts it.
func TestDemoStopDuringAReplaceCancelsIt(t *testing.T) {
	r, a, in := demoServingPorts(t, 2, 4)
	_, _ = openGatewayStream(t, r, in.ServedName, 200)

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) < 2 {
		t.Fatalf("the demo has %d models, want two", len(models.Models))
	}
	var queued apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances",
		fmt.Sprintf(`{"model":%q,"replace":%q}`, models.Models[1].ID, in.ID), http.StatusAccepted, &queued)
	if queued.State != apitypes.InstanceQueued {
		t.Fatalf("the answer is %s, want queued", queued.State)
	}

	var first apitypes.DaemonStopAnswer
	a.json(http.MethodPost, "/api/v1/daemon/stop", `{"wait_seconds":600}`, http.StatusAccepted, &first)
	if first != (apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 600}) {
		t.Fatalf("first stop = %+v, want 1 in flight and a wait of 600", first)
	}

	deadline := time.Now().Add(30 * time.Second)
	for fleetInstance(a, queued.ID).State != apitypes.InstanceStopped {
		if time.Now().After(deadline) {
			t.Fatalf("the queued load was not canceled by the stop: %+v", fleetInstance(a, queued.ID))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := fleetInstance(a, queued.ID); got.Failure != nil {
		t.Errorf("the canceled load has a failure %+v, want none", got.Failure)
	}
	if old := fleetInstance(a, in.ID); old.State != apitypes.InstanceReady || old.StopReason != "" {
		t.Errorf("the loaded model is %s (stop reason %q) after the cancel, want ready and no reason: nothing was unloaded for the load", old.State, old.StopReason)
	}

	var second apitypes.DaemonStopAnswer
	a.json(http.MethodPost, "/api/v1/daemon/stop", "", http.StatusAccepted, &second)
	if second.WaitSeconds != 0 {
		t.Errorf("second stop = %+v, want no wait", second)
	}
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
}
