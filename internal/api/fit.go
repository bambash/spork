package api

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fitFeature is the name of the fit model in Meta.Features.
const fitFeature = "fit"

// Fit is what the API asks of the fit model. *fleet.Manager has these
// methods. Both answer without starting, stopping or reading anything that a
// start would read.
type Fit interface {
	// FitList returns one label for each model of the library.
	FitList(ctx context.Context) (apitypes.FitListResponse, error)
	// Fit returns the verdict of one load of a model with the given launch
	// settings. Null or empty options mean the settings of a start with no
	// settings.
	Fit(ctx context.Context, modelID string, options map[string]any) (apitypes.FitAnswer, error)
}

// handleModelsFit answers GET /api/v1/models/fit. It starts nothing and reads
// no model file: the labels come from the library record, the copies that are
// already kept and the vitals samples.
func (s *Server) handleModelsFit(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fit
	if service == nil {
		writeNotAvailable(w, fitFeature)
		return
	}
	out, err := service.FitList(r.Context())
	if err != nil {
		writeFleetError(w, err, "Spork could not check the fit of the models.")
		return
	}
	// A list is never null on the wire, whatever the service returns.
	if out.Models == nil {
		out.Models = []apitypes.FitListEntry{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleModelFit answers POST /api/v1/models/{id}/fit. The POST changes nothing
// on the daemon. It is a calculation of the fit model, and the body has the
// settings to check. The same limits as a start apply to the settings.
func (s *Server) handleModelFit(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fit
	if service == nil {
		writeNotAvailable(w, fitFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.FitRequest
	if !decodeJSON(w, r, &in, bodyCanBeLeftOut) {
		return
	}
	if !checkStartOptions(w, in.Options) {
		return
	}
	out, err := service.Fit(r.Context(), id, in.Options)
	if err != nil {
		writeFleetError(w, err, "Spork could not check the fit of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
