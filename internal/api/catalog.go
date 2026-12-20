package api

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// catalogFeature is the name of the catalog in Meta.Features.
const catalogFeature = "catalog"

// Catalog is what the API asks of the model catalog. The catalog package
// implements it.
type Catalog interface {
	// Read returns the catalog. It is data that Spork checked at the start,
	// so the call does no I/O and cannot fail. The caller must not change
	// the lists of the answer.
	Read(ctx context.Context) apitypes.Catalog
}

// handleCatalog answers the catalog. The limits that the catalog package
// checks bound the size of the answer.
func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	service := s.services.Catalog
	if service == nil {
		writeNotAvailable(w, catalogFeature)
		return
	}
	out := service.Read(r.Context())
	if out.Families == nil {
		out.Families = []apitypes.CatalogFamily{}
	}
	WriteJSON(w, http.StatusOK, out)
}
