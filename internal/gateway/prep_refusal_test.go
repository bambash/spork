package gateway_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// prepRefusal is the failure that the fleet gives a load on demand while a
// prep job runs: unmarked, of class prep_running, with the code of the job.
func prepRefusal() *gateway.LoadFailure {
	return &gateway.LoadFailure{
		Class:  "prep_running",
		Code:   "prep_job_running",
		Reason: "A model conversion is running. Start the model when it has finished, or cancel the conversion.",
	}
}

// TestLoadRefusedWhileAPrepJobRuns: a request for a model that is not loaded
// gets 503 model_load_failed with the class and the code of the refusal, the
// Retry-After header, and no swap. A stream gets the same answer: the refusal
// comes before the stream starts.
func TestLoadRefusedWhileAPrepJobRuns(t *testing.T) {
	cases := []struct {
		name   string
		stream bool
	}{
		{"without a stream", false},
		{"with a stream", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			f.change(func(f *fakeFleet) { f.checkErr = prepRefusal() })
			r, _ := demandRig(t, f)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", c.stream, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", resp.StatusCode)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "10" {
				t.Errorf("Retry-After = %q, want 10", ra)
			}
			if !strings.Contains(body, `"model_load_failed"`) {
				t.Errorf("the answer has no model_load_failed code: %s", body)
			}
			if !strings.Contains(body, `"failure_class":"prep_running"`) || !strings.Contains(body, `"failure_code":"prep_job_running"`) {
				t.Errorf("the answer lacks the class and code of the refusal: %s", body)
			}
			if swaps, _ := f.counts(); swaps != 0 {
				t.Errorf("%d swaps, want none: a refused load must not swap", swaps)
			}
		})
	}
}
