package gateway_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/store"
)

// A load on demand that the fleet refuses because a file cannot be read
// answers 503 with the code state_unreadable and a Retry-After, as the other
// retry answers of a load do. No model is swapped, so the model that runs
// keeps serving.
func TestALoadRefusedByAnUnreadFileAnswersWithTheCodeAndNoSwap(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) {
		f.checkErr = &store.NotReadError{File: `state\model-settings.json`, Err: errors.New("held by another program")}
	})
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", resp.StatusCode, body)
	}
	if ra := resp.Header.Get("Retry-After"); ra == "" {
		t.Error("no Retry-After, want the retry answer of a load")
	}
	if _, _, code := openAIError(t, body); code != "state_unreadable" {
		t.Errorf("code = %q, want state_unreadable", code)
	}
	// A stream has its status already, so its error is the last event.
	_, streamBody := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	if !strings.Contains(streamBody, "state_unreadable") {
		t.Errorf("the stream does not end with state_unreadable: %s", streamBody)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("swaps = %d, stopped = %v; want no swap and no stop", swaps, stopped)
	}
}
