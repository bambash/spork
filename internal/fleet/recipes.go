package fleet

import (
	"context"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/modelname"
	"github.com/bambash/spork/internal/recipe"
)

// SavedRecipe is one named set of launch settings of a model.
type SavedRecipe struct {
	// Name is the name of the recipe. A request names it after a colon.
	Name string
	// Options are the launch settings of the recipe, by option name.
	Options engine.Options
}

// SaveRecipe checks the name and the options, and saves them as the recipe
// of the model with that name. A recipe with the same name is replaced. A
// new recipe past the limit of a model fails. The options are checked as
// SaveSettings checks them, and a recipe needs at least one. It returns the
// settings of the model after the save.
//
// A name that is not a recipe name fails with the code recipe_invalid and
// the field "name", and nothing is checked further. The errors of the model
// and the engine are those of Settings. Nothing changes on a failure.
func (m *Manager) SaveRecipe(ctx context.Context, modelID, name string, options map[string]any) (ModelSettings, error) {
	if err := modelname.CheckRecipe(name); err != nil {
		return ModelSettings{}, errRecipeName()
	}
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	if found.model.Kind.IsDraft() {
		return ModelSettings{}, errModelIsDraft(modelID)
	}
	parsed, err := engine.OptionsFrom(options)
	if err != nil {
		return ModelSettings{}, errSettingsInvalid(err)
	}
	if len(parsed) == 0 {
		return ModelSettings{}, errRecipeNoOptions()
	}
	if err := checkLimits(parsed); err != nil {
		return ModelSettings{}, errSettingsOverLimits(err)
	}
	if err := found.adapter.Schema(found.capabilities).Validate(parsed); err != nil {
		return ModelSettings{}, errSettingsInvalid(err)
	}
	if err := m.saved.setRecipe(found.model.Ref.ID, name, parsed); err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// DeleteRecipe removes the recipe of the model with that name, and returns
// the settings of the model after that. A model with no such recipe fails
// with the code recipe_not_found, and nothing changes. The saved launch
// settings of the model do not change. Its errors are those of Settings,
// and a failed write of the file.
func (m *Manager) DeleteRecipe(ctx context.Context, modelID, name string) (ModelSettings, error) {
	found, err := m.resolve(ctx, modelID)
	if err != nil {
		return ModelSettings{}, err
	}
	if err := m.saved.deleteRecipe(found.model.Ref.ID, name); err != nil {
		return ModelSettings{}, err
	}
	return m.settingsOf(ctx, found), nil
}

// recipeOptions returns a copy of the launch settings of the named recipe of
// the model. An empty name gives nil and no error: the request names no
// recipe. A name that the model has no recipe for fails with the code
// recipe_not_found, and an unread settings file with its own error. Nothing
// starts or stops on a failure.
func (m *Manager) recipeOptions(modelID, name string) (engine.Options, error) {
	if name == "" {
		return nil, nil
	}
	if err := m.saved.known(); err != nil {
		return nil, err
	}
	options, ok := m.saved.recipe(modelID, name)
	if !ok {
		return nil, errRecipeNotFound(modelID, name)
	}
	return options, nil
}

// launchFor returns the launch settings that a load on demand of the found
// model sends when it names the recipe name, or no recipe for an empty name.
// It is the choice of a start with no options: the recipe, else the saved
// settings, else the proposal (see launchChoice). A check of a mark uses it,
// so the mark compares what the failed load sent.
func (m *Manager) launchFor(ctx context.Context, found launchTarget, schema engine.Schema, name string) (LaunchOptions, error) {
	named, err := m.recipeOptions(found.model.Ref.ID, name)
	if err != nil {
		return LaunchOptions{}, err
	}
	saved := m.saved.get(found.model.Ref.ID)
	var proposed []recipe.Proposal
	if len(named) == 0 {
		proposed = m.startProposals(ctx, found, schema, saved)
	}
	return launchChoice(nil, named, saved, proposed, schema, found.model.Ref.ContextLength), nil
}

// HasRecipe reports whether the model has a recipe with the name. It reads
// memory only. The error is a *store.NotReadError while the settings file
// cannot be read, so the answer is not known.
func (m *Manager) HasRecipe(modelID, name string) (bool, error) {
	if err := m.saved.known(); err != nil {
		return false, err
	}
	_, ok := m.saved.recipe(modelID, name)
	return ok, nil
}

// recipeNames returns the names of the recipes of the model, sorted. It
// returns nil when the settings cannot be read or the model has none.
func (m *Manager) recipeNames(modelID string) []string {
	if m.saved.known() != nil {
		return nil
	}
	var names []string
	for _, r := range m.saved.recipes(modelID) {
		names = append(names, r.Name)
	}
	return names
}
