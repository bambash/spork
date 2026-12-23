package fleet

import (
	"context"
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/engine"
)

// ModelSettings holds the launch settings of the engine of one model, as
// the copy of the engine on the machine offers them, with the settings that
// were saved for the model.
type ModelSettings struct {
	// Model is the ID of the model.
	Model string
	// Engine is the ID of the engine that serves the model.
	Engine engine.ID
	// EngineName is the name of the engine that people read.
	EngineName string
	// ContextLength is the context length that the model states, in tokens,
	// or 0 when it is not known.
	ContextLength int
	// ContextDefault is the context length that a start gets when its
	// settings name none: the full context of the model, on an engine whose
	// cache grows with the conversation. It is 0 when the engine decides.
	ContextDefault int
	// Schema holds the settings that the copy accepts, in the order of the
	// adapter.
	Schema engine.Schema
	// Saved holds the settings that were saved for the model, as they were
	// saved, also a value that the engine no longer takes. It is nil when
	// none are saved.
	Saved engine.Options
	// Effective is what a start that names no settings sends now, with
	// where each value comes from. Its LeftOut names the saved values that
	// the engine no longer takes.
	Effective LaunchOptions
	// Proposal is what Spork proposes for the launch settings of the model
	// on this machine, with the choice of the owner about it.
	Proposal Proposal
	// SavedUnread is the *store.NotReadError when the saved launch settings
	// cannot be read. Saved and Effective then show what is in memory, and
	// a start of any model is refused until the file can be read.
	SavedUnread error
	// Recipes are the named sets of launch settings that were saved for the
	// model, sorted by name. It is nil when the model has none.
	Recipes []SavedRecipe
}

// Settings returns the launch settings of the engine of a model, with the
// saved settings of the model and what a start with no settings sends now.
// It finds the copy of the engine as Start does, so the first call for an
// engine can take as long as the search for that copy. For a model of an
// engine that a rule of package recipe covers, it also reads the machine
// profile. It starts nothing.
//
// For an ID that the model source does not know it fails with the code
// model_not_found. For an engine with no adapter or no copy it fails with
// the code engine_unknown, as Start does.
func (m *Manager) Settings(ctx context.Context, modelID string) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// SaveSettings checks the options against the settings of the engine of
// the model and saves them as the launch settings of the model. A start
// that names no settings uses them. No options clear them. It returns the
// settings of the model after the save.
//
// Options over the limits of a start fail with the code invalid_request. A
// key that the engine does not take, or a value that does not fit its
// setting, fails with the code option_value_invalid and the key. Nothing
// changes then. The errors of the model and the engine are those of
// Settings.
func (m *Manager) SaveSettings(ctx context.Context, modelID string, options map[string]any) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	parsed, err := engine.OptionsFrom(options)
	if err != nil {
		return ModelSettings{}, errSettingsInvalid(err)
	}
	if err := checkLimits(parsed); err != nil {
		return ModelSettings{}, errSettingsOverLimits(err)
	}
	if err := found.adapter.Schema(found.capabilities).Validate(parsed); err != nil {
		return ModelSettings{}, errSettingsInvalid(err)
	}
	if err := m.saved.set(found.model.Ref.ID, parsed); err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// ClearSettings removes the saved launch settings of the model, and the
