package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeCatalog answers the catalog route.
type fakeCatalog struct {
	out apitypes.Catalog
}

var _ Catalog = (*fakeCatalog)(nil)

func (f *fakeCatalog) Read(context.Context) apitypes.Catalog { return f.out }

// catalogRoute is the route of the catalog.
const catalogRoute = "/api/v1/catalog"

func TestCatalogWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	got := wantError(t, h.serve(request(http.MethodGet, catalogRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "catalog" {
		t.Errorf("detail = %v, want the feature catalog", got.Detail)
	}
}

func TestCatalogNeedsASession(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Services.Catalog = &fakeCatalog{} })
	wantError(t, h.serve(request(http.MethodGet, catalogRoute)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

func TestCatalogAnswersTheCatalog(t *testing.T) {
	fake := &fakeCatalog{out: apitypes.Catalog{SchemaVersion: 1, Version: 4, Families: []apitypes.CatalogFamily{{
		ID: "heron-7b", Name: "Heron 7B",
		Variants: []apitypes.CatalogVariant{{
			ID: "heron-7b-q4-k-m", Format: "gguf", Quant: "Q4_K_M", Engine: "llamacpp",
			EngineProvenance: apitypes.CatalogProvenance{FieldNote: "FN-51"},
			Measurements:     []apitypes.CatalogMeasurement{},
		}},
	}}}}
	h := newHarness(t, func(o *Options) { o.Services.Catalog = fake })
	rec := h.serve(request(http.MethodGet, catalogRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{`"schema_version":1`, `"version":4`, `"id":"heron-7b"`, `"download":null`, `"good_at_provenance":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer %s holds no %s", body, want)
		}
	}
}

func TestCatalogAnswersAnEmptyListForNoFamily(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Services.Catalog = &fakeCatalog{out: apitypes.Catalog{SchemaVersion: 1, Version: 1}}
	})
	rec := h.serve(request(http.MethodGet, catalogRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"families":[]`) {
		t.Errorf("answer %s, want an empty list of families", rec.Body.String())
	}
}
