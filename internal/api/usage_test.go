package api

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeUsage records the calls of the usage routes and answers with what it
// holds.
type fakeUsage struct {
	mu       sync.Mutex
	requests []apitypes.UsageRequest
	history  apitypes.UsageHistoryResponse
	err      error
	from, to time.Time
	calls    int
	clears   int
}

func (f *fakeUsage) Requests() apitypes.UsageRequestsResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	return apitypes.UsageRequestsResponse{Requests: f.requests, Capacity: 500}
}

func (f *fakeUsage) History(from, to time.Time) (apitypes.UsageHistoryResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.from, f.to = from, to
	return f.history, f.err
}

func (f *fakeUsage) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clears++
	return f.err
}

// usageHarness builds a server whose usage service is service, and signs in.
func usageHarness(t *testing.T, service Usage) (*harness, string) {
	t.Helper()
	h := newHarness(t, func(o *Options) { o.Services.Usage = service })
	return h, h.signIn()
}

func TestUsageRequestsAnswersTheLog(t *testing.T) {
	fake := &fakeUsage{requests: []apitypes.UsageRequest{{Model: "mirepoix-9b", Status: 200}}}
	h, session := usageHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/usage/requests", withBearer(session)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.UsageRequestsResponse](t, rec)
	if len(got.Requests) != 1 || got.Requests[0].Model != "mirepoix-9b" || got.Capacity != 500 {
		t.Errorf("log = %+v", got)
	}
}

func TestUsageHistoryReadsTheSpanOfTheQuery(t *testing.T) {
	for _, query := range []string{
		"from=2031-03-01T00:00:00Z&to=2031-03-04T00:00:00Z",
		"from=2031-03-01T00:00:00.000Z&to=2031-03-04T00:00:00.000Z",
	} {
		fake := &fakeUsage{}
		h, session := usageHarness(t, fake)
		rec := h.serve(request(http.MethodGet, "/api/v1/usage/history?"+query, withBearer(session)))
		wantStatus(t, rec, http.StatusOK)
		want := time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)
		if !fake.from.Equal(want) || !fake.to.Equal(want.AddDate(0, 0, 3)) {
			t.Errorf("query %q: span %v to %v", query, fake.from, fake.to)
		}
	}
}

func TestUsageHistoryAnswersTheKeys(t *testing.T) {
	id := "a1a1a1a1a1a1"
	fake := &fakeUsage{history: apitypes.UsageHistoryResponse{Enabled: true, RetentionDays: 400,
		Keys: []apitypes.UsageKeyTotals{{KeyID: &id, Requests: 2}}}}
	h, session := usageHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/usage/history", withBearer(session)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.UsageHistoryResponse](t, rec)
	if len(got.Keys) != 1 || got.Keys[0].KeyID == nil || *got.Keys[0].KeyID != id || got.Keys[0].Requests != 2 {
		t.Errorf("keys = %+v, want the one row of the service", got.Keys)
	}
}

func TestUsageHistoryDefaultsToTheLastThirtyDays(t *testing.T) {
	fake := &fakeUsage{}
	h, session := usageHarness(t, fake)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/usage/history", withBearer(session))), http.StatusOK)
	if !fake.to.Equal(h.clock.Now()) {
		t.Errorf("to = %v, want the clock %v", fake.to, h.clock.Now())
	}
	if got := fake.to.Sub(fake.from); got != 30*24*time.Hour {
		t.Errorf("span = %v, want 30 days", got)
	}
}

func TestUsageHistoryRefusesABadSpan(t *testing.T) {
	tests := []struct {
		name, query, parameter string
	}{
		{"a word for a time", "from=yesterday", "from"},
		{"a start after the end", "from=2031-03-05T00:00:00Z&to=2031-03-04T00:00:00Z", "from"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeUsage{}
			h, session := usageHarness(t, fake)
			rec := h.serve(request(http.MethodGet, "/api/v1/usage/history?"+tt.query, withBearer(session)))
			info := wantError(t, rec, http.StatusBadRequest, "invalid_request")
			if info.Detail["parameter"] != tt.parameter {
				t.Errorf("detail = %v, want parameter %q", info.Detail, tt.parameter)
			}
			if fake.calls != 0 {
				t.Errorf("the service was called %d times", fake.calls)
			}
		})
	}
}

