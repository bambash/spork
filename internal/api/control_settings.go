package api

import (
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
)

// handleControlSettings answers GET /api/v1/settings/control.
func (s *Server) handleControlSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.configFile)
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not read the workbench address.")
		return
	}
	WriteJSON(w, http.StatusOK, s.controlSettingsOf(cfg.Control, callerOf(r)))
}

// handleControlSettingsPut saves the workbench address for the next start
// of the daemon. The listener does not move now: it serves the page that
// asks. Only the admin token and a session of this machine may.
func (s *Server) handleControlSettingsPut(w http.ResponseWriter, r *http.Request) {
	if !requireLocal(w, r, "change the workbench address") {
		return
	}
	var in apitypes.ControlSettingsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	cfg, err := config.Load(s.configFile)
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not read the config file.")
		return
	}
	host := strings.TrimSpace(in.Host)
	want := cfg
	want.Control.Host, want.Control.Port, want.Control.LAN = host, in.Port, gateway.IsLANHost(host)
	if err := controlProblems(want, s.gatewayPort()); err != nil {
		writeControlSettingsError(w, err, "Spork could not check the workbench address.")
		return
	}
	if err := config.Save(s.configFile, want); err != nil {
		writeControlSettingsError(w, err, "Spork could not save the workbench address.")
		return
	}
	s.log.InfoContext(r.Context(), "the workbench address is saved; the next start of Spork uses it",
		"host", host, "port", in.Port)
	WriteJSON(w, http.StatusOK, s.controlSettingsOf(want.Control, callerOf(r)))
}

// controlSettingsOf is the answer of the two routes for the saved values.
func (s *Server) controlSettingsOf(saved config.Control, who caller) apitypes.ControlSettings {
	out := apitypes.ControlSettings{
		Host:              saved.Host,
		Port:              saved.Port,
		LAN:               saved.LAN,
		BoundAddr:         net.JoinHostPort(s.controlHost, strconv.Itoa(s.controlPort)),
		WorkbenchURLs:     s.hosts.workbenchURLs(),
		LANFallback:       s.controlFallback,
		LANFallbackReason: s.controlFallbackReason,
		PasswordSet:       s.auth.passwords.isSet(),
		CanChange:         who.how == byToken || (who.how == bySession && !who.limited),
	}
	if s.certs != nil {
		cert := s.certs.WorkbenchCertificate()
		out.Certificate = &cert
	}
	return out
}

// gatewayPort returns the port that the gateway holds now.
func (s *Server) gatewayPort() int {
	if service := s.services.GatewaySettings; service != nil {
		return service.GatewayPort()
	}
	return s.meta.GatewayPort
}

// controlProblems checks a config with a new workbench address. It runs
// Validate on the config as the file will hold it, and again with the port
// that the gateway holds now. Only the problems of the control settings
// count, and the clash of the two ports. It returns nil, or the problems
// joined.
func controlProblems(cfg config.Config, gatewayPort int) error {
	live := cfg
	if gatewayPort != 0 {
		live.Gateway.Port = gatewayPort
	}
	var errs []error
	seen := map[config.Problem]bool{}
	for _, p := range append(cfg.Validate(), live.Validate()...) {
		if controlFieldOf(p) != "" && !seen[p] {
			seen[p] = true
			errs = append(errs, p)
		}
	}
	return errors.Join(errs...)
}

// controlFieldOf returns the field of the request that a problem is about,
// or an empty text for a problem of another setting.
func controlFieldOf(p config.Problem) string {
	switch {
	case p.Key == "control.host", p.Key == "control.lan":
		return apitypes.ControlFieldHost
	case p.Key == "control.port", p.Code == config.CodePortsEqual:
		return apitypes.ControlFieldPort
	}
	return ""
}

// writeControlSettingsError answers for an error of the workbench address. A
// value that the caller can correct names its field in the detail. A problem
// of the config file goes to the caller with its own code.
func writeControlSettingsError(w http.ResponseWriter, err error, failure string) {
	var p config.Problem
	if errors.As(err, &p) {
		if field := controlFieldOf(p); field != "" {
			WriteErrorDetail(w, http.StatusBadRequest, p.Code, p.Message, map[string]any{"field": field})
			return
		}
		noteError(w, err)
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeFailure(w, err, failure)
}
