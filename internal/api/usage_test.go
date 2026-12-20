package api

import (
	"errors"
	"net/http"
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
