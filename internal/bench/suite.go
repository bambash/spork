package bench

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Suite names the version of the cases and of their fixed texts. Change it
// whenever a text, a case or a limit changes, so that results of two suites
// are not compared as equals.
const Suite = "spork-bench-1"

// Temperature is the temperature of every request. Zero makes the reply as
// fixed as the engine allows.
const Temperature = 0.0

// DefaultRuns is the number of measured requests of each case.
const DefaultRuns = 3

// generationTokens is max_tokens of a generation case: enough tokens that
// the decode time is long against the time of one token.
const generationTokens = 256

// promptReplyTokens is max_tokens of a prompt case. The case measures the
// prompt; the reply only has to begin.
const promptReplyTokens = 16

// promptMargin is the room in tokens for the system message, the chat
// template and the question of a prompt case.
const promptMargin = 64

// systemText is the system message of every request, after the tag of the
// request.
const systemText = "You are a helpful assistant. Answer clearly."

// The user messages of the cases.
const (
	conversationText = "What is a good way to start cooking at home? Answer in a few sentences."
	structuredText   = "Return a JSON array of three invented kitchen tools. Give each tool the fields name, material and price. Return the JSON only."
	proseText        = "Write a short story in three paragraphs about a lighthouse keeper who learns to bake bread."
	summaryText      = "Summarise the text above in one sentence."
)

// fillerText is the paragraph that a prompt case repeats to its length.
const fillerText = "The bakery opens before sunrise. The baker weighs flour, water, salt and yeast, " +
	"mixes the dough, and leaves it to rise in a warm corner. While it rises, the ovens heat up " +
	"and the first customers wait outside in the cold. Each loaf is shaped by hand, scored with a " +
	"blade, and baked until the crust is dark and crisp. By noon the shelves are empty, and the " +
	"baker cleans the tables and plans the bread of the next day."

// chatPath is the route of the requests inside the gateway.
const chatPath = "/v1/chat/completions"

// benchCase is one case of the suite.
type benchCase struct {
	id   string
	kind apitypes.BenchCaseKind
	// user is the user message. A prompt case puts promptWords words of
	// filler text before it.
	user        string
	promptWords int
	maxTokens   int
}

// suiteCases returns the cases of the suite, in order. The first case is
// also the warm-up.
func suiteCases() []benchCase {
	return []benchCase{
		{id: "conversation", kind: apitypes.BenchKindGeneration, user: conversationText, maxTokens: generationTokens},
		{id: "structured", kind: apitypes.BenchKindGeneration, user: structuredText, maxTokens: generationTokens},
		{id: "prose", kind: apitypes.BenchKindGeneration, user: proseText, maxTokens: generationTokens},
		{id: "prompt-500", kind: apitypes.BenchKindPrompt, user: summaryText, promptWords: 500, maxTokens: promptReplyTokens},
		{id: "prompt-2000", kind: apitypes.BenchKindPrompt, user: summaryText, promptWords: 2000, maxTokens: promptReplyTokens},
	}
}

// planCases returns the cases that fit the context length. A prompt case
// counts two tokens for each word, which leaves room for any common
// tokenizer of English. A context length of 0 is not known, and every case
// is kept.
func planCases(contextLength int) []benchCase {
	var out []benchCase
	for _, c := range suiteCases() {
		if c.kind == apitypes.BenchKindPrompt && contextLength > 0 &&
			c.promptWords*2+c.maxTokens+promptMargin > contextLength {
			continue
		}
		out = append(out, c)
	}
	return out
}

// filler returns the filler text repeated to exactly n words.
func filler(n int) string {
	words := strings.Fields(fillerText)
	out := make([]string, 0, n)
	for len(out) < n {
		for _, w := range words {
			if len(out) == n {
				break
			}
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatRequest struct {
	Model         string        `json:"model"`
	Messages      []chatMessage `json:"messages"`
	MaxTokens     int           `json:"max_tokens"`
	Temperature   float64       `json:"temperature"`
	Stream        bool          `json:"stream"`
	StreamOptions streamOptions `json:"stream_options"`
}

// requestBody returns the body of one request of a case. The tag is new
// for every request and opens the system message, so the prefix cache of
// an engine cannot reuse an earlier prompt.
func requestBody(servedName, tag string, c benchCase) ([]byte, error) {
	user := c.user
	if c.promptWords > 0 {
		user = filler(c.promptWords) + "\n\n" + c.user
	}
	body, err := json.Marshal(chatRequest{
		Model: servedName,
		Messages: []chatMessage{
			{Role: "system", Content: "Request " + tag + ". " + systemText},
			{Role: "user", Content: user},
		},
		MaxTokens:     c.maxTokens,
		Temperature:   Temperature,
		Stream:        true,
		StreamOptions: streamOptions{IncludeUsage: true},
	})
	if err != nil {
		return nil, fmt.Errorf("encode a bench request: %w", err)
	}
	return body, nil
}
