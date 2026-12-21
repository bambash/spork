package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/notify"
)

// The real Center is the service that the routes are written for.
var _ Notifications = (*notify.Center)(nil)

// newNotificationsHarness builds a server whose notifications are a real
// Center in a temporary folder, and raises one download failure and one
// finished download.
func newNotificationsHarness(t *testing.T, changes ...func(*Options)) (*harness, *notify.Center, []apitypes.NotificationEntry) {
	t.Helper()
	center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	var raised []apitypes.NotificationEntry
	for _, n := range []notify.Notice{
		{Kind: apitypes.NotifyKindDownloadFailed, Key: "download_failed|d-1", Params: map[string]string{"repo": "example/tern-9b", "label": "Q4_K_M", "code": "hub_failed"}},
		{Kind: apitypes.NotifyKindDownloadFinished, Key: "download_finished|d-2", Params: map[string]string{"repo": "example/heron-4b", "label": ""}},
	} {
		entry, _, err := center.Raise(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		raised = append(raised, entry)
	}
	all := append([]func(*Options){func(o *Options) { o.Services.Notifications = center }}, changes...)
	return newHarness(t, all...), center, raised
}

// notificationList decodes the body of an answer that holds the list.
func notificationList(t *testing.T, rec interface{ Bytes() []byte }) apitypes.NotificationList {
	t.Helper()
	var list apitypes.NotificationList
	if err := json.Unmarshal(rec.Bytes(), &list); err != nil {
		t.Fatalf("decode the list: %v", err)
	}
	return list
}

func TestNotificationRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	routes := []*http.Request{
		request(http.MethodGet, "/api/v1/notifications", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/notifications/read", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/notifications/n-1a2b3c4d/read", withBearer(h.token), withHost(h.host)),
		request(http.MethodDelete, "/api/v1/notifications", withBearer(h.token), withHost(h.host)),
		request(http.MethodDelete, "/api/v1/notifications/n-1a2b3c4d", withBearer(h.token), withHost(h.host)),
	}
	for _, req := range routes {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "notifications" {
			t.Errorf("%s: detail = %v, want the feature notifications", req.URL.Path, info.Detail)
		}
	}
}

func TestNotificationRoutesNeedASignIn(t *testing.T) {
	h, _, _ := newNotificationsHarness(t)
	routes := []*http.Request{
		request(http.MethodGet, "/api/v1/notifications", withHost(h.host)),
		request(http.MethodPost, "/api/v1/notifications/read", withHost(h.host)),
		request(http.MethodPost, "/api/v1/notifications/n-1a2b3c4d/read", withHost(h.host)),
		request(http.MethodDelete, "/api/v1/notifications", withHost(h.host)),
		request(http.MethodDelete, "/api/v1/notifications/n-1a2b3c4d", withHost(h.host)),
	}
	for _, req := range routes {
		wantError(t, h.serve(req), http.StatusUnauthorized, "unauthorized")
	}
}

func TestNotificationsAreListedNewestFirst(t *testing.T) {
	h, _, raised := newNotificationsHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/notifications", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	list := notificationList(t, rec.Body)
	if len(list.Notifications) != 2 {
		t.Fatalf("list has %d entries, want 2", len(list.Notifications))
	}
	if list.Notifications[0].ID != raised[1].ID || list.Notifications[0].Kind != apitypes.NotifyKindDownloadFinished {
		t.Errorf("first entry = %+v, want the finished download", list.Notifications[0])
	}
	if list.Unread != 2 {
		t.Errorf("unread = %d, want 2", list.Unread)
	}
	if list.Notifications[1].Params == nil {
		t.Error("the params of an entry are null, want an object")
	}
}

