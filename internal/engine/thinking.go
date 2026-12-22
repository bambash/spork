package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// EffortNone is the value of "reasoning_effort" that turns thinking off.
const EffortNone = "none"

// effortLow is a lower effort. Some models read "none" as this level, so the
// check compares against it.
const effortLow = "low"

// The limits of the check. The check runs after each load, so it stays short.
const (
	// pathTemplate is the route that renders a chat request as a prompt. It
	// generates nothing.
	pathTemplate = "/apply-template"
	// thinkingTimeout limits the whole check, from the first request to the
	// last.
	thinkingTimeout = 3 * time.Second
	// maxTemplateBytes limits the answer of the route.
	maxTemplateBytes = 1 << 20
)

// templateRequest is the body that the check sends. It holds one short
// message, and the effort only when the check sets one.
type templateRequest struct {
	Messages        []templateMessage `json:"messages"`
	ReasoningEffort string            `json:"reasoning_effort,omitempty"`
}

type templateMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// templateReply is the answer of the route.
type templateReply struct {
	Prompt string `json:"prompt"`
}

// TakesThinkingOff reports whether a request with EffortNone turns off the
// thinking of the loaded model. It asks the engine to render one short prompt
// with and without the field, and generates nothing. The model takes the
// field when the two prompts differ. The check also asks for the effort
// "low": when "none" renders the same as "low", the model has no switch, only
// a lower level.
//
// A template that only prints the effort as a word, with no rule for "none",
// does not obey the switch: its three prompts differ in that word alone. The
// check answers false for it. When the "none" prompt equals the "low" prompt
// with one word "low" changed to "none", the model has no switch. The change
// must be at one place only: a block that "none" removes or changes is a
// switch.
//
// Every failure is false: the route is missing, the engine does not answer,
// or the answer is not a prompt. A refused "low" is true, because the check
// then has no proof that the two levels are the same. The check never changes
// the state of the engine.
func TakesThinkingOff(ctx context.Context, d Doer, ep Endpoint) bool {
	ctx, cancel := context.WithTimeout(ctx, thinkingTimeout)
	defer cancel()

	plain, status, err := renderTemplate(ctx, d, ep, "")
	if err != nil || status != http.StatusOK {
		return false
	}
	off, status, err := renderTemplate(ctx, d, ep, EffortNone)
	if err != nil || status != http.StatusOK || off == plain {
		return false
	}
	low, status, err := renderTemplate(ctx, d, ep, effortLow)
	if err != nil {
		return false
	}
	if status != http.StatusOK {
		return true
	}
	if low == off || printsOnlyTheWord(low, off) {
		return false
	}
	return true
}

// maxWordOccurrences bounds the search for the word of the effort in a
// prompt. A prompt of the check is short, so the search stops early.
const maxWordOccurrences = 64

// printsOnlyTheWord reports whether off is low with one occurrence of the
// word "low" changed to "none". It tries each occurrence, so a "low" inside
// another word cannot hide the one that is the effort.
func printsOnlyTheWord(low, off string) bool {
	found := 0
	for start := 0; found < maxWordOccurrences; {
		at := strings.Index(low[start:], effortLow)
		if at < 0 {
			return false
		}
		at += start
		found++
		if low[:at]+EffortNone+low[at+len(effortLow):] == off {
			return true
		}
		start = at + len(effortLow)
	}
	return false
}

// renderTemplate asks the engine for the prompt of the check with an effort.
// It returns the status code of the answer. The prompt is empty when the
// status is not 200. The error is set when the engine does not answer, or
// when a 200 answer holds no prompt.
func renderTemplate(ctx context.Context, d Doer, ep Endpoint, effort string) (prompt string, status int, err error) {
	send, err := json.Marshal(templateRequest{
		Messages:        []templateMessage{{Role: "user", Content: "hi"}},
		ReasoningEffort: effort,
	})
	if err != nil {
		return "", 0, err
	}
	status, body, err := Post(ctx, d, ep, pathTemplate, send, maxTemplateBytes)
	if err != nil {
		return "", 0, err
	}
	if status != http.StatusOK {
		return "", status, nil
	}
	var reply templateReply
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", status, errors.New("the prompt of the engine is not JSON")
	}
	if reply.Prompt == "" {
		return "", status, errors.New("the engine renders no prompt")
	}
	return reply.Prompt, status, nil
}
