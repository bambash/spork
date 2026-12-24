package client_test

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// TestNotificationCalls checks the method, the escaped path, the decoded answer
// and the coded error of each notification call.
func TestNotificationCalls(t *testing.T) {
	const listed = `{"notifications":[{"id":"n-1a2b3c4d","kind":"load_failed","severity":"problem","params":{"model_name":"Brioche 27B"},"created_at":"2026-12-24T11:42:10Z","read":false,"target":"serve","action":""}],"unread":1}`
	tests := []struct {
		name     string
		method   string
		path     string
		status   int
		answer   string
		call     func(c *client.Client) (apitypes.NotificationList, error)
		wantIDs  []string
		wantCode string
		wantUnr  int
	}{
		{
			name: "list", method: http.MethodGet, path: "/api/v1/notifications", status: http.StatusOK,
			answer:  listed,
			call:    func(c *client.Client) (apitypes.NotificationList, error) { return c.Notifications(testContext(t)) },
			wantIDs: []string{"n-1a2b3c4d"}, wantUnr: 1,
		},
		{
			name: "list that is null", method: http.MethodGet, path: "/api/v1/notifications", status: http.StatusOK,
			answer:  `{"notifications":null,"unread":0}`,
			call:    func(c *client.Client) (apitypes.NotificationList, error) { return c.Notifications(testContext(t)) },
			wantIDs: []string{},
		},
		{
			name: "read one", method: http.MethodPost, path: "/api/v1/notifications/n-a%2Fb/read", status: http.StatusOK,
			answer: listed,
			call: func(c *client.Client) (apitypes.NotificationList, error) {
				return c.ReadNotification(testContext(t), "n-a/b")
			},
			wantIDs: []string{"n-1a2b3c4d"}, wantUnr: 1,
		},
		{
			name: "read all", method: http.MethodPost, path: "/api/v1/notifications/read", status: http.StatusOK,
			answer: `{"notifications":[],"unread":0}`,
			call: func(c *client.Client) (apitypes.NotificationList, error) {
				return c.ReadAllNotifications(testContext(t))
			},
			wantIDs: []string{},
		},
		{
			name: "dismiss one", method: http.MethodDelete, path: "/api/v1/notifications/n-1a2b3c4d", status: http.StatusOK,
			answer: `{"notifications":[],"unread":0}`,
			call: func(c *client.Client) (apitypes.NotificationList, error) {
				return c.DismissNotification(testContext(t), "n-1a2b3c4d")
			},
			wantIDs: []string{},
		},
		{
			name: "dismiss an unknown one", method: http.MethodDelete, path: "/api/v1/notifications/n-missing", status: http.StatusNotFound,
			answer: `{"error":{"code":"notification_not_found","message":"no such notification"}}`,
			call: func(c *client.Client) (apitypes.NotificationList, error) {
				return c.DismissNotification(testContext(t), "n-missing")
			},
			wantCode: "notification_not_found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			method, escaped := "", ""
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				mu.Lock()
				method, escaped = r.Method, r.URL.EscapedPath()
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			})
			c := newClient(t, stubLayout(t, s.addr))
			got, err := tt.call(c)

			mu.Lock()
			defer mu.Unlock()
			if method != tt.method {
				t.Errorf("method = %s, want %s", method, tt.method)
			}
			if escaped != tt.path {
				t.Errorf("escaped path = %s, want %s", escaped, tt.path)
			}
			if tt.wantCode != "" {
				var ce *client.Error
				if !errors.As(err, &ce) {
					t.Fatalf("error = %v, want a *client.Error", err)
				}
				if ce.Code != tt.wantCode {
					t.Errorf("code = %s, want %s", ce.Code, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			var ids []string
			for _, n := range got.Notifications {
				ids = append(ids, n.ID)
			}
			if !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("IDs = %v, want %v", ids, tt.wantIDs)
			}
			if got.Notifications == nil {
				t.Errorf("notifications is nil, want an empty list")
			}
			if got.Unread != tt.wantUnr {
				t.Errorf("unread = %d, want %d", got.Unread, tt.wantUnr)
			}
		})
	}
}

// TestNotificationCallsRefuseAnEmptyID: an empty ID sends no request, and the
// path without an ID is the route that dismisses every notification.
func TestNotificationCallsRefuseAnEmptyID(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx := testContext(t)
	if _, err := c.ReadNotification(ctx, ""); err == nil {
		t.Error("ReadNotification with no ID gave no error")
	}
	if _, err := c.DismissNotification(ctx, ""); err == nil {
		t.Error("DismissNotification with no ID gave no error")
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}
