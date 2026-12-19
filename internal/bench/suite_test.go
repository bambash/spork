package bench

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPlanCasesFitsTheContext(t *testing.T) {
	tests := []struct {
		contextLength int
		want          int
	}{
		{contextLength: 8192, want: 5},
		{contextLength: 2048, want: 4},
		{contextLength: 1024, want: 3},
		{contextLength: 0, want: 5},
	}
	for _, tt := range tests {
		if got := len(planCases(tt.contextLength)); got != tt.want {
			t.Errorf("planCases(%d) has %d cases, want %d", tt.contextLength, got, tt.want)
		}
	}
}

func TestRequestBodyIsFixed(t *testing.T) {
	var prompt500 benchCase
	for _, c := range suiteCases() {
		if c.id == "prompt-500" {
			prompt500 = c
		}
	}
	if prompt500.id == "" {
		t.Fatal("the suite has no prompt-500 case")
	}
	body, err := requestBody("demo-chat", "b-x-3", prompt500)
	if err != nil {
		t.Fatalf("requestBody: %v", err)
	}
	var got chatRequest
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	if got.Model != "demo-chat" || got.Temperature != 0 || !got.Stream || !got.StreamOptions.IncludeUsage {
		t.Errorf("settings = model %q, temperature %v, stream %v, include_usage %v; want the fixed settings",
			got.Model, got.Temperature, got.Stream, got.StreamOptions.IncludeUsage)
	}
	if got.MaxTokens != 16 {
		t.Errorf("max_tokens = %d, want 16", got.MaxTokens)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(got.Messages))
	}
	if !strings.HasPrefix(got.Messages[0].Content, "Request b-x-3. ") {
		t.Errorf("system message %q does not open with the tag", got.Messages[0].Content)
	}
	head, tail, found := strings.Cut(got.Messages[1].Content, "\n\n")
	if !found {
		t.Fatal("the user message has no blank line before the question")
	}
	if n := len(strings.Fields(head)); n != 500 {
		t.Errorf("the filler has %d words, want 500", n)
	}
	if tail != summaryText {
		t.Errorf("the question = %q, want %q", tail, summaryText)
	}
}
