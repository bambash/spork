package client_test

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/client"
)

// TestUsageCalls checks the method, the path and the query of each usage call.
// The span is sent in UTC, so a time in another zone gives the same query.
func TestUsageCalls(t *testing.T) {
	zone := time.FixedZone("UTC+3", 3*3600)
	from := time.Date(2031, 3, 4, 15, 0, 0, 0, zone)
	to := time.Date(2031, 3, 4, 16, 20, 0, 0, zone)
	tests := []struct {
		name      string
		path      string
		wantQuery string
		call      func(t *testing.T, c *client.Client) error
	}{
		{
			name: "history", path: "/api/v1/usage/history",
			wantQuery: "from=2031-03-04T12%3A00%3A00Z&to=2031-03-04T13%3A20%3A00Z",
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.UsageHistory(testContext(t), from, to)
				return err
			},
		},
		{
			name: "requests", path: "/api/v1/usage/requests",
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.UsageRequests(testContext(t))
				return err
			},
		},
		{
			name: "gateway keys", path: "/api/v1/gateway/keys",
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.GatewayKeys(testContext(t))
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{}`)
			})
			c := newClient(t, stubLayout(t, s.addr))
			if err := tt.call(t, c); err != nil {
				t.Fatalf("call: %v", err)
			}
			var got []seen
			for _, req := range s.seen() {
				if !req.isPing() {
					got = append(got, req)
				}
			}
			if len(got) != 1 {
				t.Fatalf("requests = %d, want 1", len(got))
			}
			if got[0].method != http.MethodGet || got[0].path != tt.path {
				t.Errorf("request = %s %s, want GET %s", got[0].method, got[0].path, tt.path)
			}
			if got[0].query != tt.wantQuery {
				t.Errorf("query = %q, want %q", got[0].query, tt.wantQuery)
			}
		})
	}
}

// TestUsageCallsTurnNullIntoAnEmptyList checks that a null list in the answer
// is an empty list for the caller.
func TestUsageCallsTurnNullIntoAnEmptyList(t *testing.T) {
	var mu sync.Mutex
	answer := ""
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		body := answer
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx := testContext(t)
	now := time.Date(2031, 3, 4, 13, 0, 0, 0, time.UTC)

	mu.Lock()
	answer = `{"enabled":false,"retention_days":30,"hours":null,"keys":null}`
	mu.Unlock()
	h, err := c.UsageHistory(ctx, now, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("UsageHistory: %v", err)
	}
	if h.Hours == nil || len(h.Hours) != 0 {
		t.Errorf("hours = %#v, want an empty list", h.Hours)
	}
	if h.Keys == nil || len(h.Keys) != 0 {
		t.Errorf("keys = %#v, want an empty list", h.Keys)
	}

	mu.Lock()
	answer = `{"requests":null,"capacity":500}`
	mu.Unlock()
	r, err := c.UsageRequests(ctx)
	if err != nil {
		t.Fatalf("UsageRequests: %v", err)
	}
	if r.Requests == nil || len(r.Requests) != 0 {
		t.Errorf("requests = %#v, want an empty list", r.Requests)
	}

	mu.Lock()
	answer = `{"keys":null}`
	mu.Unlock()
	keys, err := c.GatewayKeys(ctx)
	if err != nil {
		t.Fatalf("GatewayKeys: %v", err)
	}
	if keys == nil || len(keys) != 0 {
		t.Errorf("keys = %#v, want an empty list", keys)
	}
}

// TestUsageCallsKeepTheErrorCode checks that a refusal of the daemon reaches the
// caller as a *client.Error with its status and its code.
func TestUsageCallsKeepTheErrorCode(t *testing.T) {
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":"state_unreadable","message":"the state cannot be read"}}`)
	})
	c := newClient(t, stubLayout(t, s.addr))
	_, err := c.UsageRequests(testContext(t))
	var apiErr *client.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v, want a *client.Error", err)
	}
	if apiErr.Status != http.StatusServiceUnavailable || apiErr.Code != "state_unreadable" {
		t.Errorf("error = %d %s, want 503 state_unreadable", apiErr.Status, apiErr.Code)
	}
}
