package fleet

import (
	"context"
	"errors"
	"fmt"

	"spork/internal/engine"
)

// ModelSettings holds the launch settings of the engine of one model, as
// the copy of the engine on the machine offers them.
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
	// Schema holds the settings that the copy accepts, in the order of the
	// adapter.
	Schema engine.Schema
}

// Settings returns the launch settings of the engine of a model. It finds
// the copy of the engine as Start does, so the first call for an engine can
// take as long as the search for that copy. It starts nothing.
//
// For an ID that the model source does not know it fails with the code
// model_not_found. For an engine with no adapter or no copy it fails with
// the code engine_unknown, as Start does.
func (m *Manager) Settings(ctx context.Context, modelID string) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	return ModelSettings{
		Model:         found.model.Ref.ID,
		Engine:        found.model.Engine,
		EngineName:    found.adapter.Name(),
		ContextLength: found.model.Ref.ContextLength,
		Schema:        found.adapter.Schema(found.capabilities),
	}, nil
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
