package api

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fitFeature is the name of the fit model in Meta.Features.
const fitFeature = "fit"

// Fit is what the API asks of the fit model. *fleet.Manager has these
// methods. FitList and Fit answer without starting, stopping or reading
// anything that a start would read. FitCatalog and FitCatalogModel may search
// for the copy of an engine that is not kept, and they load nothing.
type Fit interface {
	// FitList returns one label for each model of the library.
	FitList(ctx context.Context) (apitypes.FitListResponse, error)
	// Fit returns the verdict of one load of a model with the given launch
	// settings. Null or empty options mean the settings of a start with no
	// settings.
	Fit(ctx context.Context, modelID string, options map[string]any) (apitypes.FitAnswer, error)
	// FitCatalog returns one label for each catalog variant that has a
	// download source and memory facts. It can search for the copy of an
	// engine that is not kept, and it loads nothing.
	FitCatalog(ctx context.Context, variants []apitypes.CatalogVariant) (apitypes.FitListResponse, error)
	// FitCatalogModel returns the verdict of one catalog variant with its
	// numbers. The variant must have a download source and memory facts.
	FitCatalogModel(ctx context.Context, variant apitypes.CatalogVariant) (apitypes.FitAnswer, error)
}

// handleCatalogFit answers GET /api/v1/catalog/fit: one label for each catalog
// variant that has a download source and memory facts.
func (s *Server) handleCatalogFit(w http.ResponseWriter, r *http.Request) {
	if s.services.Catalog == nil {
		writeNotAvailable(w, catalogFeature)
		return
	}
	if s.services.Fit == nil {
		writeNotAvailable(w, fitFeature)
		return
	}
	var variants []apitypes.CatalogVariant
	for _, family := range s.services.Catalog.Read(r.Context()).Families {
		variants = append(variants, family.Variants...)
	}
	out, err := s.services.Fit.FitCatalog(r.Context(), variants)
	if err != nil {
		writeFleetError(w, err, "Spork could not check the fit of the catalog models.")
		return
	}
	if out.Models == nil {
		out.Models = []apitypes.FitListEntry{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleCatalogModelFit answers GET /api/v1/catalog/fit/{id}: the verdict of one
// catalog variant with its numbers. The ID is the variant ID. It has the same
// checks, in the same order, as handleCatalogFit.
func (s *Server) handleCatalogModelFit(w http.ResponseWriter, r *http.Request) {
	if s.services.Catalog == nil {
		writeNotAvailable(w, catalogFeature)
		return
	}
	if s.services.Fit == nil {
		writeNotAvailable(w, fitFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	variant, found := catalogVariantOf(s.services.Catalog.Read(r.Context()), id)
	if !found {
		WriteError(w, http.StatusNotFound, apitypes.CodeNotFound, "The catalog has no such model.")
		return
	}
	if variant.Download == nil || variant.Memory == nil {
		WriteError(w, http.StatusNotFound, apitypes.CodeNotFound, "The catalog does not have the memory facts of this model.")
		return
	}
	out, err := s.services.Fit.FitCatalogModel(r.Context(), variant)
	if err != nil {
		writeFleetError(w, err, "Spork could not check the fit of the catalog model.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// catalogVariantOf returns the variant with the ID, and false when the catalog
// has none.
func catalogVariantOf(catalog apitypes.Catalog, id string) (apitypes.CatalogVariant, bool) {
	for _, family := range catalog.Families {
		for _, variant := range family.Variants {
			if variant.ID == id {
				return variant, true
			}
		}
	}
	return apitypes.CatalogVariant{}, false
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
