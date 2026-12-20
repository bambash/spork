package fleet

import (
	"context"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/recipe"
)

// Proposal is what Spork proposes for the launch settings of a model on
// this machine, with the choice of the owner about it.
type Proposal struct {
	// Result is the answer of the rules: the status, the reason and the
	// proposed values.
	recipe.Result
	// Ignored says that the owner ignores the proposal for the model.
	Ignored bool
	// Applies says that a start that names no settings sends the proposed
	// values now: Spork proposes values, the owner does not ignore them,
	// and no settings are saved for the model.
	Applies bool
}

// applied returns the proposed values that a start that names no settings
// sends, or nil when it sends none.
func (p Proposal) applied() []recipe.Proposal {
	if !p.Applies {
		return nil
	}
	return p.Proposals
}

// proposalOf returns what Spork proposes for a model that resolve found.
// schema is the schema of its copy and saved holds its saved settings. It
// reads the machine profile only for an engine that a rule covers. A
// profile that cannot be read gives the status machine_unknown.
func (m *Manager) proposalOf(ctx context.Context, found launchTarget, schema engine.Schema, saved engine.Options) Proposal {
	in := recipe.Input{
		Engine:    found.model.Engine,
		Model:     found.model.Ref,
		SizeBytes: found.model.SizeBytes,
		Schema:    schema,
		Saved:     saved,
	}
	if m.readMachine != nil && m.recipes.Covers(found.model.Engine) {
		profile, err := m.readMachine(ctx)
		if err != nil {
			m.log.DebugContext(ctx, "the fleet could not read the machine profile, so it proposes no launch settings",
				"model", found.model.Ref.ID, "error", err.Error())
		} else {
			in.Machine = &profile
		}
	}
	result := m.recipes.Propose(in)
	ignored := m.saved.proposalIgnored(found.model.Ref.ID)
	return Proposal{
		Result:  result,
		Ignored: ignored,
		Applies: result.Status == apitypes.ProposalProposed && !ignored && len(saved) == 0,
	}
}

// startProposals returns the proposed values that a start that names no
// settings sends. A model with saved settings, or whose proposal the owner
// ignores, gets none, and the fleet does not read the machine profile for
// it.
func (m *Manager) startProposals(ctx context.Context, found launchTarget, schema engine.Schema, saved engine.Options) []recipe.Proposal {
	if len(saved) > 0 || m.saved.proposalIgnored(found.model.Ref.ID) {
		return nil
	}
	return m.proposalOf(ctx, found, schema, saved).applied()
}
