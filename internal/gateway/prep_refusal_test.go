package gateway_test

import (
	"context"
	"io"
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
			if ra := resp.Header.Get("Retry-After"); ra != "60" {
				t.Errorf("Retry-After = %q, want 60", ra)
			}
			if !strings.Contains(body, `"model_load_failed"`) {
				t.Errorf("the answer has no model_load_failed code: %s", body)
			}
			if !strings.Contains(body, `"failure_class":"prep_running"`) || !strings.Contains(body, `"failure_code":"prep_job_running"`) {
				t.Errorf("the answer lacks the class and code of the refusal: %s", body)
			}
			const want = "A model conversion is running, and Spork loads no model while it runs. Send the request again after the conversion ends. The Spork workbench shows the conversion."
			message, _, _ := openAIError(t, body)
			if message != want {
				t.Errorf("message = %q, want %q", message, want)
			}
			if strings.Contains(message, "log") {
				t.Errorf("the message names a log: %q", message)
			}
			if swaps, _ := f.counts(); swaps != 0 {
				t.Errorf("%d swaps, want none: a refused load must not swap", swaps)
			}
		})
	}
}

// TestASwapRefusedForAConversionNamesTheConversion: a swap that the fleet
// refuses for a conversion answers with the conversion text in every API and
// in both the plain and the stream form. The model that runs keeps serving,
// because the refusal comes before the old model stops.
func TestASwapRefusedForAConversionNamesTheConversion(t *testing.T) {
	const want = "A model conversion is running, and Spork loads no model while it runs. Send the request again after the conversion ends. The Spork workbench shows the conversion."
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.swapErr = prepRefusal() })
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After = %q, want 60", ra)
	}
	message, _, code := openAIError(t, body)
	if code != "model_load_failed" || message != want {
		t.Errorf("code %q, message %q; want model_load_failed and the conversion text", code, message)
	}
	if !strings.Contains(body, `"failure_class":"prep_running"`) {
		t.Errorf("the answer lacks the failure class: %s", body)
	}

	stream := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	streamBody, err := io.ReadAll(stream.Body)
	stream.Body.Close()
	if err != nil || stream.StatusCode != http.StatusOK {
		t.Fatalf("stream: status %d, error %v; want 200", stream.StatusCode, err)
	}
	if !strings.Contains(string(streamBody), `data: {"error":`) || !strings.Contains(string(streamBody), want) ||
		!strings.Contains(string(streamBody), `"failure_class":"prep_running"`) {
		t.Errorf("the OpenAI stream lacks the error event with the conversion text: %s", streamBody)
	}

	anth := r.open(context.Background(), http.MethodPost, "/v1/messages", messagesBody("beta-3b", true, 4))
	anthBody, err := io.ReadAll(anth.Body)
	anth.Body.Close()
	if err != nil {
		t.Fatalf("read the Anthropic stream: %v", err)
	}
	if !strings.Contains(string(anthBody), "event: error") || !strings.Contains(string(anthBody), want) {
		t.Errorf("the Anthropic stream lacks the error event with the conversion text: %s", anthBody)
	}

	if _, stopped := f.counts(); len(stopped) != 0 {
		t.Errorf("stopped %v, want nothing stopped", stopped)
	}
	alpha, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4))
	if alpha.StatusCode != http.StatusOK {
		t.Errorf("alpha-7b status %d, want 200: nothing was stopped; body %s", alpha.StatusCode, body)
	}
}