func TestUsageClearAnswersNoContent(t *testing.T) {
	fake := &fakeUsage{}
	h, session := usageHarness(t, fake)
	wantStatus(t, h.serve(request(http.MethodPost, "/api/v1/usage/clear", withBearer(session))), http.StatusNoContent)
	if fake.clears != 1 {
		t.Errorf("clears = %d, want 1", fake.clears)
	}

	fake.err = errors.New("the disk is gone")
	wantError(t, h.serve(request(http.MethodPost, "/api/v1/usage/clear", withBearer(session))), http.StatusInternalServerError, "internal_error")
}

// keptError is the error of a clear that leaves files of the history. It has
// the method that the API reads.
type keptError struct{ files []string }

func (e keptError) Error() string       { return "clear the usage history: files stay" }
func (e keptError) KeptFiles() []string { return e.files }

// TestUsageClearNamesTheFileThatStays proves that a clear which leaves files
// answers 503 with the code usage_not_cleared, the names in detail.files, and a
// message that says what stays.
func TestUsageClearNamesTheFileThatStays(t *testing.T) {
	one := []string{`history\usage-2031-03-04.jsonl`}
	three := []string{`history\usage-2031-03-02.jsonl`, `history\usage-2031-03-03.jsonl`, `history\usage-2031-03-04.jsonl`}
	tests := []struct {
		name    string
		files   []string
		message string
	}{
		{"one file", one, `It could not delete the file history\usage-2031-03-04.jsonl in its home folder.`},
		{"three files", three, `It could not delete 3 files in its home folder, such as history\usage-2031-03-02.jsonl.`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeUsage{err: keptError{tt.files}}
			h, session := usageHarness(t, fake)
			info := wantError(t, h.serve(request(http.MethodPost, "/api/v1/usage/clear", withBearer(session))),
				http.StatusServiceUnavailable, apitypes.CodeUsageNotCleared)
			files, _ := info.Detail["files"].([]any)
			if len(files) != len(tt.files) {
				t.Fatalf("detail.files = %v, want %q", info.Detail["files"], tt.files)
			}
			for i, want := range tt.files {
				if files[i] != want {
					t.Errorf("detail.files[%d] = %v, want %q", i, files[i], want)
				}
			}
			if !strings.Contains(info.Message, tt.message) {
				t.Errorf("message = %q, want it to hold %q", info.Message, tt.message)
			}
			const start = "Spork emptied the request log and deleted each day of the usage history that it could."
			if !strings.HasPrefix(info.Message, start) {
				t.Errorf("message = %q, want it to start with %q", info.Message, start)
			}
		})
	}
}

// TestUsageClearOfAFolderThatCannotBeListed proves that a clear which could not
// list the folder of the history answers 503 with the code usage_not_cleared,
// an empty detail.files, and a message that says what was emptied.
func TestUsageClearOfAFolderThatCannotBeListed(t *testing.T) {
	fake := &fakeUsage{err: keptError{[]string{}}}
	h, session := usageHarness(t, fake)
	info := wantError(t, h.serve(request(http.MethodPost, "/api/v1/usage/clear", withBearer(session))),
		http.StatusServiceUnavailable, apitypes.CodeUsageNotCleared)
	if files, ok := info.Detail["files"].([]any); !ok || len(files) != 0 {
		t.Errorf("detail.files = %#v, want an empty list", info.Detail["files"])
	}
	for _, want := range []string{
		"Spork emptied the request log.",
		"It could not read the folder of the usage history",
		"it deleted no day of the history",
	} {
		if !strings.Contains(info.Message, want) {
			t.Errorf("message = %q, want it to hold %q", info.Message, want)
		}
	}
}

func TestUsageWithoutTheServiceIsNotAvailable(t *testing.T) {
	h, session := usageHarness(t, nil)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/usage/requests"},
		{http.MethodGet, "/api/v1/usage/history"},
		{http.MethodPost, "/api/v1/usage/clear"},
	} {
		rec := h.serve(request(route.method, route.path, withBearer(session)))
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "usage" {
			t.Errorf("%s: detail = %v, want feature usage", route.path, info.Detail)
		}
	}
}
