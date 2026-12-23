package engine

import "testing"

func TestRefusesRequest(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{"grammar: unexpected end of input", true},
		{"sampling top_p: expected a number", true},
		{"request exceeds the context window: prompt (13112 tokens)", true},
		{"prompt is too long: 9000 tokens > 4096 maximum", true},
		{"input length and `max_tokens` exceed context limit", true},
		{"prompt (7 tokens) is too long", true},
		{"mistral5 stream_step: an illegal memory access was encountered", false},
		{"", false},
		{"a refusal in the middle of a text: grammar: x", false},
	}
	for _, tt := range tests {
		if got := RefusesRequest(tt.text); got != tt.want {
			t.Errorf("RefusesRequest(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestRefusalStartsIsACopy(t *testing.T) {
	starts := RefusalStarts()
	if len(starts) == 0 {
		t.Fatal("no starts")
	}
	starts[0] = "changed"
	if RefusalStarts()[0] == "changed" {
		t.Error("RefusalStarts returns the list itself, not a copy")
	}
}
