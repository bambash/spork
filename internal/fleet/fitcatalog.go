package fleet

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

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
// models disk, because the label treats the files as on the disk.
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
		label, reason, missing := m.listLabel(entry, st, rd, copies)
		out.Models = append(out.Models, apitypes.FitListEntry{Model: entry.Ref.Name, Label: label, Unavailable: missing, Reason: reason})
	}
	out.Basis = basisPtr(rd.basis)
	return out, nil
}

// errCatalogNoFacts is the error of a catalog variant with no download source or
// no memory facts. Such a variant has no fit, and the route leaves it out.
var errCatalogNoFacts = errors.New("the catalog variant has no download source or no memory facts")

// FitCatalogModel returns the verdict of one catalog variant, with the numbers
// behind the label that FitCatalog gives it. The answer holds the variant ID in
// Model. A variant without a download source or without memory facts is an
// error: the caller leaves it out. Like FitCatalog it can search for the copy of
// the engine, and it loads nothing.
func (m *Manager) FitCatalogModel(ctx context.Context, variant apitypes.CatalogVariant) (apitypes.FitAnswer, error) {
	if m.fitCoef == nil {
		return apitypes.FitAnswer{}, errFitOff
	}
	entry, ok := catalogEntry(variant)
	if !ok {
		return apitypes.FitAnswer{}, errCatalogNoFacts
	}
	copies := newCopyCache(m.installs)
	if err := m.findCopy(ctx, copies, entry.Engine); err != nil {
		return apitypes.FitAnswer{}, err
	}
	out, err := m.fitAnswerOf(entry, nil, nil, copies)
	if err != nil {
		return apitypes.FitAnswer{}, err
	}
	// The entry ID has the catalog prefix. The route names the variant.
	out.Model = variant.ID
	return out, nil
}

// findCopy puts the copy of the engine into the cache when none is kept. An
// engine with no usable copy stays without one, and its label is then
// engine_not_checked. The error is only the end of ctx.
//
// The search runs under copySearch: one search at a time, a miss that stands
// for copyMissHold, and a waiter that stops with its context.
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
	for {
		m.copySearch.mu.Lock()
		now := m.clock.Now()
		if at, ok := m.copySearch.missed[id]; ok && missHolds(now, at) {
			m.copySearch.mu.Unlock()
			return nil
		}
		if running := m.copySearch.running; running != nil {
			m.copySearch.mu.Unlock()
			select {
			case <-running:
			case <-ctx.Done():
				return fmt.Errorf("find the copy of the engine %q for the fit: %w", id, ctx.Err())
			}
			// The kept cache holds the miss of the search that ended, so it is
			// read again.
			delete(copies.got, id)
			if _, ok := copies.kept(id); ok {
				return nil
			}
			continue
		}
		done := make(chan struct{})
		m.copySearch.running = done
		m.copySearch.mu.Unlock()
		return m.runCopySearch(ctx, copies, id, done)
	}
}

// copyMissHold is how long a search that found no copy of an engine stands for
// the fit of the catalog. It is short, so an engine that a person installs is
// found soon.
const copyMissHold = 10 * time.Second

// errCopySearchFault is the result of a search for a copy that panicked. The
// log holds the engine ID and the type of the fault, never a value.
var errCopySearchFault = errors.New("the search for the engine copy failed")

// copySearch lets one search for an engine copy run at a time for the fit of
// the catalog, and keeps a search that found none for copyMissHold. The zero
// value is ready to use. Its lock is never held while the installs are called.
type copySearch struct {
	mu sync.Mutex
	// running is closed when the running search ends. It is nil when none runs.
	running chan struct{}
	// missed holds the time of the last search that found no copy, by engine.
	missed map[engine.ID]time.Time
}

// missHolds reports whether a miss at the time at still stands at now. A
// negative age means that the clock stepped back, so the miss does not stand.
func missHolds(now, at time.Time) bool {
	age := now.Sub(at)
	return age >= 0 && age < copyMissHold
}

// copySearchResult is what one search for an engine copy returned.
type copySearchResult struct {
	installation engine.Installation
	capabilities engine.Capabilities
	err          error
}

// runCopySearch runs the search that the caller started, and waits for its
// result or for ctx. The search runs in a goroutine, because the installs may
// wait for a lock that has no context. The caller then stops with ctx, and the
// goroutine ends the search by itself.
func (m *Manager) runCopySearch(ctx context.Context, copies *copyCache, id engine.ID, done chan struct{}) error {
	res := make(chan copySearchResult, 1)
	go m.searchCopy(ctx, id, done, res)
	select {
	case r := <-res:
		switch {
		case r.err == nil:
			copies.got[id] = cachedCopy{Install: Install{Installation: r.installation, Capabilities: r.capabilities}, ok: true}
		case ctx.Err() != nil:
			return fmt.Errorf("find the copy of the engine %q for the fit: %w", id, ctx.Err())
		case !errors.Is(r.err, ErrNotInstalled):
			m.log.WarnContext(ctx, "the copy of an engine could not be read for the fit of the catalog", "engine", id, "error", r.err)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("find the copy of the engine %q for the fit: %w", id, ctx.Err())
	}
}

// searchCopy is the goroutine of one search. It takes a copy that is kept by now,
// and searches only when there is none. It keeps a miss for copyMissHold only
// when the search says that no copy is installed and ctx is still open.
// Then it clears running, closes done and sends the result, in that order, so
// a waiter that wakes sees the miss. The send never blocks: res has room for
// one result. It is the only writer of copySearch while it runs.
//
// The fleet does not wait for this goroutine at Close. After Close it can still
// be inside the call of the installs. Once that call returns, the goroutine
// reads the clock and writes copySearch, and it logs a recovered panic. It
// ends when the installs return.
func (m *Manager) searchCopy(ctx context.Context, id engine.ID, done chan struct{}, res chan<- copySearchResult) {
	var out copySearchResult
	defer func() {
		if r := recover(); r != nil {
			m.log.ErrorContext(ctx, "the search for an engine copy failed", "engine", id, "fault", fmt.Sprintf("%T", r))
			out = copySearchResult{err: errCopySearchFault}
		}
		s := &m.copySearch
		s.mu.Lock()
		now := m.clock.Now()
		if errors.Is(out.err, ErrNotInstalled) && ctx.Err() == nil {
			if s.missed == nil {
				s.missed = make(map[engine.ID]time.Time)
			}
			s.missed[id] = now
		} else {
			delete(s.missed, id)
		}
		s.running = nil
		close(done)
		s.mu.Unlock()
		res <- out
	}()
	// The caller read no kept copy, but a search that ended after that read can
	// have kept one. No other search runs now, so this look is not too early.
	if k, ok := m.installs.(KeptInstalls); ok {
		if in, found := k.Kept(id); found {
			out.installation, out.capabilities = in.Installation, in.Capabilities
			return
		}
	}
	out.installation, out.capabilities, out.err = m.installs.Installation(ctx, id)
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
