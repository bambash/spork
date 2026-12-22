package gateway_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// progressStream is a streamed chat request with a prompt that the engine
// reads in several reports. withField asks for the reports.
func progressStream(withField bool) string {
	m := map[string]any{
		"model":    model,
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": strings.Repeat("word ", 1500)}},
	}
	if withField {
		m["return_progress"] = true
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// streamEvent is the part of a chunk that the test reads.
type streamEvent struct {
	Choices []struct {
		Delta struct {
			Content *string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	PromptProgress *struct {
		Total     int `json:"total"`
		Processed int `json:"processed"`
	} `json:"prompt_progress"`
}

// parseStream reads each event of a body. Every event must be whole JSON, so
// a report that was cut in two fails here.
func parseStream(t *testing.T, body string) []streamEvent {
	t.Helper()
	var out []streamEvent
	for _, block := range strings.Split(strings.TrimSpace(body), "\n\n") {
		data, ok := strings.CutPrefix(block, "data: ")
		if !ok {
			t.Fatalf("an event without data: %q", block)
		}
		if data == "[DONE]" {
			continue
		}
		var ev streamEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("an event is not whole JSON: %v: %q", err, data)
		}
		out = append(out, ev)
	}
	return out
}

// runProgress sends one streamed request through the gateway. The engine
// reports its prompt, and the gateway records the request.
func runProgress(t *testing.T, withField bool) (gateway.Finished, string) {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key, func(c *fake.Config) {
		c.PromptProgress = true
	})
	e.Clock.Free()
	targets := &staticTargets{list: []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}}
	gw, obs := observedGateway(t, targets)
	rec := serveInternal(gw, http.MethodPost, "/v1/chat/completions", progressStream(withField))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	records := obs.all()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	return records[0], rec.Body.String()
}

// TestProgressReportsDoNotMoveTheFirstToken runs a request through the
// gateway handler with and without the reports. The reports reach the
// client whole and in order, and the first-token time is the one of the
// first text, the same as without them.
func TestProgressReportsDoNotMoveTheFirstToken(t *testing.T) {
	withReports, body := runProgress(t, true)
	without, plain := runProgress(t, false)

	events := parseStream(t, body)
	var reports []int
	firstText := -1
	for i, ev := range events {
		if ev.PromptProgress != nil {
			if firstText >= 0 {
				t.Errorf("event %d reports the prompt after the first text", i)
			}
			reports = append(reports, ev.PromptProgress.Processed)
			continue
		}
		if firstText < 0 && len(ev.Choices) == 1 && ev.Choices[0].Delta.Content != nil && *ev.Choices[0].Delta.Content != "" {
			firstText = i
		}
	}
	if len(reports) < 3 || firstText < 0 {
		t.Fatalf("reports = %v, first text at %d: want at least 3 reports before the text", reports, firstText)
	}
	for i := 1; i < len(reports); i++ {
		if reports[i] < reports[i-1] {
			t.Errorf("reports count down: %v", reports)
		}
	}
	for _, ev := range parseStream(t, plain) {
		if ev.PromptProgress != nil {
			t.Fatalf("a request without the field got a report")
		}
	}
	if withReports.FirstByte <= 0 || withReports.FirstByte != without.FirstByte {
		t.Errorf("first byte with reports = %v, without = %v; want the same and above zero", withReports.FirstByte, without.FirstByte)
	}
}
