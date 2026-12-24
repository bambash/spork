package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// modelOperations describes the routes of the models of the library: the fit
// of each model, its saved launch settings, its recipes and its facts. It also
// describes the catalog, which the fit of a catalog model reads.
var modelOperations = map[string]operation{
	"GET /api/v1/models": {
		id: "models", summary: "List the models of the library.",
		needs:   []string{fleetFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelsResponse{}},
	},
	"GET /api/v1/models/fit": {
		id: "modelsFit", summary: "Read the fit of each model of the library.",
		note: "The route starts nothing and reads no model file. The labels come from the library, " +
			"the copies of the engines that are kept and the vitals samples.",
		needs:   []string{fitFeature},
		answers: map[int]any{http.StatusOK: apitypes.FitListResponse{}},
	},
	"POST /api/v1/models/{id}/fit": {
		id: "modelFit", summary: "Check the fit of a model with launch settings.",
		note: "The request changes nothing on the daemon. Without options, the check uses the settings " +
			"that a start with no settings sends.",
		needs:        []string{fitFeature},
		body:         apitypes.FitRequest{},
		bodyOptional: true,
		answers:      map[int]any{http.StatusOK: apitypes.FitAnswer{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeInvalidRequest, apitypes.CodeOptionValueInvalid},
			http.StatusNotFound:   {apitypes.CodeModelNotFound},
		},
	},
	"GET /api/v1/models/{id}/settings": {
		id: "modelSettings", summary: "Read the launch settings of a model.",
		note: "The answer holds the settings of the engine of the model, as the copy of the engine on this " +
			"machine offers them, with the saved settings and what a start with no settings sends now.",
		needs:   []string{fleetFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusNotFound:            {apitypes.CodeModelNotFound},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"PUT /api/v1/models/{id}/settings": {
		id: "modelSettingsPut", summary: "Save the launch settings of a model.",
		note: "The options are checked as a start checks them. A field that is left out clears the saved " +
			"settings. A 400 answer with option_value_invalid names the key in the detail. " +
			"A 400 answer with invalid_request is over a limit.",
		needs:   []string{modelSettingsFeature},
		body:    apitypes.ModelSettingsRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusBadRequest:          {apitypes.CodeInvalidRequest, apitypes.CodeOptionValueInvalid},
			http.StatusNotFound:            {apitypes.CodeModelNotFound},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"DELETE /api/v1/models/{id}/settings": {
		id: "modelSettingsDelete", summary: "Clear the launch settings of a model.",
		note:    "The recipes of the model stay.",
		needs:   []string{modelSettingsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusNotFound:            {apitypes.CodeModelNotFound},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"PUT /api/v1/models/{id}/settings/proposal": {
		id: "modelProposalPut", summary: "Choose whether a start ignores the proposed launch settings.",
		note:    "A field that is left out takes the choice back, as false does.",
		needs:   []string{modelSettingsFeature},
		body:    apitypes.ProposalRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusNotFound:            {apitypes.CodeModelNotFound},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"PUT /api/v1/models/{id}/recipes/{name}": {
		id: "modelRecipePut", summary: "Save a recipe of a model under a name.",
		note: "The name is in the path. A recipe needs at least one launch setting. " +
			"A 400 answer names the code: option_value_invalid names the key in the detail, " +
			"recipe_invalid names a name that is not a recipe name, a recipe with no settings, " +
			"or a model that holds 16 recipes already, and invalid_request is over a limit. " +
			"A 409 answer with model_is_draft: a draft has no recipes.",
		needs:   []string{modelSettingsFeature},
		body:    apitypes.RecipeRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusBadRequest: {
				apitypes.CodeInvalidRequest, apitypes.CodeOptionValueInvalid, apitypes.CodeRecipeInvalid,
			},
			http.StatusNotFound:            {apitypes.CodeModelNotFound},
			http.StatusConflict:            {apitypes.CodeModelIsDraft},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"DELETE /api/v1/models/{id}/recipes/{name}": {
		id: "modelRecipeDelete", summary: "Delete a recipe of a model.",
		note:    "A 404 answer names the code: model_not_found for the model, recipe_not_found for the recipe.",
		needs:   []string{modelSettingsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelSettingsResponse{}},
		errors: map[int][]string{
			http.StatusNotFound:            {apitypes.CodeModelNotFound, apitypes.CodeRecipeNotFound},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown},
		},
	},
	"GET /api/v1/models/{id}/facts": {
		id: "modelFacts", summary: "Read the facts of a model.",
		note:    "The facts say where each value comes from. The route probes no engine copy.",
		needs:   []string{modelSettingsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelFacts{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeModelNotFound}},
	},
	"PUT /api/v1/models/{id}/facts": {
		id: "modelFactsPut", summary: "Save the facts that the owner sets for a model.",
		note: "The request replaces every fact that the owner set before. A field that is left out clears " +
			"that fact. A fact that breaks a rule gets fact_invalid with the field, and nothing changes. " +
			"The saved launch settings do not change.",
		needs:   []string{modelSettingsFeature},
		body:    apitypes.ModelFactsRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelFacts{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeFactInvalid},
			http.StatusNotFound:   {apitypes.CodeModelNotFound},
		},
	},
	"DELETE /api/v1/models/{id}/facts": {
		id: "modelFactsDelete", summary: "Clear the facts that the owner set for a model.",
		note:    "The saved launch settings do not change.",
		needs:   []string{modelSettingsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelFacts{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeModelNotFound}},
	},
	"GET /api/v1/catalog": {
		id: "catalog", summary: "Read the model catalog.",
		note:    "The catalog is data that Spork checks at its start. It does not change until the next start.",
		needs:   []string{catalogFeature},
		answers: map[int]any{http.StatusOK: apitypes.Catalog{}},
	},
	"GET /api/v1/catalog/fit": {
		id: "catalogFit", summary: "Read the fit of each catalog model that can be checked.",
		note: "A catalog model needs a download source and memory facts to have a label. " +
			"The check may search for a copy of an engine that is not kept. It loads nothing.",
		needs:   []string{catalogFeature, fitFeature},
		answers: map[int]any{http.StatusOK: apitypes.FitListResponse{}},
	},
	"GET /api/v1/catalog/fit/{id}": {
		id: "catalogModelFit", summary: "Check the fit of one catalog model.",
		note: "The ID is the ID of a catalog variant. A variant with no download source or no memory facts " +
			"gets not_found. The check may search for a copy of an engine that is not kept. It loads nothing.",
		needs:   []string{catalogFeature, fitFeature},
		answers: map[int]any{http.StatusOK: apitypes.FitAnswer{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeNotFound}},
	},
}
