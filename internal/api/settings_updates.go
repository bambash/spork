package api

import (
	"net/http"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// updateCheckFeature is the name of the daily check of the engine releases
// in Meta.Features.
const updateCheckFeature = "update_check"

// UpdateCheck is what the API asks of the daily check of the engine
// releases. *notify.Checker has this method.
type UpdateCheck interface {
	// LastCheck returns when the last check ended, the zero time before the
	// first one, and whether it failed.
	LastCheck() (time.Time, bool)
	// Wake ends the wait of the check, so a check runs now. It never blocks.
	Wake()
}

// handleUpdateSettings answers GET /api/v1/settings/updates.
func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	service := s.services.UpdateCheck
	if service == nil {
		writeNotAvailable(w, updateCheckFeature)
		return
	}
	cfg, err := config.Load(s.configFile)
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not read the update setting.")
		return
	}
	WriteJSON(w, http.StatusOK, updateSettingsOf(cfg.Updates.Check, service))
}

// handleUpdateSettingsPut sets updates.check. The next check reads it, so
// no restart is needed.
func (s *Server) handleUpdateSettingsPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.UpdateCheck
	if service == nil {
		writeNotAvailable(w, updateCheckFeature)
		return
	}
	var in apitypes.UpdateSettingsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	s.updatesMu.Lock()
	defer s.updatesMu.Unlock()
	cfg, err := config.Load(s.configFile)
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not read the config file.")
		return
	}
	cfg.Updates.Check = in.Check
	if err := config.Save(s.configFile, cfg); err != nil {
		writeControlSettingsError(w, err, "Spork could not save the update setting.")
		return
	}
	s.log.InfoContext(r.Context(), "the daily check for engine updates is changed", "check", in.Check)
	if in.Check {
		// A switch turned on acts at once. The check still keeps its once-a-day floor.
		service.Wake()
	}
	WriteJSON(w, http.StatusOK, updateSettingsOf(in.Check, service))
}

// updateSettingsOf is the answer of the two routes.
func updateSettingsOf(check bool, service UpdateCheck) apitypes.UpdateSettings {
	out := apitypes.UpdateSettings{Check: check}
	if at, failed := service.LastCheck(); !at.IsZero() {
		out.CheckedAt, out.CheckFailed = &at, failed
	}
	return out
}
