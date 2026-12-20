package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// vitalsFeature is the name of the vitals sampler in Meta.Features.
const vitalsFeature = "vitals"

// Vitals is what the API asks of the vitals sampler. *telemetry.Sampler has
// these methods.
type Vitals interface {
	// Latest returns the last sample, and false before the first one.
	Latest() (apitypes.Vitals, bool)
	// History returns the samples of the last ten minutes, oldest first.
	History() []apitypes.Vitals
}

// handleVitals answers with the last sample. The sample is null before the
// sampler has taken its first one.
func (s *Server) handleVitals(w http.ResponseWriter, r *http.Request) {
	vitals := s.services.Vitals
	if vitals == nil {
		writeNotAvailable(w, vitalsFeature)
		return
	}
	var response apitypes.VitalsResponse
	if sample, ok := vitals.Latest(); ok {
		response.Sample = &sample
	}
	WriteJSON(w, http.StatusOK, response)
}

// handleVitalsHistory answers with the samples of the last ten minutes,
// oldest first.
func (s *Server) handleVitalsHistory(w http.ResponseWriter, r *http.Request) {
	vitals := s.services.Vitals
	if vitals == nil {
		writeNotAvailable(w, vitalsFeature)
		return
	}
	samples := vitals.History()
	if samples == nil {
		samples = []apitypes.Vitals{}
	}
	WriteJSON(w, http.StatusOK, apitypes.VitalsHistoryResponse{Samples: samples})
}