// choice of the owner about the proposal, and returns the settings of the
// model after that. The recipes of the model stay. Its errors are those of
// Settings, and a failed write of the file.
func (m *Manager) ClearSettings(ctx context.Context, modelID string) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	if err := m.saved.set(found.model.Ref.ID, nil); err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// IgnoreProposal records whether the owner ignores the launch settings that
// Spork proposes for the model, and returns the settings of the model after
// that. While the owner ignores them, a start that names no settings sends
// no proposed value. The saved settings do not change. ClearSettings
// forgets the choice. Its errors are those of Settings, and a failed write
// of the file.
func (m *Manager) IgnoreProposal(ctx context.Context, modelID string, ignored bool) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	if err := m.saved.setIgnored(found.model.Ref.ID, ignored); err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// settingsOf returns the settings of a model that resolve found.
func (m *Manager) settingsOf(ctx context.Context, found launchTarget) ModelSettings {
	schema := found.adapter.Schema(found.capabilities)
	unread := m.saved.known()
	saved := m.saved.get(found.model.Ref.ID)
	proposal := m.proposalOf(ctx, found, schema, saved)
	contextDefault := 0
	if _, value, ok := fullContext(schema, found.model.Ref.ContextLength); ok {
		if n, isInt := value.AsInt(); isInt {
			contextDefault = int(n)
		}
	}
	return ModelSettings{
		Model:          found.model.Ref.ID,
		Engine:         found.model.Engine,
		EngineName:     found.adapter.Name(),
		ContextLength:  found.model.Ref.ContextLength,
		ContextDefault: contextDefault,
		Schema:         schema,
		Saved:          saved,
		Effective:      launchOptions(nil, saved, proposal.applied(), schema, found.model.Ref.ContextLength),
		Proposal:       proposal,
		SavedUnread:    unread,
		Recipes:        m.saved.recipes(found.model.Ref.ID),
	}
}

// launchTarget is what a start needs before it takes its place: the model,
// the adapter of its engine, and the copy of the engine with what that copy
// can do.
type launchTarget struct {
	model        ModelEntry
	adapter      engine.Engine
	installation engine.Installation
	capabilities engine.Capabilities
}

// resolve finds the model, the adapter of its engine and the copy of the
// engine. Its errors are the errors of Start for these steps.
func (m *Manager) resolve(ctx context.Context, modelID string) (launchTarget, error) {
	model, err := m.models.Resolve(ctx, modelID)
	switch {
	case errors.Is(err, ErrModelNotFound):
		return launchTarget{}, errModelNotFound(modelID, err)
	case err != nil:
		return launchTarget{}, fmt.Errorf("resolve the model: %w", err)
	}
	adapter, err := m.engines.Get(model.Engine)
	if err != nil {
		return launchTarget{}, errEngineUnknown(model.Engine, err)
	}
	installation, capabilities, err := m.installs.Installation(ctx, model.Engine)
	switch {
	case errors.Is(err, ErrNotInstalled):
		return launchTarget{}, errEngineUnknown(model.Engine, err)
	case err != nil:
		return launchTarget{}, fmt.Errorf("find the copy of the engine %q: %w", model.Engine, err)
	}
	return launchTarget{model: model, adapter: adapter, installation: installation, capabilities: capabilities}, nil
}

// changedSettings returns the options of a start whose value differs from
// the default of its setting, as plain values for the wire. An option that
// the schema does not know has no default, so it counts as changed. The
// result is never nil.
func changedSettings(schema engine.Schema, options engine.Options) map[string]any {
	out := make(map[string]any, len(options))
	for key, value := range options {
		if st, ok := schema.Lookup(key); ok && isDefault(st, value) {
			continue
		}
		out[key] = value.Any()
	}
	return out
}

// isDefault reports whether the value is the one that the engine uses when
// the option is left out. A switch with no default is off by default.
func isDefault(st engine.Setting, value engine.Value) bool {
	if st.Default.IsZero() {
		on, isBool := value.AsBool()
		return st.Type == engine.TypeBool && isBool && !on
	}
	return value == st.Default
}

// shownCommand returns the command line of a plan for people: the program
// and its arguments, with every secret of the plan masked by
// engine.CommandLine. No argument holds the key, because engine.CheckPlan
// refuses such a plan before every start. The key is masked once more all
// the same, so a defect in an adapter cannot put it into a snapshot.
func shownCommand(plan engine.LaunchPlan, key engine.Secret) string {
	return maskText(key, engine.CommandLine(plan))
}
