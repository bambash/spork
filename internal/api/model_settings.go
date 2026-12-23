package api

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

// modelSettingsFeature is the name of the saved launch settings in
// Meta.Features.
const modelSettingsFeature = "model_settings"

// ModelSettings is what the API asks of the saved launch settings of the
// models, and of the facts that the owner sets for the model list of the
// gateway. *fleet.Manager has these methods.
type ModelSettings interface {
	// SaveSettings checks the options against the settings of the engine
	// of the model, saves them as the settings of the model, and returns the
	// settings of the model after the save. No options clear them. A key or
	// a value that the engine does not take is an error with the code
	// option_value_invalid and the key, and nothing changes.
	SaveSettings(ctx context.Context, modelID string, options map[string]any) (fleet.ModelSettings, error)
	// ClearSettings removes the saved settings of the model and returns the
	// settings of the model after that. The recipes of the model stay.
	ClearSettings(ctx context.Context, modelID string) (fleet.ModelSettings, error)
	// SaveRecipe saves the options as the recipe of the model with the name,
	// and returns the settings of the model after the save. A name that is
	// not a recipe name is an error with the code recipe_invalid.
	SaveRecipe(ctx context.Context, modelID, name string, options map[string]any) (fleet.ModelSettings, error)
	// DeleteRecipe removes the recipe of the model with the name, and returns
	// the settings of the model after that. A recipe that is not there is an
	// error with the code recipe_not_found.
	DeleteRecipe(ctx context.Context, modelID, name string) (fleet.ModelSettings, error)
	// IgnoreProposal records whether the owner ignores the launch settings
	// that Spork proposes for the model, and returns the settings of the
	// model after that.
	IgnoreProposal(ctx context.Context, modelID string, ignored bool) (fleet.ModelSettings, error)
	// Facts returns the facts that the model list of the gateway states
	// about the model, with what the owner set. It probes no engine copy.
	Facts(ctx context.Context, modelID string) (fleet.ModelFacts, error)
	// SaveFacts replaces the facts that the owner set for the model and
	// returns the facts after the save. A fact that breaks a rule is an
	// error with the code fact_invalid and the field, and nothing changes.
	// The saved launch settings do not change.
	SaveFacts(ctx context.Context, modelID string, facts fleet.OwnerFacts) (fleet.ModelFacts, error)
	// ClearFacts removes the facts that the owner set for the model and
	// returns the facts after that. The saved launch settings do not
	// change.
	ClearFacts(ctx context.Context, modelID string) (fleet.ModelFacts, error)
}

// handleModelSettingsPut replaces the saved launch settings of a model.
// The options pass the limits of a start first. The answer is the settings
// of the model as the GET route gives them after the save.
func (s *Server) handleModelSettingsPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.ModelSettingsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if !checkStartOptions(w, in.Options) {
		return
	}
	// The values are checked as a start checks them, with the schema of the
	// engine and the folders of the models. Without a fleet no model is
	// listed, so only the service checks the values.
	if len(in.Options) > 0 && s.services.Fleet != nil {
		if !checkLaunchValues(r.Context(), w, s.services.Fleet, id, in.Options,
			"Spork could not save the launch settings of the model.", "Nothing was saved.") {
			return
		}
	}
	settings, err := service.SaveSettings(r.Context(), id, in.Options)
	if err != nil {
		writeFleetError(w, err, "Spork could not save the launch settings of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// handleModelSettingsDelete clears the saved launch settings of a model.
// The answer is the settings of the model as the GET route gives them
// after that.
func (s *Server) handleModelSettingsDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	settings, err := service.ClearSettings(r.Context(), id)
	if err != nil {
		writeFleetError(w, err, "Spork could not clear the launch settings of the model.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// handleModelRecipePut saves a recipe of a model under the name of the path.
// The options pass the checks of a start first. The answer is the settings of
// the model as the GET route gives them after the save.
func (s *Server) handleModelRecipePut(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	name, ok := PathValue(w, r, "name")
	if !ok {
		return
	}
	var in apitypes.RecipeRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if !checkStartOptions(w, in.Options) {
		return
	}
	if len(in.Options) > 0 && s.services.Fleet != nil {
		if !checkLaunchValues(r.Context(), w, s.services.Fleet, id, in.Options,
			"Spork could not save the recipe.", "Nothing was saved.") {
			return
		}
	}
	settings, err := service.SaveRecipe(r.Context(), id, name, in.Options)
	if err != nil {
		writeFleetError(w, err, "Spork could not save the recipe.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// handleModelRecipeDelete deletes a recipe of a model under the name of the
// path. The answer is the settings of the model as the GET route gives them
// after that.
func (s *Server) handleModelRecipeDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	name, ok := PathValue(w, r, "name")
	if !ok {
		return
	}
	settings, err := service.DeleteRecipe(r.Context(), id, name)
	if err != nil {
		writeFleetError(w, err, "Spork could not delete the recipe.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// handleModelProposalPut records whether the owner ignores the launch
// settings that Spork proposes for a model. The answer is the settings of
// the model as the GET route gives them after the change.
func (s *Server) handleModelProposalPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.ModelSettings
	if service == nil {
		writeNotAvailable(w, modelSettingsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	var in apitypes.ProposalRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	settings, err := service.IgnoreProposal(r.Context(), id, in.Ignored)
	if err != nil {
		writeFleetError(w, err, "Spork could not save the choice about the proposed launch settings.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}
