package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// doFunc is a Doer made of a function.
type doFunc func(req *http.Request) (*http.Response, error)

func (f doFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

// answer is what the test engine gives the check for one effort. A fail
// answer ends the exchange with no answer.
type answer struct {
	status int
	body   string
	fail   bool
}

// The bodies that the check must send. The first has no effort: the check
// leaves the field out for the plain prompt.
const (
	wantPlainBody = `{"messages":[{"role":"user","content":"hi"}]}`
	wantOffBody   = `{"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"none"}`
	wantLowBody   = `{"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"low"}`
)

// templateEngine answers the check. It records each body that it gets, and
// it fails the test for any other route. An effort without an answer is a
// 404, as an engine that does not know the route gives.
func templateEngine(t *testing.T, sent *[]string, answers map[string]answer) Doer {
	t.Helper()
	return doFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.Path != "/apply-template" {
			t.Errorf("the check asked %s %s, want POST /apply-template only", req.Method, req.URL.Path)
		}
		data, _ := io.ReadAll(req.Body)
		*sent = append(*sent, string(data))
		var got struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Errorf("the body %q is not JSON", data)
		}
		a, ok := answers[got.ReasoningEffort]
		if !ok {
			a = answer{status: http.StatusNotFound, body: `{"error":"no route"}`}
		}
		if a.fail {
			return nil, errors.New("connection reset")
		}
		return &http.Response{
			StatusCode: a.status,
			Body:       io.NopCloser(strings.NewReader(a.body)),
		}, nil
	})
}

// promptAnswer returns the answer of a prompt.
func promptAnswer(text string) answer {
	return answer{status: http.StatusOK, body: `{"prompt":"` + text + `"}`}
}

func TestTakesThinkingOff(t *testing.T) {
	ep := Endpoint{BaseURL: "http://127.0.0.1:49152", Key: NewSecret(testKey)}
	tests := []struct {
		name    string
		answers map[string]answer
		want    bool
		// sent is the bodies that the check sends, in order, when it is set.
		sent []string
	}{
		{
			name:    "off differs from plain and low differs from off",
			answers: map[string]answer{"": promptAnswer("<think>"), "none": promptAnswer("<think></think>"), "low": promptAnswer("<think>")},
			want:    true,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "a template that ignores the field has no switch, and low is not asked",
			answers: map[string]answer{"": promptAnswer("same"), "none": promptAnswer("same"), "low": promptAnswer("other")},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody},
		},
		{
			name:    "none renders as low: the model has only a lower level",
			answers: map[string]answer{"": promptAnswer("think"), "none": promptAnswer("low"), "low": promptAnswer("low")},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "a template that only prints the effort word has no switch",
			answers: map[string]answer{"": promptAnswer("Reasoning: medium"), "none": promptAnswer("Reasoning: none"), "low": promptAnswer("Reasoning: low")},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name: "none changes a block as well as the word: a switch",
			answers: map[string]answer{"": promptAnswer("Reasoning: medium <think>"), "none": promptAnswer("Reasoning: none"),
				"low": promptAnswer("Reasoning: low <think>")},
			want: true,
			sent: []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name: "none removes a block as well as the word: a switch",
			answers: map[string]answer{"": promptAnswer("Reasoning: medium <think>"), "none": promptAnswer("Reasoning: none <think></think>"),
				"low": promptAnswer("Reasoning: low <think>")},
			want: true,
			sent: []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "letters of low in other words do not hide a word-only template",
			answers: map[string]answer{"": promptAnswer("follow the flow: medium"), "none": promptAnswer("follow the flow: none"), "low": promptAnswer("follow the flow: low")},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "letters of low in other words do not make a switch look like a word-only template",
			answers: map[string]answer{"": promptAnswer("follow the flow <think>"), "none": promptAnswer("follow the flow"), "low": promptAnswer("follow the flow <think>")},
			want:    true,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "a refused low is not the same as none",
			answers: map[string]answer{"": promptAnswer("think"), "none": promptAnswer("off"), "low": {status: http.StatusBadRequest, body: `{}`}},
			want:    true,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "a missing route on the plain prompt",
			answers: map[string]answer{"": {status: http.StatusNotFound, body: `{}`}},
			want:    false,
			sent:    []string{wantPlainBody},
		},
		{
			name:    "a server error on the plain prompt",
			answers: map[string]answer{"": {status: http.StatusInternalServerError, body: `{}`}},
			want:    false,
			sent:    []string{wantPlainBody},
		},
		{
			name:    "a server error on the prompt with none",
			answers: map[string]answer{"": promptAnswer("think"), "none": {status: http.StatusInternalServerError, body: `{}`}},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody},
		},
		{
			name:    "an answer that is not JSON",
			answers: map[string]answer{"": {status: http.StatusOK, body: `<html>`}},
			want:    false,
			sent:    []string{wantPlainBody},
		},
		{
			name:    "an answer with no prompt",
			answers: map[string]answer{"": {status: http.StatusOK, body: `{}`}},
			want:    false,
			sent:    []string{wantPlainBody},
		},
		{
			name:    "an empty prompt with none",
			answers: map[string]answer{"": promptAnswer("think"), "none": promptAnswer("")},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody},
		},
		{
			name:    "no answer to the low prompt",
			answers: map[string]answer{"": promptAnswer("think"), "none": promptAnswer("off"), "low": {fail: true}},
			want:    false,
			sent:    []string{wantPlainBody, wantOffBody, wantLowBody},
		},
		{
			name:    "no answer to the plain prompt",
			answers: map[string]answer{"": {fail: true}},
			want:    false,
			sent:    []string{wantPlainBody},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var sent []string
			if got := TakesThinkingOff(context.Background(), templateEngine(t, &sent, tc.answers), ep); got != tc.want {
				t.Errorf("TakesThinkingOff = %v, want %v", got, tc.want)
			}
			if strings.Join(sent, "\n") != strings.Join(tc.sent, "\n") {
				t.Errorf("the check sent\n%s\nwant\n%s", strings.Join(sent, "\n"), strings.Join(tc.sent, "\n"))
			}
		})
	}
}

func TestTakesThinkingOffNoListener(t *testing.T) {
	if TakesThinkingOff(context.Background(), refusing(), nobodyListens()) {
		t.Error("an engine that does not listen has a switch")
	}
}

// The check sends no request to an address that is not loopback, and it
// sends none with a masked key.
func TestTakesThinkingOffRefusesWhatPostRefuses(t *testing.T) {
	for _, ep := range []Endpoint{
		{BaseURL: "http://192.0.2.7:49152", Key: NewSecret(testKey)},
		{BaseURL: "http://127.0.0.1:49152", Key: NewSecret(Mask)},
	} {
		if TakesThinkingOff(context.Background(), noCalls{t}, ep) {
			t.Errorf("the check says yes for %q", ep.BaseURL)
		}
	}
}

// A canceled context ends the check at once. The engine blocks the first
// request until the test releases it, and cancels the context while the
// request waits, so the check must send no second request.
func TestTakesThinkingOffStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		cancel()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	ep := Endpoint{BaseURL: srv.URL, Key: NewSecret(testKey)}
	if TakesThinkingOff(ctx, srv.Client(), ep) {
		t.Error("a canceled check gives a switch")
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the engine got %d requests, want 1", n)
	}
}
