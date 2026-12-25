package fleet

import (
	"context"
	"fmt"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// unsupported is the finding that a copy does not know an architecture.
type unsupported struct {
	engineID      engine.ID
	engineName    string
	engineVersion string
	architecture  string
}

// cause says why the copy cannot load the model. The architecture is a name
// that engine.ValidArchitecture accepted, so it holds no control character and
// no quote.
func (u *unsupported) cause() string {
	if u.engineVersion == "" {
		return fmt.Sprintf("This copy of %s does not know the model architecture %q, so it cannot load this model.", u.engineName, u.architecture)
	}
	return fmt.Sprintf("%s %s does not know the model architecture %q, so it cannot load this model.", u.engineName, u.engineVersion, u.architecture)
}

// nextStep says what the owner does next.
func (u *unsupported) nextStep() string {
	return fmt.Sprintf("Update %s on the Engines tab of the Models page, or choose another model.", u.engineName)
}

// message is the cause and the next step, for people.
func (u *unsupported) message() string {
	return u.cause() + " " + u.nextStep()
}

// wire returns the mark of a model for the model list.
func (u *unsupported) wire() *apitypes.ModelUnsupported {
	return &apitypes.ModelUnsupported{
		Code:          apitypes.CodeModelNotSupported,
		Message:       u.message(),
		EngineVersion: u.engineVersion,
	}
}

// advice returns the advice of a refused start, with the action that opens
// the Engines tab.
func (u *unsupported) advice() *apitypes.FailureAdvice {
	return &apitypes.FailureAdvice{
		Code:          "model_not_supported",
		Certain:       true,
		Cause:         u.cause(),
		NextStep:      u.nextStep(),
		Action:        apitypes.AdviceActionEngines,
		HarmlessLines: []int{},
	}
}

// errModelNotSupported is the error of a start of a model whose architecture
// the engine copy does not know. The start stops nothing.
func errModelNotSupported(modelID string, u *unsupported) *Error {
	return &Error{
		Code:    apitypes.CodeModelNotSupported,
		Message: u.message(),
		Detail: map[string]any{
			"model":          modelID,
			"engine":         string(u.engineID),
			"engine_version": u.engineVersion,
			"architecture":   u.architecture,
			"advice":         u.advice(),
		},
	}
}

// unsupportedLoadClass is the failure class of a load on demand that the
// engine copy cannot run. The class is not an engine exit class: Spork
// refused the load before any process started.
const unsupportedLoadClass = "model_not_supported"

// unsupportedLoadError is the error of a load on demand of a model whose
// architecture the kept copy does not know. The reason holds no text of the
// model file, because a client of the gateway reads it. Nothing was started
// or stopped, so the error is marked.
func unsupportedLoadError(modelID string, now time.Time) *LoadError {
	return &LoadError{
		Model:    modelID,
		Class:    unsupportedLoadClass,
		Code:     apitypes.CodeModelNotSupported,
		Reason:   "The installed engine does not know the architecture of this model.",
		FailedAt: now.UTC(),
		Marked:   true,
	}
}

// checkSupport returns the finding when the copy that the start takes does
// not know the architecture of the model. It returns nil when the copy knows
// it, and when the fleet cannot tell.
func (m *Manager) checkSupport(ctx context.Context, found launchTarget) *unsupported {
	return m.unsupportedOf(ctx, found.model, found.adapter, found.installation)
}

// unsupportedOf returns the finding for one model and one copy, or nil. A
// draft and a file of the kind KindOther are never checked.
func (m *Manager) unsupportedOf(ctx context.Context, model ModelEntry, adapter engine.Engine, inst engine.Installation) *unsupported {
	if model.Kind.IsDraft() || model.Kind.IsOther() || model.Architecture == "" {
		return nil
	}
	missing, known := m.archs.Missing(ctx, adapter, inst, []string{model.Architecture})
	if !known || len(missing) == 0 {
		return nil
	}
	return &unsupported{
		engineID:      model.Engine,
		engineName:    adapter.Name(),
		engineVersion: inst.Version,
		architecture:  model.Architecture,
	}
}

// unsupportedAmong returns the finding of each model of the list, by model
// ID. It asks once for each engine, for the copy that shownCopy names. A
// model without a finding is not in the result.
func (m *Manager) unsupportedAmong(ctx context.Context, entries []ModelEntry) map[string]*unsupported {
	out := make(map[string]*unsupported)
	byEngine := make(map[engine.ID][]ModelEntry)
	var engines []engine.ID
	for _, e := range entries {
		if e.Kind.IsDraft() || e.Kind.IsOther() || e.Engine == "" || e.Architecture == "" {
			continue
		}
		if _, seen := byEngine[e.Engine]; !seen {
			engines = append(engines, e.Engine)
		}
		byEngine[e.Engine] = append(byEngine[e.Engine], e)
	}
	for _, id := range engines {
		inst, ok := m.shownCopy(id)
		if !ok {
			continue
		}
		adapter, err := m.engines.Get(id)
		if err != nil {
			continue
		}
		models := byEngine[id]
		names := make([]string, 0, len(models))
		for _, e := range models {
			names = append(names, e.Architecture)
		}
		missing, known := m.archs.Missing(ctx, adapter, inst, names)
		if !known {
			continue
		}
		absent := make(map[string]bool, len(missing))
		for _, name := range missing {
			absent[name] = true
		}
		for _, e := range models {
			if absent[e.Architecture] {
				out[e.Ref.ID] = &unsupported{
					engineID:      id,
					engineName:    adapter.Name(),
					engineVersion: inst.Version,
					architecture:  e.Architecture,
				}
			}
		}
	}
	return out
}

// keptCopy returns the copy of the engine when the installs hold one already
// found. It never searches.
func (m *Manager) keptCopy(id engine.ID) (engine.Installation, bool) {
	kept, ok := m.installs.(KeptInstalls)
	if !ok {
		return engine.Installation{}, false
	}
	in, ok := kept.Kept(id)
	if !ok {
		return engine.Installation{}, false
	}
	return in.Installation, true
}

// shownCopy returns the kept copy of the engine, or else the copy that the
// next start likely takes. It searches nothing.
func (m *Manager) shownCopy(id engine.ID) (engine.Installation, bool) {
	if in, ok := m.keptCopy(id); ok {
		return in, true
	}
	likely, ok := m.installs.(LikelyInstalls)
	if !ok {
		return engine.Installation{}, false
	}
	return likely.Likely(id)
}

// checkKeptSupport returns the unsupported load error of a model whose
// architecture the kept copy of its engine does not know. It reads only the
// kept copy, so a load on demand does not wait for a search. It returns nil
// when no copy is kept, and when the model source cannot resolve the model:
// the start reports those.
func (m *Manager) checkKeptSupport(ctx context.Context, modelID string) error {
	model, adapter, inst, ok := m.keptTarget(ctx, modelID)
	if !ok || m.unsupportedOf(ctx, model, adapter, inst) == nil {
		return nil
	}
	return unsupportedLoadError(modelID, m.clock.Now())
}

// PrepareLoad checks that the pin lets a load on demand of the model unload the
// model that runs, finds the engine copy that the load takes, and checks that
// the copy knows the architecture of the model and that the model does not have
// the label "will not fit" and has no known failure on this kind of GPU memory.
// The gateway calls it before it waits for the replies of the model that runs,
// so a load that cannot start disturbs no reply. It can search for a copy,
// which runs a program of the copy, and the search result is kept for the
// start. It starts and stops no engine.
//
// It returns the error with the code model_pinned when the model that runs is
// pinned. It returns the unsupported *LoadError, marked, when the copy does not
// know the architecture, the *LoadError of checkDemandFit when the model will
// not fit, the *LoadError of checkDemandKnownFailure when the model has a known
// failure here, and the error of the start when no copy or no model is found. It
// returns nil when the fleet cannot tell. Swap and the start check again,
// because the pin, the copy and the settings can change after this call.
func (m *Manager) PrepareLoad(ctx context.Context, want Want) error {
	// The pin comes first: it needs no search, and no copy of the engine
	// changes the answer.
	if err := m.checkPin(want); err != nil {
		return err
	}
	found, err := m.resolve(ctx, want.Model)
	if err != nil {
		return err
	}
	if found.model.Kind.IsDraft() {
		return errModelIsDraft(want.Model)
	}
	// The saved settings and the recipe are checked before the gateway drains
	// the model that runs: a load that cannot read them stops nothing.
	if err := m.saved.known(); err != nil {
		return err
	}
	if _, err := m.recipeOptions(want.Model, want.Recipe); err != nil {
		return err
	}
	if m.checkSupport(ctx, found) != nil {
		return unsupportedLoadError(want.Model, m.clock.Now())
	}
	// The fit comes after the search above, which keeps the copy that it reads.
	// It comes before the known failure: a model that will not fit does not
	// load by hand either.
	if err := m.checkDemandFit(ctx, want); err != nil {
		return err
	}
	return m.checkDemandKnownFailure(ctx, want)
}

// keptTarget returns the model, its adapter and the kept copy of its engine.
// It reports false when any of them is missing. The errors are not returned:
// a start of the model reports them with their codes.
func (m *Manager) keptTarget(ctx context.Context, modelID string) (ModelEntry, engine.Engine, engine.Installation, bool) {
	model, found := m.models.Resolve(ctx, modelID)
	if found != nil {
		return ModelEntry{}, nil, engine.Installation{}, false
	}
	inst, ok := m.keptCopy(model.Engine)
	if !ok {
		return ModelEntry{}, nil, engine.Installation{}, false
	}
	adapter, found := m.engines.Get(model.Engine)
	if found != nil {
		return ModelEntry{}, nil, engine.Installation{}, false
	}
	return model, adapter, inst, true
}
