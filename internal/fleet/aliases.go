package fleet

import (
	"context"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/modelname"
)

// nameEntries returns the names of the models for package modelname, in the
// order of entries. The short name is the one that the owner set.
func (m *Manager) nameEntries(entries []ModelEntry) []modelname.Entry {
	out := make([]modelname.Entry, 0, len(entries))
	for _, e := range entries {
		out = append(out, modelname.Entry{
			ID:     e.Ref.ID,
			Served: e.Ref.Name,
			Alias:  m.facts.get(e.Ref.ID).Alias,
			Draft:  e.Kind.IsDraft(),
		})
	}
	return out
}

// checkAlias returns the refusal for a short name that the model would take:
// a draft takes none, and no other model can have the name.
func (m *Manager) checkAlias(ctx context.Context, entry ModelEntry, alias string) error {
	if entry.Kind.IsDraft() {
		return errFactInvalid(apitypes.FactFieldAlias, "A draft model takes no short name.")
	}
	entries, err := m.models.List(ctx)
	if err != nil {
		return fmt.Errorf("list the models: %w", err)
	}
	i := modelname.Taken(m.nameEntries(entries), entry.Ref.ID, alias)
	if i < 0 {
		return nil
	}
	return errFactInvalid(apitypes.FactFieldAlias,
		"Another model has this name: "+entries[i].Ref.ID+". Choose another short name.")
}

// AliasOwners returns the IDs of every model whose facts hold the short name
// name, in order. It reads memory only. The error is a *store.NotReadError
// while the facts cannot be read. A model can be gone from the model source,
// so the gateway checks which of the IDs are listed.
func (m *Manager) AliasOwners(name string) ([]string, error) {
	if err := m.facts.known(); err != nil {
		return nil, err
	}
	return m.facts.aliasOwners(name), nil
}
