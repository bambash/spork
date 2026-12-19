package fake

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCountTokens(t *testing.T) {
	for text, want := range map[string]int{
		"":                        0,
		"   ":                     0,
		"one":                     1,
		"two words":               2,
		"  blanks \t and\nlines ": 3,
	} {
		if got := CountTokens(text); got != want {
			t.Errorf("CountTokens(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestReplyDependsOnThePromptOnly(t *testing.T) {
	const prompt = "How long do I rest a roast?"
	first, second := NewReply(prompt, 0), NewReply(prompt, 0)
	if first.Text() != second.Text() {
		t.Errorf("the same prompt gave two replies:\n%s\n%s", first.Text(), second.Text())
	}
	if !strings.HasPrefix(first.Text(), opening) {
		t.Errorf("the reply does not say that it is pretend text: %q", first.Text())
	}
	if first.Truncated {
		t.Error("a reply with no limit is marked as cut")
	}

	// Different prompts give different replies often enough to tell two
	// requests apart in a demo.
	seen := make(map[string]bool)
	for i := range 40 {
		seen[NewReply(fmt.Sprintf("question number %d", i), 0).Text()] = true
	}
	if len(seen) < 20 {
		t.Errorf("40 prompts gave only %d different replies", len(seen))
	}
}

func TestReplyTokensJoinToTheText(t *testing.T) {
	for i := range 60 {
		prompt := fmt.Sprintf("prompt %d", i)
		reply := NewReply(prompt, 0)
		text := reply.Text()
		if got := CountTokens(text); got != len(reply.Tokens) {
			t.Fatalf("%q: the text has %d words and the reply has %d tokens", prompt, got, len(reply.Tokens))
		}
		if text != strings.Join(strings.Fields(text), " ") {
			t.Fatalf("%q: the text does not have one blank between its words: %q", prompt, text)
		}
		if len(reply.Tokens) < 20 || len(reply.Tokens) > 200 {
			t.Fatalf("%q: the reply has %d tokens, want a short paragraph", prompt, len(reply.Tokens))
		}
		// A sentence that comes twice reads like a defect in a demo.
		body := strings.TrimPrefix(text, opening)
		parts := strings.SplitAfter(body, ".")
		counts := make(map[string]int)
		for _, part := range parts {
			if part = strings.TrimSpace(part); part != "" {
				counts[part]++
			}
		}
		for sentence, n := range counts {
			if n > 1 {
				t.Fatalf("%q: the reply holds the sentence %q %d times", prompt, sentence, n)
			}
		}
	}
}

func TestReplyNeverRepeatsThePrompt(t *testing.T) {
	const prompt = "zzyzx-quux-word another-unusual-word"
	text := NewReply(prompt, 0).Text()
	for word := range strings.FieldsSeq(prompt) {
		if strings.Contains(text, word) {
			t.Errorf("the reply holds the word %q of the prompt", word)
		}
	}
}

func TestReplyLimit(t *testing.T) {
	const prompt = "a prompt"
	whole := NewReply(prompt, 0)
	cut := NewReply(prompt, 7)
	if len(cut.Tokens) != 7 || !cut.Truncated {
		t.Errorf("a limit of 7 gave %d tokens, cut = %v", len(cut.Tokens), cut.Truncated)
	}
	if !strings.HasPrefix(whole.Text(), cut.Text()) {
		t.Errorf("the cut reply %q is not the start of the whole reply", cut.Text())
	}
	exact := NewReply(prompt, len(whole.Tokens))
	if exact.Truncated || exact.Text() != whole.Text() {
		t.Error("a limit of exactly the length of the reply cut the reply")
	}
}

func TestSentencesAreDistinct(t *testing.T) {
	seen := make(map[string]bool)
	for _, s := range sentences() {
		if seen[s] {
			t.Errorf("the sentence %q is in the list twice", s)
		}
		seen[s] = true
		if !strings.HasSuffix(s, ".") {
			t.Errorf("the sentence %q does not end with a full stop", s)
		}
	}
}

func TestPromptContent(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		wantTokens int
		wantImages int
		wantText   string
		wantErr    bool
	}{
		{name: "a text", content: `"three little words"`, wantTokens: 3, wantText: "three little words"},
		{name: "an empty text", content: `""`},
		{name: "null", content: `null`},
		{name: "nothing", content: ``},
		{
			name:       "text parts",
			content:    `[{"type":"text","text":"one two"},{"type":"text","text":"three"}]`,
			wantTokens: 3, wantText: "one two three",
		},
		{
			name:       "an image in the OpenAI form",
			content:    `[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]`,
			wantTokens: 1 + imageTokens, wantImages: 1, wantText: "look",
		},
		{
			name:       "an image in the Anthropic form",
			content:    `[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},{"type":"text","text":"look here"}]`,
			wantTokens: 2 + imageTokens, wantImages: 1, wantText: "look here",
		},
		{
			name:       "a part of another type counts by its words",
			content:    `[{"type":"tool_result","tool_use_id":"t1","content":"done"}]`,
			wantTokens: 1,
		},
		{name: "a number", content: `7`, wantErr: true},
		{name: "an object", content: `{"text":"no"}`, wantErr: true},
		{name: "a list of numbers", content: `[1,2]`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var p prompt
			text, err := p.addContent(json.RawMessage(tc.content))
			if tc.wantErr {
				if err == nil {
					t.Fatal("the content was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(p.tokens) != tc.wantTokens || p.images != tc.wantImages || text != tc.wantText {
				t.Errorf("tokens = %d, images = %d, text = %q; want %d, %d, %q",
					len(p.tokens), p.images, text, tc.wantTokens, tc.wantImages, tc.wantText)
			}
		})
	}
}
