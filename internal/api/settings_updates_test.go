package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/notify"
)

// stubUpdateCheck reports a fixed last check.
type stubUpdateCheck struct {
	at     time.Time
	failed bool
}

func (s stubUpdateCheck) LastCheck() (time.Time, bool) { return s.at, s.failed }

func (stubUpdateCheck) Wake() {}

var _ UpdateCheck = (*notify.Checker)(nil)

func TestUpdateSettingsWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/settings/updates", withBearer(h.token)),
		request(http.MethodPut, "/api/v1/settings/updates", withBearer(h.token), withJSON(`{"check":false}`)),
	} {
		t.Run(req.Method, func(t *testing.T) {
			info := wantError(t, h.serve(req), http.StatusServiceUnavailable, "not_available")
			if info.Detail["feature"] != updateCheckFeature {
				t.Errorf("detail = %v, want the feature %s", info.Detail, updateCheckFeature)
			}
		})
	}
}

func TestUpdateSettingsReadTheDefault(t *testing.T) {
	h := newHarness(t)
	h.srv.services.UpdateCheck = stubUpdateCheck{}
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/updates", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.UpdateSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Check || got.CheckedAt != nil || got.CheckFailed {
		t.Errorf("settings = %+v, want check on and no check yet", got)
	}
	if !strings.Contains(rec.Body.String(), `"checked_at":null`) {
		t.Errorf("body %s does not hold checked_at null", rec.Body.String())
	}
}

func TestUpdateSettingsTurnTheCheckOff(t *testing.T) {
	h := newHarness(t)
	h.srv.services.UpdateCheck = stubUpdateCheck{}
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/updates", withBearer(h.token), withJSON(`{"check":false}`)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.UpdateSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Check {
		t.Error("the answer says the check is on")
	}
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Updates.Check {
		t.Error("the config file holds updates.check true")
	}
	read := h.serve(request(http.MethodGet, "/api/v1/settings/updates", withBearer(h.token)))
	wantStatus(t, read, http.StatusOK)
	if !strings.Contains(read.Body.String(), `"check":false`) {
		t.Errorf("GET does not agree: %s", read.Body.String())
	}
}

func TestUpdateSettingsReportTheLastCheck(t *testing.T) {
	h := newHarness(t)
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	h.srv.services.UpdateCheck = stubUpdateCheck{at: at, failed: true}
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/updates", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.UpdateSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CheckedAt == nil || !got.CheckedAt.Equal(at) || !got.CheckFailed {
		t.Errorf("settings = %+v, want the last check at %v and failed", got, at)
	}
}

// wakeCounter counts the wakes that the settings route sends.
type wakeCounter struct {
	wakes int
}

func (w *wakeCounter) LastCheck() (time.Time, bool) { return time.Time{}, false }

func (w *wakeCounter) Wake() { w.wakes++ }

func TestUpdateSettingsTurnOnWakesTheCheck(t *testing.T) {
	h := newHarness(t)
	counter := &wakeCounter{}
	h.srv.services.UpdateCheck = counter
	for _, body := range []string{`{"check":false}`, `{"check":true}`} {
		rec := h.serve(request(http.MethodPut, "/api/v1/settings/updates", withBearer(h.token), withJSON(body)))
		wantStatus(t, rec, http.StatusOK)
	}
	if counter.wakes != 1 {
		t.Errorf("wakes = %d, want 1: only the switch turned on wakes the check", counter.wakes)
	}
}

// TestUpdateSettingsPutKeepsTheOtherSettings: a save of updates.check keeps
// the other settings of the file.
func TestUpdateSettingsPutKeepsTheOtherSettings(t *testing.T) {
	h := newHarness(t)
	h.srv.services.UpdateCheck = stubUpdateCheck{}
	if err := os.WriteFile(h.layout.ConfigFile(), []byte("[gateway]\nport = 9000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/updates", withBearer(h.token), withJSON(`{"check":false}`)))
	wantStatus(t, rec, http.StatusOK)
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Gateway.Port != 9000 {
		t.Errorf("gateway.port = %d, want 9000: the save lost it", saved.Gateway.Port)
	}
	if saved.Updates.Check {
		t.Error("updates.check is true, want false")
	}
}