func TestANotificationIsReadAndDismissed(t *testing.T) {
	h, _, raised := newNotificationsHarness(t)
	first := raised[0].ID

	rec := h.serve(request(http.MethodPost, "/api/v1/notifications/"+first+"/read", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if list := notificationList(t, rec.Body); list.Unread != 1 {
		t.Errorf("unread after the read = %d, want 1", list.Unread)
	}

	rec = h.serve(request(http.MethodDelete, "/api/v1/notifications/"+first, withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if list := notificationList(t, rec.Body); len(list.Notifications) != 1 {
		t.Errorf("entries after the dismiss = %d, want 1", len(list.Notifications))
	}

	wantError(t, h.serve(request(http.MethodDelete, "/api/v1/notifications/n-ffffffff", withBearer(h.token), withHost(h.host))),
		http.StatusNotFound, apitypes.CodeNotificationNotFound)
	wantError(t, h.serve(request(http.MethodPost, "/api/v1/notifications/n-ffffffff/read", withBearer(h.token), withHost(h.host))),
		http.StatusNotFound, apitypes.CodeNotificationNotFound)
}

func TestAllNotificationsAreReadAndDismissed(t *testing.T) {
	h, _, _ := newNotificationsHarness(t)

	rec := h.serve(request(http.MethodPost, "/api/v1/notifications/read", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	list := notificationList(t, rec.Body)
	if list.Unread != 0 || len(list.Notifications) != 2 {
		t.Errorf("after read all = %+v, want two entries and none unread", list)
	}

	rec = h.serve(request(http.MethodDelete, "/api/v1/notifications", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := strings.ReplaceAll(rec.Body.String(), " ", ""); !strings.Contains(got, `"notifications":[]`) {
		t.Errorf("body = %s, want an empty list", rec.Body.String())
	}
}

func TestANetworkSessionReadsAndDismissesNotifications(t *testing.T) {
	h, _, raised := newNotificationsHarness(t, onEveryAddress(newNetworkMachine()))
	network := h.signInFrom(testRemote)
	routes := []*http.Request{
		request(http.MethodGet, "/api/v1/notifications", withBearer(network), withRemote(testRemote), withTLS()),
		request(http.MethodPost, "/api/v1/notifications/"+raised[0].ID+"/read", withBearer(network), withRemote(testRemote), withTLS()),
		request(http.MethodPost, "/api/v1/notifications/read", withBearer(network), withRemote(testRemote), withTLS()),
		request(http.MethodDelete, "/api/v1/notifications/"+raised[0].ID, withBearer(network), withRemote(testRemote), withTLS()),
		request(http.MethodDelete, "/api/v1/notifications", withBearer(network), withRemote(testRemote), withTLS()),
	}
	for _, req := range routes {
		wantStatus(t, h.serve(req), http.StatusOK)
	}
}

// TestMetaNamesTheNewerSporkRelease: the meta answer names the newest release
// of Spork that the notifications know of when it is newer than the daemon,
// and is null otherwise.
func TestMetaNamesTheNewerSporkRelease(t *testing.T) {
	const url = "https://github.com/bambash/spork/releases/tag/v1.3.0"
	tests := []struct {
		name string
		tag  string
		want *apitypes.SporkUpdate
	}{
		{"a newer release", "v1.3.0", &apitypes.SporkUpdate{Version: "1.3.0", URL: url}},
		{"a release that the daemon runs", "v1.2.3", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
			h := newHarness(t, func(o *Options) { o.Services.Notifications = center })
			_, _, err := center.Raise(t.Context(), notify.Notice{
				Kind: apitypes.NotifyKindSporkUpdate,
				Key:  "spork_update|" + tt.tag,
				Params: map[string]string{
					apitypes.NotifyParamVersion:        strings.TrimPrefix(tt.tag, "v"),
					apitypes.NotifyParamCurrentVersion: "1.2.3",
					apitypes.NotifyParamURL:            "https://github.com/bambash/spork/releases/tag/" + tt.tag,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
			wantStatus(t, rec, http.StatusOK)
			var got apitypes.Meta
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			switch {
			case tt.want == nil && got.SporkUpdate != nil:
				t.Errorf("spork_update = %+v, want null", *got.SporkUpdate)
			case tt.want != nil && (got.SporkUpdate == nil || *got.SporkUpdate != *tt.want):
				t.Errorf("spork_update = %v, want %+v", got.SporkUpdate, *tt.want)
			}
			if tt.want == nil && !strings.Contains(rec.Body.String(), `"spork_update":null`) {
				t.Errorf("body = %s, want the name spork_update with null", rec.Body.String())
			}
		})
	}
}
