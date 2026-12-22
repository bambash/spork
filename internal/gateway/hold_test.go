package gateway_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// postStatus sends a chat request for the model and returns its status, the
// headers and the body. It fails the test when the request cannot be sent.
func postStatus(t *testing.T, r *rig, model string, stream bool) (int, http.Header, string) {
	t.Helper()
	status, header, body, err := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody(model, stream, 4))
	if err != nil {
		t.Fatalf("post for %s: %v", model, err)
	}
	return status, header, body
}

func TestAHeldInstanceTakesNoNewRequest(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	release := d.Hold("inst-alpha")
	status, header, body := postStatus(t, r, "alpha-7b", false)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "model_busy") {
		t.Fatalf("held request: status %d, body %s; want 503 model_busy", status, body)
	}
	if header.Get("Retry-After") == "" {
		t.Errorf("held request has no Retry-After")
	}
	if n := d.InFlight("inst-alpha"); n != 0 {
		t.Errorf("in flight for the held instance = %d, want 0: the refused request is not counted", n)
	}

	release()
	if status, _, _ := postStatus(t, r, "alpha-7b", false); status != http.StatusOK {
		t.Fatalf("request after the release: status %d, want 200", status)
	}
}

func TestARequestForTheOldModelStartsNoLoadWhileItIsHeld(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	release := d.Hold("inst-alpha")
	defer release()
	// A request for another model on demand would swap the loaded model. The
	// hold makes the swap refuse before it asks the fleet.
	status, _, body := postStatus(t, r, "beta-3b", false)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "model_busy") {
		t.Fatalf("request for another model: status %d, body %s; want 503 model_busy", status, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Fatalf("%d swaps, stopped %v while the hold runs; want none", swaps, stopped)
	}
}

func TestARequestForTheQueuedModelWaitsForIt(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	// The queued load of beta has the place. A request for beta waits for it,
	// as it waits for any load that runs.
	f.startLoad(modelBeta.ID, "inst-beta")
	r, d := demandRig(t, f)
	release := d.Hold("inst-alpha")
	defer release()

	done := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
		done <- status
	}()
	// The request waits for the load, and then the load answers it. No swap
	// starts for it, because the load has the place.
	if status := <-done; status != http.StatusOK {
		t.Fatalf("request for the queued model: status %d, want 200 after the load", status)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Fatalf("%d swaps while the load of beta has the place, want none", swaps)
	}
}

func TestHoldIsCounted(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	first := d.Hold("inst-alpha")
	second := d.Hold("inst-alpha")
	first()
	first()
	if status, _, _ := postStatus(t, r, "alpha-7b", false); status != http.StatusServiceUnavailable {
		t.Fatalf("with one hold left: status %d, want 503", status)
	}
	second()
	if status, _, _ := postStatus(t, r, "alpha-7b", false); status != http.StatusOK {
		t.Fatalf("with no hold left: status %d, want 200", status)
	}
}

func TestABusyFleetAnswersModelBusy(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.swapErr = gateway.ErrFleetBusy })
	r, _ := demandRig(t, f)

	status, _, body := postStatus(t, r, "beta-3b", false)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "model_busy") {
		t.Fatalf("busy fleet: status %d, body %s; want 503 model_busy", status, body)
	}
}
