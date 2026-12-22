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

// catalogFitRoute is the route of the fit labels of the catalog.
const catalogFitRoute = "/api/v1/catalog/fit"

// TestCatalogFitRoute checks that the variants of every family reach the fit
// service in the order of the catalog, and that the answer is sent.
func TestCatalogFitRoute(t *testing.T) {
	h, stub := newFitHarness(t)
	h.srv.services.Catalog = &fakeCatalog{out: apitypes.Catalog{SchemaVersion: 1, Version: 1, Families: []apitypes.CatalogFamily{
		{ID: "heron-7b", Variants: []apitypes.CatalogVariant{{ID: "heron-7b-q4"}, {ID: "heron-7b-q8"}}},
		{ID: "crane-3b", Variants: []apitypes.CatalogVariant{{ID: "crane-3b-q4"}}},
	}}}
	label := apitypes.FitLabelFits
	stub.catalogList = apitypes.FitListResponse{Models: []apitypes.FitListEntry{{Model: "heron-7b-q4", Label: &label}}}
	rec := h.serve(request(http.MethodGet, catalogFitRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if len(stub.catalogCalls) != 1 {
		t.Fatalf("FitCatalog calls = %d, want 1", len(stub.catalogCalls))
	}
	var ids []string
	for _, v := range stub.catalogCalls[0] {
		ids = append(ids, v.ID)
	}
	if strings.Join(ids, ",") != "heron-7b-q4,heron-7b-q8,crane-3b-q4" {
		t.Errorf("variants = %v, want the order of the catalog", ids)
	}
	if !strings.Contains(rec.Body.String(), `"model":"heron-7b-q4","label":"fits"`) {
		t.Errorf("answer %s holds no label of the variant", rec.Body.String())
	}
}

func TestCatalogFitWithoutAService(t *testing.T) {
	h := newHarness(t)
	got := wantError(t, h.serve(request(http.MethodGet, catalogFitRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "catalog" {
		t.Errorf("detail = %v, want the feature catalog", got.Detail)
	}

	h, _ = newFitHarness(t)
	got = wantError(t, h.serve(request(http.MethodGet, catalogFitRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "catalog" {
		t.Errorf("detail = %v, want the feature catalog", got.Detail)
	}

	h = newHarness(t, func(o *Options) { o.Services.Catalog = &fakeCatalog{} })
	got = wantError(t, h.serve(request(http.MethodGet, catalogFitRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "fit" {
		t.Errorf("detail = %v, want the feature fit", got.Detail)
	}
}

func TestCatalogFitNeedsASignIn(t *testing.T) {
	h, stub := newFitHarness(t)
	h.srv.services.Catalog = &fakeCatalog{}
	wantError(t, h.serve(request(http.MethodGet, catalogFitRoute)), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(stub.catalogCalls) != 0 {
		t.Errorf("the service was called without a sign-in: %d calls", len(stub.catalogCalls))
	}
}

// TestCatalogFitNeverNull checks that the list of the answer is an empty list
// when the service gives none.
func TestCatalogFitNeverNull(t *testing.T) {
	h, _ := newFitHarness(t)
	h.srv.services.Catalog = &fakeCatalog{}
	rec := h.serve(request(http.MethodGet, catalogFitRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"models":[]`) {
		t.Errorf("answer %s, want an empty list of models", rec.Body.String())
	}
}
