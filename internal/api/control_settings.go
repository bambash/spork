package api

import (
	"errors"
	"net"
	"net/http"
	"slices"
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
	WriteJSON(w, http.StatusOK, s.controlSettingsOf(cfg, callerOf(r)))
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
	host := strings.TrimSpace(in.Host)
	lan := gateway.IsLANHost(host)
	// The gateway port is a live value, not a key of the file, so it is read
	// before the lock. The check that uses it runs inside the change.
	gatewayPort := s.gatewayPort()
	var refused error
	// unchanged is true when the change found the three values in place: Update
	// then writes nothing and returns no error.
	var unchanged bool
	saved, err := config.Update(r.Context(), s.configFile, func(c *config.Config) error {
		same := c.Control.Host == host && c.Control.Port == in.Port && c.Control.LAN == lan
		c.Control.Host, c.Control.Port, c.Control.LAN = host, in.Port, lan
		// An absent list keeps the saved one, so a client that does not send
		// the field never clears it.
		if in.Addresses != nil {
			addresses := addressesOf(*in.Addresses)
			same = same && slices.Equal(c.Network.Addresses, addresses)
			c.Network.Addresses = addresses
		}
		refused = controlProblems(*c, gatewayPort, in.Addresses != nil)
		if refused != nil {
			return refused
		}
		if same {
			unchanged = true
			return config.ErrNoChange
		}
		return nil
	})
	if refused != nil {
		writeControlSettingsError(w, refused, "Spork could not check the workbench address.")
		return
	}
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not save the workbench address.")
		return
	}
	if !unchanged {
		s.log.InfoContext(r.Context(), "the workbench address is saved; the next start of Spork uses it",
			"host", host, "port", in.Port)
	}
	WriteJSON(w, http.StatusOK, s.controlSettingsOf(saved, callerOf(r)))
}

// addressesOf returns a copy of a list of addresses. It is never nil, so an
// answer holds [] and not null, and the config file holds an empty list.
func addressesOf(list []string) []string {
	return append([]string{}, list...)
}

// controlSettingsOf is the answer of the two routes for the saved values.
func (s *Server) controlSettingsOf(saved config.Config, who caller) apitypes.ControlSettings {
	out := apitypes.ControlSettings{
		Host:              saved.Control.Host,
		Port:              saved.Control.Port,
		LAN:               saved.Control.LAN,
		BoundAddr:         net.JoinHostPort(s.controlHost, strconv.Itoa(s.controlPort)),
		WorkbenchURLs:     s.hosts.workbenchURLs(),
		LANFallback:       s.controlFallback,
		LANFallbackReason: s.controlFallbackReason,
		PasswordSet:       s.auth.passwords.isSet(),
		CanChange:         who.how == byToken || (who.how == bySession && !who.limited),
		Addresses:         addressesOf(saved.Network.Addresses),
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
// that the gateway holds now. It counts the problems of the control settings
// and the clash of the two ports. It counts a problem of network.addresses
// only when withAddresses is true, so a bad list in the file does not refuse
// a save that does not change the list. It returns nil, or the problems
// joined.
func controlProblems(cfg config.Config, gatewayPort int, withAddresses bool) error {
	live := cfg
	if gatewayPort != 0 {
		live.Gateway.Port = gatewayPort
	}
	var errs []error
	seen := map[config.Problem]bool{}
	for _, p := range append(cfg.Validate(), live.Validate()...) {
		if controlFieldOf(p) == "" || (p.Key == "network.addresses" && !withAddresses) || seen[p] {
			continue
		}
		seen[p] = true
		errs = append(errs, p)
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
	case p.Key == "network.addresses":
		return apitypes.ControlFieldAddresses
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
		// Another writer holds the file. The caller may try again.
		if p.Code == config.CodeFileBusy {
			WriteError(w, http.StatusServiceUnavailable, p.Code, p.Message)
			return
		}
		WriteError(w, http.StatusInternalServerError, p.Code, p.Message)
		return
	}
	writeFailure(w, err, failure)
}
