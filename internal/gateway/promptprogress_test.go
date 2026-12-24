package gateway_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
)

// progressStream is a streamed chat request with a prompt that the engine
// reads in several reports. withField asks for the reports.
func progressStream(withField bool) string {
	m := map[string]any{
		"model":          model,
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
		"messages":       []map[string]string{{"role": "user", "content": strings.Repeat("word ", 1500)}},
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
// reports its prompt, and the clock of the engine is the clock of the
// gateway, so the first-token time is the time the engine made the first text.
func runProgress(t *testing.T, withField bool) (gateway.Finished, string) {
	t.Helper()
	clock := newLockstepClock()
	eng := newLockstepEngine(t, clock)
	return runLockstep(t, clock, eng, "/v1/chat/completions", progressStream(withField))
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
	if withReports.FirstByte != without.FirstByte {
		t.Errorf("first token with reports = %v, without = %v; want the same", withReports.FirstByte, without.FirstByte)
	}
	// Two wrong values can be equal, so each run is also checked against the
	// time of its prompt: 100 prompt tokens a second.
	for name, rec := range map[string]gateway.Finished{"with reports": withReports, "without": without} {
		want := time.Duration(float64(rec.Tokens.Prompt) / 100 * float64(time.Second))
		if d := absDuration(rec.FirstByte - want); d > time.Millisecond {
			t.Errorf("%s: first token = %v, want the prompt time %v", name, rec.FirstByte, want)
		}
	}
}
