package fleet

import (
	"context"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// Want is what a load on demand asks for: a model, and the recipe that it is
// loaded with. An empty recipe takes the model as it is loaded. Want is the
// key of the failed loads that the fleet remembers.
type Want struct {
	Model  string
	Recipe string
}

// servedBy reports whether the instance is what w asks for.
func (w Want) servedBy(in apitypes.Instance) bool {
	return in.Model == w.Model && (w.Recipe == "" || in.Recipe == w.Recipe)
}

// Servable returns the models that the fleet can serve, in the order of the
// model source, with their served names. The load on demand of the gateway
// reads it.
func (m *Manager) Servable(ctx context.Context) ([]ModelEntry, error) {
	entries, err := m.models.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the models: %w", err)
	}
	return entries, nil
}

// Swap makes the model that want asks for the one that runs, for a load on
// demand, and returns its instance. It does not wait for the load: Ready tells
// when it is over. A request without a recipe takes the model as it is loaded,
// whatever its recipe; a request with a recipe needs an instance with that
// recipe (see Want).
//
// When an instance that want asks for has not ended and is not stopping, Swap
// starts nothing and returns that instance. When the last load on demand of
// the model failed a short time ago and nothing has changed since (see
// CheckLoad), Swap starts and stops nothing and returns that *LoadError.
// When an instance that want does not ask for has not ended, Swap evicts it:
// it stops
// it with the stop reason swap and waits for its end first. It evicts only
// the instance whose ID is replace, so a load that somebody started in the
// workbench is never cut; any other instance makes Swap fail with the code
// busy. It never evicts an instance of a pinned model (code model_pinned) or
// one that answers a gateway request (code busy). It evicts nothing for a
// model that will not fit (see checkDemandFit), or that has a known failure
// on this kind of GPU memory (see checkDemandKnownFailure). The fleet holds one
// instance at a time, so the instance to evict is the least recently used
// one there is. It stops the instance it evicts with the stop reason swap,
// after the start of the new model is reserved.
//
// While a prep job runs, Swap returns the prep load error before it stops
// anything. Swap reserves the start of the new model before it stops the old
// one, so a job that reserves first makes Swap fail with the prep load error,
// and the old model keeps running.
//
// The new instance has the start reason on_demand. When the evicted instance
// was ready and the new load fails before its model is ready, the fleet
// starts the evicted model again with the launch settings that it ran with
// (see bringBack). A load on demand whose start the engine adapter refuses
// before a process starts marks the model too.
func (m *Manager) Swap(ctx context.Context, want Want, replace string) (apitypes.Instance, error) {
	m.mu.Lock()
	// A queued load has the place: the same model and recipe get its instance, and any
	// model or recipe gets busy with the queued ID.
	if w := m.queuedLoadLocked(); w != nil {
		snap := cloneSnapshot(w.snap)
		m.mu.Unlock()
		if want.servedBy(snap) {
			return snap, nil
		}
		return apitypes.Instance{}, errBusy(snap.ID)
	}
	var active apitypes.Instance
	var sent engine.Options
	found, pinned := false, false
	if in := m.activeLocked(); in != nil {
		active, found = cloneSnapshot(in.snap), true
		if in.options != nil {
			sent = in.options.Clone()
		}
		pinned = m.pinnedLocked(in.snap.Model)
	}
	_, prepBusy := m.prepRunningLocked()
	stuck := m.stuckLocked()
	m.mu.Unlock()
	if found && want.servedBy(active) && active.State != apitypes.InstanceStopping {
		return active, nil
	}
	// An earlier engine that is not confirmed ended refuses the load before
	// anything stops, whatever the model and the prep job.
	if stuck {
		return apitypes.Instance{}, unconfirmedLoadError(want.Model)
	}
	// A prep job refuses the load before anything stops. A job that starts
	// after this check makes the reservation fail, and nothing stops then
	// either.
	if prepBusy {
		return apitypes.Instance{}, prepLoadError(want.Model, m.clock.Now())
	}
	// A recipe that the model does not have stops nothing.
	if _, err := m.recipeOptions(want.Model, want.Recipe); err != nil {
		return apitypes.Instance{}, err
	}
	if err := m.checkMark(ctx, want); err != nil {
		return apitypes.Instance{}, err
	}
	note := startNote{reason: apitypes.StartReasonOnDemand, onDemand: true}
	if found {
		switch {
		case replace == "" || active.ID != replace:
			return apitypes.Instance{}, errBusy(active.ID)
		case pinned:
			return apitypes.Instance{}, errPinned(active.ID, active.Model)
		case m.inFlight(active.ID) > 0:
			return apitypes.Instance{}, errBusy(active.ID)
		}
		if err := m.checkDemandFit(ctx, want); err != nil {
			return apitypes.Instance{}, err
		}
		if err := m.checkDemandKnownFailure(ctx, want); err != nil {
			return apitypes.Instance{}, err
		}
		note.evict = active.ID
		if active.ReadyAt != nil {
			options, exact := comebackOptions(sent, active.Settings)
			// The name of the recipe is shown only with the settings of the load.
			// An instance that an earlier daemon started, and that shows no
			// settings, comes back with the saved settings, so the name would
			// stand beside settings that are not those of the load.
			recipe := active.Recipe
			if !exact && len(options) == 0 {
				recipe = ""
			}
			note.comeback = &comebackTarget{model: active.Model, recipe: recipe, options: options, exact: exact}
		}
	}
	snap, seq, err := m.start(ctx, StartRequest{Model: want.Model, Recipe: want.Recipe}, note)
	if err != nil {
		if CodeOf(err) == apitypes.CodePrepJobRunning {
			// The reservation failed, so nothing was stopped.
			return apitypes.Instance{}, prepLoadError(want.Model, m.clock.Now())
		}
		if CodeOf(err) == apitypes.CodeModelNotSupported {
			// The check failed before the place was reserved, so nothing was
			// stopped and nothing is brought back.
			return apitypes.Instance{}, unsupportedLoadError(want.Model, m.clock.Now())
		}
		if seq != 0 && note.comeback != nil {
			// The start took the place and failed before it had an instance,
			// so no watcher brings the evicted model back.
			m.bringBack(note.comeback, seq)
		}
		if isUnconfirmed(err) {
			// The refusal of the start names the instance of the stop that is
			// not confirmed. The load on demand names the model instead.
			return apitypes.Instance{}, unconfirmedLoadError(want.Model)
		}
	}
	return snap, err
}

