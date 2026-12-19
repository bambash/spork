package engine

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Registry holds the adapters of one daemon, by engine ID. It is a value
// that the daemon builds and passes on. There is no global registry, so a
// test builds its own with the fake engine alone.
//
// The zero Registry is empty and ready for use.
type Registry struct {
	mu      sync.RWMutex
	engines map[ID]Engine
	order   []ID
}

// NewRegistry returns a registry that holds the adapters, in the order
// given. It fails when two adapters have the same ID.
func NewRegistry(engines ...Engine) (*Registry, error) {
	r := &Registry{}
	for _, e := range engines {
		if err := r.Register(e); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Register adds an adapter. It fails when an adapter with the same ID is
// already there, because the second one would never be used.
func (r *Registry) Register(e Engine) error {
	if e == nil {
		return errors.New("register an engine: the adapter is nil")
	}
	id := e.ID()
	if id == "" {
		return errors.New("register an engine: the adapter has no ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.engines[id]; ok {
		return fmt.Errorf("register an engine: %q is registered twice", id)
	}
	if r.engines == nil {
		r.engines = make(map[ID]Engine)
	}
	r.engines[id] = e
	r.order = append(r.order, id)
	return nil
}

// Get returns the adapter of an engine. An ID with no adapter gives an error
// with the code CodeEngineUnknown.
func (r *Registry) Get(id ID) (Engine, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.engines[id]
	if !ok {
		return nil, NewError(CodeEngineUnknown, "", "no engine is registered with the ID %q", id)
	}
	return e, nil
}

// All returns the adapters in the order they were registered.
func (r *Registry) All() []Engine {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Engine, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.engines[id])
	}
	return out
}

// ForFormat returns the adapters that can serve a model format, in the order
// they were registered.
func (r *Registry) ForFormat(f Format) []Engine {
	var out []Engine
	for _, e := range r.All() {
		if slices.Contains(e.Formats(), f) {
			out = append(out, e)
		}
	}
	return out
}
