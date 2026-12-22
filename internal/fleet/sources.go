package fleet

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
)

// ModelEntry is one model that the fleet can serve, or a file of the kind
// KindOther that no engine serves.
type ModelEntry struct {
	// Engine is the engine that serves the model. It is empty only for the
	// kind KindOther.
	Engine engine.ID
	// Ref is the model as a launch request takes it. Ref.ID names the model
	// in a StartRequest, and Ref.Name is the name that the engine serves.
	Ref engine.ModelRef
	// Title is the name that people read.
	Title string
	// SizeBytes is the size of the model on the disk.
	SizeBytes int64
	// Stamp changes when the files of the model change: the model source
	// builds it from the size and the change time of the files that it
	// reads, so it costs no extra look at the disk. It is empty when the
	// source does not know them. The fleet compares it to tell that a load
	// that failed would read the same files again.
	Stamp string
	// Demo says that the model is a pretend model of the fake engine.
	Demo bool
	// Fit holds the facts of the model that the fit model needs. The source
	// fills it from what it read when it found the model, so a fit check
	// reads no model file. A fact that the source did not find is zero,
	// which the fit model reads as unknown.
	Fit fit.Model
	// Kind says what the model is for. The zero value is an ordinary model.
	// Test a draft with Kind.IsDraft, never with Kind == KindModel.
	Kind ModelKind
	// GeneralType is the general.type that a GGUF file of the kind KindOther
	// states, cleaned for people. It is empty for every other kind.
	GeneralType string
	// Architecture is the architecture that the model file states, or empty
	// when it states none or one that engine.ValidArchitecture refuses.
	Architecture string
}

// ModelKind says what a library model is for.
type ModelKind string

const (
	// KindModel is a model that the fleet can serve. The zero value of
	// ModelKind means the same.
	KindModel ModelKind = "model"
	// KindDraft is a draft model for speculative decoding. It runs only
	// beside another model, so a draft is never loaded alone.
	KindDraft ModelKind = "draft"
	// KindOther is a GGUF file whose general.type Spork does not know. The
	// library shows it so that it can be deleted. No engine is given it.
	KindOther ModelKind = "other"
)

// IsDraft reports whether the kind is KindDraft. Every other value except
// KindOther, the zero value included, is an ordinary model.
func (k ModelKind) IsDraft() bool {
	return k == KindDraft
}

// IsOther reports whether the kind is KindOther.
func (k ModelKind) IsOther() bool {
	return k == KindOther
}

// ModelSource is where the fleet finds the models that it can serve.
type ModelSource interface {
	// List returns the models in the order to show them.
	List(ctx context.Context) ([]ModelEntry, error)
	// Resolve returns the model with the given ID. For an ID that the
	// source does not know, the error wraps ErrModelNotFound.
	Resolve(ctx context.Context, id string) (ModelEntry, error)
}

// FullSource is a ModelSource that also holds files that no engine can
// serve. List and Resolve leave those files out, so a caller that wants a
// model to serve never gets one. ListAll is for the list that people see.
type FullSource interface {
	ModelSource
	// ListAll returns the models and the files of the kind KindOther, in the
	// order to show them.
	ListAll(ctx context.Context) ([]ModelEntry, error)
}

// StaticModels is a ModelSource that holds a fixed list in memory. The
// daemon fills it with the pretend models of the fake engine in demo mode.
type StaticModels struct {
	entries []ModelEntry
}

// NewStaticModels returns a source that holds the entries, in the order
// given. It fails when an entry has no ID, when an entry of a kind other than
// KindOther has no engine, and when two entries have the same ID. An entry of
// the kind KindOther names no engine. No entries give an empty source.
func NewStaticModels(entries []ModelEntry) (*StaticModels, error) {
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		switch {
		case e.Ref.ID == "":
			return nil, errors.New("build the list of models: a model has no ID")
		case e.Engine == "" && !e.Kind.IsOther():
			return nil, fmt.Errorf("build the list of models: the model %q names no engine", e.Ref.ID)
		case seen[e.Ref.ID]:
			return nil, fmt.Errorf("build the list of models: the ID %q is used twice", e.Ref.ID)
		}
		seen[e.Ref.ID] = true
	}
	return &StaticModels{entries: cloneEntries(entries)}, nil
}

// List returns the models in the order that NewStaticModels got.
func (s *StaticModels) List(context.Context) ([]ModelEntry, error) {
	return cloneEntries(s.entries), nil
}

// Resolve returns the model with the given ID.
func (s *StaticModels) Resolve(_ context.Context, id string) (ModelEntry, error) {
	for _, e := range s.entries {
		if e.Ref.ID == id {
			return cloneEntry(e), nil
		}
	}
	return ModelEntry{}, fmt.Errorf("resolve the model %q: %w", id, ErrModelNotFound)
}

// cloneEntries returns a copy that shares no list with the entries, so a
// caller cannot change the source.
func cloneEntries(entries []ModelEntry) []ModelEntry {
	out := make([]ModelEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, cloneEntry(e))
	}
	return out
}

func cloneEntry(e ModelEntry) ModelEntry {
	e.Ref.Extra = slices.Clone(e.Ref.Extra)
	return e
}

// Installs is where the fleet finds the copy of an engine to start. The
// fleet itself never looks into a folder.
type Installs interface {
	// Installation returns the copy of the engine to start, and what that
	// copy can do. For an engine with no copy, the error wraps
	// ErrNotInstalled.
	Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error)
}

// KeptInstalls is an Installs that also says which copy it has already
// found. The fit route uses it, because it may read no copy that a search
// would have to find. Kept never searches and never runs a program. It
// reports false for an engine whose copy is not kept.
type KeptInstalls interface {
	Kept(id engine.ID) (Install, bool)
}

// LikelyInstalls is an Installs that can also name the copy that the next
// start takes when no copy is kept. It searches nothing and runs nothing. It
// reports false when it cannot be sure.
type LikelyInstalls interface {
	Likely(id engine.ID) (engine.Installation, bool)
}

// Install is one copy of an engine, with what it can do.
type Install struct {
	// Installation is the copy.
	Installation engine.Installation
	// Capabilities is what the adapter read from the copy.
	Capabilities engine.Capabilities
}

// StaticInstalls is an Installs that holds a fixed list in memory: one copy
// for each engine. The daemon fills it with the built-in copy of the fake
// engine in demo mode.
type StaticInstalls struct {
	byEngine map[engine.ID]Install
}

// NewStaticInstalls returns an Installs that holds the copies. It fails when
// a copy names no engine, and when two copies belong to the same engine.
func NewStaticInstalls(installs ...Install) (*StaticInstalls, error) {
	s := &StaticInstalls{byEngine: make(map[engine.ID]Install, len(installs))}
	for _, in := range installs {
		id := in.Installation.Engine
		if id == "" {
			return nil, errors.New("build the list of engine copies: a copy names no engine")
		}
		if _, ok := s.byEngine[id]; ok {
			return nil, fmt.Errorf("build the list of engine copies: the engine %q has two copies", id)
		}
		s.byEngine[id] = in
	}
	return s, nil
}

// Kept returns the copy of the engine, when the list holds one.
func (s *StaticInstalls) Kept(id engine.ID) (Install, bool) {
	in, ok := s.byEngine[id]
	return in, ok
}

// Installation returns the copy of the engine.
func (s *StaticInstalls) Installation(_ context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	in, ok := s.byEngine[id]
	if !ok {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: %w", id, ErrNotInstalled)
	}
	return in.Installation, in.Capabilities, nil
}