// checkPin returns the pinned error when a load on demand of the model would
// unload a pinned model: the ready instance is not the one that the request
// asks for, and the policy pins its model. It returns nil in every other case. While a queued
// load has the place, and while the instance is not ready, Swap answers busy,
// so checkPin says nothing then. It reads memory only.
func (m *Manager) checkPin(want Want) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.activeLocked()
	switch {
	case in == nil, m.queuedLoadLocked() != nil:
		return nil
	case in.snap.State != apitypes.InstanceReady, want.servedBy(in.snap), !m.pinnedLocked(in.snap.Model):
		return nil
	}
	return errPinned(in.snap.ID, in.snap.Model)
}

// wontFitLoadClass is the failure class of a load on demand that the fit
// refuses. No load ran.
const wontFitLoadClass = apitypes.CodeModelWontFit

// checkDemandFit returns a *LoadError when a load on demand of the model would
// unload the ready instance that the request does not ask for, and the fit of
// the model with
// its launch settings is will_not_fit. The error is marked, because the fit
// uses the reading from before the load of the ready instance, so the answer
// stays the same while that instance runs and the settings do not change. It
// has no time, because no load ran, and the fleet remembers nothing.
//
// It returns nil in every other case: no instance to unload, a verdict with
// another label, no verdict, and a fit check that fails, which goes to the
// log. It starts and stops nothing. The caller holds no lock.
func (m *Manager) checkDemandFit(ctx context.Context, want Want) error {
	if m.fitCoef == nil {
		return nil
	}
	m.mu.Lock()
	in := m.activeLocked()
	unloads := in != nil && in.snap.State == apitypes.InstanceReady && !want.servedBy(in.snap) && m.queuedLoadLocked() == nil
	m.mu.Unlock()
	if !unloads {
		return nil
	}
	answer, err := m.fitLoad(ctx, want.Model, want.Recipe, nil)
	if err != nil {
		m.log.WarnContext(ctx, "the fleet could not check the fit of a load on demand; the load goes on without the check",
			"model", want.Model, "error", err.Error())
		return nil
	}
	v := answer.Verdict
	if v == nil || v.Label != apitypes.FitLabelWillNotFit {
		return nil
	}
	return &LoadError{
		Model:  want.Model,
		Class:  wontFitLoadClass,
		Code:   apitypes.CodeModelWontFit,
		Reason: wontFitReason(*v, answer.Shown),
		Marked: true,
	}
}

// stuckLocked reports whether the end of an instance is not confirmed: a stop
// of it failed, so its engine may still hold memory. A load on demand is
// refused while it does. The caller holds the mutex.
func (m *Manager) stuckLocked() bool {
	for _, in := range m.list {
		if in.stopErr != nil {
			return true
		}
	}
	return false
}

// Ready reports whether the instance is in the state ready. It fails when
// the fleet knows no such instance, and when the instance has ended: its
// load failed, or somebody stopped it. For an instance in the state failed
// the error is a *LoadError.
func (m *Manager) Ready(id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.findLocked(id)
	switch {
	case in == nil:
		return false, errInstanceNotFound(id)
	case in.snap.State == apitypes.InstanceReady:
		return true, nil
	case isActive(in.snap.State):
		return false, nil
	case in.snap.State == apitypes.InstanceFailed && in.snap.Failure != nil:
		return false, loadErrorOf(in.snap)
	case in.snap.Failure != nil:
		return false, fmt.Errorf("the instance %s has ended: %s", id, in.snap.Failure.Message)
	}
	return false, fmt.Errorf("the instance %s has ended", id)
}
