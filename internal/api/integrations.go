package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/integrations"
)

// integrationsFeature is the name of the integrations in Meta.Features.
const integrationsFeature = "integrations"

// Integrations is what the API asks of the integrations.
// *integrations.Service has these methods.
type Integrations interface {
	// List returns every integration with its state. It changes nothing.
	List(ctx context.Context) (apitypes.IntegrationList, error)
	// Preview returns the change as a diff with the key masked, and a token
	// for Apply. It changes nothing.
	Preview(ctx context.Context, id string) (apitypes.IntegrationPreview, error)
	// Apply makes the change of the last preview.
	Apply(ctx context.Context, id, token string) (apitypes.IntegrationResult, error)
	// Undo puts back the file from before the apply.
	Undo(ctx context.Context, id string) (apitypes.IntegrationResult, error)
	// Test sends one small request through the gateway with the settings
	// in the file.
	Test(ctx context.Context, id string) (apitypes.IntegrationTestResult, error)
}

// integrationStatus returns the status of the answer for a code of the
// integration routes, and false for any other code.
func integrationStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeIntegrationNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeIntegrationTokenInvalid:
		return http.StatusBadRequest, true
	case apitypes.CodeIntegrationNotApplied, apitypes.CodeIntegrationFileChanged, apitypes.CodeIntegrationApplied,
		apitypes.CodeIntegrationCannotApply, apitypes.CodeIntegrationNoModel, apitypes.CodeIntegrationReadOnly:
		return http.StatusConflict, true
	}
	return 0, false
}

// writeIntegrationError answers for an error of the integrations.
func writeIntegrationError(w http.ResponseWriter, err error, failure string) {
	var coded *integrations.Error
	if errors.As(err, &coded) {
		if status, ok := integrationStatus(coded.Code); ok {
			WriteError(w, status, coded.Code, coded.Message)
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleIntegrations lists the integrations.
func (s *Server) handleIntegrations(w http.ResponseWriter, r *http.Request) {
	service := s.services.Integrations
	if service == nil {
		writeNotAvailable(w, integrationsFeature)
		return
	}
	list, err := service.List(r.Context())
	if err != nil {
		writeIntegrationError(w, err, "Spork could not read the integrations.")
		return
	}
	if list.Integrations == nil {
		list.Integrations = []apitypes.Integration{}
	}
	WriteJSON(w, http.StatusOK, list)
}

// handleIntegrationPreview previews a change. It is a POST because it
// makes a token; it changes no file.
func (s *Server) handleIntegrationPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// The setup writes the settings file of another program, so it needs this machine.
	if !requireLocal(w, r, "preview the setup of a coding agent") {
		return
	}
	service := s.services.Integrations
	if service == nil {
		writeNotAvailable(w, integrationsFeature)
		return
	}
	preview, err := service.Preview(r.Context(), id)
	if err != nil {
		writeIntegrationError(w, err, "Spork could not preview the change.")
		return
	}
	WriteJSON(w, http.StatusOK, preview)
}

// handleIntegrationApply applies a change with the token of its preview.
func (s *Server) handleIntegrationApply(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// The setup writes the settings file of another program, so it needs this machine.
	if !requireLocal(w, r, "set up a coding agent") {
		return
	}
	service := s.services.Integrations
	if service == nil {
		writeNotAvailable(w, integrationsFeature)
		return
	}
	var in apitypes.IntegrationApplyRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.Apply(r.Context(), id, in.Token)
	if err != nil {
		writeIntegrationError(w, err, "Spork could not apply the change.")
		return
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleIntegrationUndo undoes an applied change.
func (s *Server) handleIntegrationUndo(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// Undo writes the settings file of another program again, so it needs this machine.
	if !requireLocal(w, r, "undo the setup of a coding agent") {
		return
	}
	service := s.services.Integrations
	if service == nil {
		writeNotAvailable(w, integrationsFeature)
		return
	}
	out, err := service.Undo(r.Context(), id)
	if err != nil {
		writeIntegrationError(w, err, "Spork could not undo the change.")
		return
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleIntegrationTest tests an applied change.
func (s *Server) handleIntegrationTest(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// The test reads the setup of another program, so it needs this machine.
	if !requireLocal(w, r, "test the setup of a coding agent") {
		return
	}
	service := s.services.Integrations
	if service == nil {
		writeNotAvailable(w, integrationsFeature)
		return
	}
	out, err := service.Test(r.Context(), id)
	if err != nil {
		writeIntegrationError(w, err, "Spork could not test the change.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
