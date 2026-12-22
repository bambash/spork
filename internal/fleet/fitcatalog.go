package fleet

import (
	"context"
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
)

// catalogIDPrefix starts the ID that a catalog variant has inside a fit check.
// No library model has such an ID, so a variant never takes the saved settings
// of a model.
const catalogIDPrefix = "catalog:"

// FitCatalog returns one label for each variant that has a download source and
// memory facts, in the order given. Model holds the variant ID. The label is
// the one that the model gets in FitList when its files are on the disk and no
// settings are saved. The caller compares the size with the free space of the
// models disk, because the reading holds the disk of the home folder.
//
// For an engine with no kept copy it finds the copy as Settings does, so the
// first call can take as long as that search. A new machine has no library
// model whose settings read would find the copy. It loads nothing.
func (m *Manager) FitCatalog(ctx context.Context, variants []apitypes.CatalogVariant) (apitypes.FitListResponse, error) {
	if m.fitCoef == nil {
		return apitypes.FitListResponse{}, errFitOff
	}
	out := apitypes.FitListResponse{Models: []apitypes.FitListEntry{}}
	entries := []ModelEntry{}
	for _, v := range variants {
		entry, ok := catalogEntry(v)
		if !ok {
			continue
		}
		if len(entries) == fitListLimit {
			out.Truncated = true
			break
		}
		entries = append(entries, entry)
	}
	copies := newCopyCache(m.installs)
	for _, entry := range entries {
		if err := m.findCopy(ctx, copies, entry.Engine); err != nil {
			return apitypes.FitListResponse{}, err
		}
	}
	// The state is read after the search, which can take long.
	m.mu.Lock()
	st := m.fitStateLocked()
	m.mu.Unlock()
	rd := m.fitReadingOf(st)
	for _, entry := range entries {
		label, reason := m.listLabel(entry, st, rd, copies)
		out.Models = append(out.Models, apitypes.FitListEntry{Model: entry.Ref.Name, Label: label, Unavailable: reason})
	}
	out.Basis = basisPtr(rd.basis)
	return out, nil
}

// findCopy puts the copy of the engine into the cache when none is kept. An
// engine with no usable copy stays without one, and its label is then
// engine_not_checked. The error is only the end of ctx.
func (m *Manager) findCopy(ctx context.Context, copies *copyCache, id engine.ID) error {
	if _, ok := fitEngineOf(id); !ok {
		return nil
	}
	if _, ok := m.adapterOf(id); !ok {
		return nil
	}
	if m.installs == nil {
		return nil
	}
	if _, asked := copies.got[id]; asked {
		return nil
	}
	if _, ok := copies.kept(id); ok {
		return nil
	}
	installation, capabilities, err := m.installs.Installation(ctx, id)
	switch {
	case err == nil:
		copies.got[id] = cachedCopy{Install: Install{Installation: installation, Capabilities: capabilities}, ok: true}
	case ctx.Err() != nil:
		return fmt.Errorf("find the copy of the engine %q for the fit: %w", id, ctx.Err())
	case !errors.Is(err, ErrNotInstalled):
		m.log.WarnContext(ctx, "the copy of an engine could not be read for the fit of the catalog", "engine", id, "error", err)
	}
	return nil
}

// catalogEntry returns a variant as the library would list it after its
// download, and false for one without a source or without memory facts.
func catalogEntry(v apitypes.CatalogVariant) (ModelEntry, bool) {
	if v.Download == nil || v.Memory == nil {
		return ModelEntry{}, false
	}
	return ModelEntry{
		Engine: engine.ID(v.Engine),
		Ref: engine.ModelRef{
			ID: catalogIDPrefix + v.ID, Name: v.ID,
			Format: engine.Format(v.Format), ContextLength: int(v.Memory.ContextTokens),
		},
		SizeBytes: v.Download.SizeBytes,
		Fit: fit.Model{
			Format: v.Format, SizeBytes: v.Download.SizeBytes, OnDisk: true, Quant: v.Quant,
			ContextTokens: v.Memory.ContextTokens,
			Geometry: fit.Geometry{
				Layers: v.Memory.Layers, KVLayers: v.Memory.KVLayers, KVHeads: v.Memory.KVHeads,
				KeyDim: v.Memory.KeyDim, ValueDim: v.Memory.ValueDim, LatentDim: v.Memory.LatentDim,
			},
		},
	}, true
}
