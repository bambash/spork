package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

// handleModelFacts sends what the model list of the gateway states about a
// model now, with where each fact comes from and what the owner set. It
// probes no engine copy.
func (s *Server) handleModelFacts(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	facts, err := service.Facts(r.Context(), id)
	if err != nil {
		writeFleetError(w, err, "Spork could not read the facts of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, factsResponse(facts))
}

// handleModelFactsPut replaces the facts that the owner set for a model. The
// answer is the facts as the GET route gives them after the save.
func (s *Server) handleModelFactsPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.ModelFactsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	facts, err := service.SaveFacts(r.Context(), id, fleet.OwnerFacts{
		Alias:           in.Alias,
		MaxOutputTokens: in.MaxOutputTokens,
		Vision:          in.Vision,
		Reasoning:       in.Reasoning,
		ReasoningLevels: in.ReasoningLevels,
	})
	if err != nil {
		writeFleetError(w, err, "Spork could not save the facts of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, factsResponse(facts))
}

// handleModelFactsDelete clears the facts that the owner set for a model.
// The answer is the facts as the GET route gives them after that.
func (s *Server) handleModelFactsDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	facts, err := service.ClearFacts(r.Context(), id)
	if err != nil {
		writeFleetError(w, err, "Spork could not clear the facts of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, factsResponse(facts))
}

// factsResponse returns the wire form of the facts. Every list in it is a
// list, never null.
func factsResponse(in fleet.ModelFacts) apitypes.ModelFacts {
	return apitypes.ModelFacts{
		Model:            in.Model,
		ContextLength:    in.ContextLength,
		ContextSource:    in.ContextSource,
		MaxOutputTokens:  in.MaxOutputTokens,
		MaxOutputSource:  in.MaxOutputSource,
		MaxOutputDefault: in.MaxOutputDefault,
		Vision:           in.Vision,
		VisionSource:     in.VisionSource,
		VisionDetected:   in.VisionDetected,
		Reasoning:        in.Reasoning,
		ReasoningSource:  in.ReasoningSource,
		ReasoningLevels:  append([]string{}, in.ReasoningLevels...),
		Owner: apitypes.ModelFactsRequest{
			Alias:           in.Owner.Alias,
			MaxOutputTokens: in.Owner.MaxOutputTokens,
			Vision:          in.Owner.Vision,
			Reasoning:       in.Owner.Reasoning,
			ReasoningLevels: append([]string{}, in.Owner.ReasoningLevels...),
		},
		RequestName: in.RequestName,
	}
}
