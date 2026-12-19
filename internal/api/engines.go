package api

import (
	"context"
	"net/http"

	"spork/internal/api/apitypes"
)

// enginesFeature is the name of the engine list in Meta.Features.
const enginesFeature = "engines"

// Engines is what the API asks of the engine list. The daemon implements
// it.
type Engines interface {
	// Engines returns the engines that this daemon knows, in its order,
	// each with the copy that Spork found. It probes the engine folders, so
	// it can take some seconds. Its error is a failure of the daemon or the
	// end of ctx.
	Engines(ctx context.Context) (apitypes.EnginesResponse, error)
}

// handleEngines answers with the engines and their copies. A probe changes
// nothing, so the route is a GET.
func (s *Server) handleEngines(w http.ResponseWriter, r *http.Request) {
	service := s.services.Engines
	if service == nil {
		writeNotAvailable(w, enginesFeature)
		return
	}
	out, err := service.Engines(r.Context())
	if err != nil {
		writeFailure(w, err, "Spork could not list the engines.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
