package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
)

// gatewaySettingsFeature is the name of the gateway settings in
// Meta.Features.
const gatewaySettingsFeature = "gateway_settings"

// GatewaySettings is what the API asks of the gateway listener. The daemon
// implements it.
type GatewaySettings interface {
	// GatewaySettings returns the gateway settings of the config file and
	// where the gateway listens now.
	GatewaySettings(ctx context.Context) (apitypes.GatewaySettings, error)
	// ApplyGateway checks the host, the port and the list of engines whose
	// models load on demand with the rules of the config, binds a new
	// address while the daemon runs, saves them, and gives the list to the
	// running gateway. A value
	// that the rules refuse is an error that holds config.Problem values,
	// and nothing changes. A bind that fails is a *gateway.Error, and the
	// old bind stays. A save that fails after the bind is a config.Problem
	// with the code file_unwritable, and the new bind stays.
	ApplyGateway(ctx context.Context, req apitypes.GatewaySettingsRequest) (apitypes.GatewaySettings, error)
	// GatewayPort returns the port that the gateway listens on now, or 0.
	GatewayPort() int
}

func (s *Server) handleGatewaySettings(w http.ResponseWriter, r *http.Request) {
	service := s.services.GatewaySettings
	if service == nil {
		writeNotAvailable(w, gatewaySettingsFeature)
		return
	}
	out, err := service.GatewaySettings(r.Context())
	if err != nil {
		writeSettingsError(w, err, "Spork could not read the gateway settings.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleGatewaySettingsPut moves the gateway to another address or port.
// The answer goes out after the new bind, so the workbench shows where the
// gateway listens.
func (s *Server) handleGatewaySettingsPut(w http.ResponseWriter, r *http.Request) {
	// The address of the gateway says who can connect to Spork, so only this machine changes it.
	if !requireLocal(w, r, "change the address of the gateway") {
		return
	}
	service := s.services.GatewaySettings
	if service == nil {
		writeNotAvailable(w, gatewaySettingsFeature)
		return
	}
	var in apitypes.GatewaySettingsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.ApplyGateway(r.Context(), in)
	if err != nil {
		writeSettingsError(w, err, "Spork could not change the gateway.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// fieldOfKey returns the field of the request that holds a setting, or an
// empty text for a setting that the request does not hold.
func fieldOfKey(key string) string {
	switch key {
	case "gateway.host", "gateway.lan":
		return apitypes.GatewayFieldHost
	case "gateway.port":
		return apitypes.GatewayFieldPort
	case "gateway.on_demand_engines":
		return apitypes.GatewayFieldOnDemandEngines
	}
	return ""
}

// holderEntries returns the "holders" list of the detail of a port in use:
// one object per program, with "pid" and, when it is known, "image". It
// matches the list of a start failure. It returns nil when the error names
// no program, so the detail has no "holders" key.
func holderEntries(ge *gateway.Error) []map[string]any {
	var held *gateway.PortHeld
	if !errors.As(ge, &held) || len(held.Holders) == 0 {
		return nil
	}
	entries := make([]map[string]any, 0, len(held.Holders))
	for _, h := range held.Holders {
		entry := map[string]any{"pid": int(h.PID)}
		if h.Image != "" {
			entry["image"] = h.Image
		}
		entries = append(entries, entry)
	}
	return entries
}

// writeSettingsError answers for an error of the gateway settings. A value
// that the caller can correct names its field in the detail. A problem of
// the config file goes to the caller with its own code. Every other error
// is a failure of the daemon.
func writeSettingsError(w http.ResponseWriter, err error, failure string) {
	var ge *gateway.Error
	if errors.As(err, &ge) {
		status, field := http.StatusBadRequest, apitypes.GatewayFieldHost
		detail := map[string]any{}
		switch ge.Code {
		case gateway.CodePortInUse:
			status, field = http.StatusConflict, apitypes.GatewayFieldPort
			if holders := holderEntries(ge); holders != nil {
				detail["holders"] = holders
			}
		case gateway.CodePortInvalid:
			field = apitypes.GatewayFieldPort
		}
		detail["field"] = field
		WriteErrorDetail(w, status, string(ge.Code), ge.Message, detail)
		return
	}
	var p config.Problem
	if errors.As(err, &p) {
		if field := fieldOfKey(p.Key); field != "" {
			WriteErrorDetail(w, http.StatusBadRequest, p.Code, p.Message, map[string]any{"field": field})
			return
		}
		noteError(w, err)
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeFailure(w, err, failure)
}
