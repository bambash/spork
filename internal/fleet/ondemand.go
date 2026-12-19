package fleet

import (
	"context"
	"fmt"

	"spork/internal/api/apitypes"
)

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

// Swap makes a model the one that runs, for a load on demand, and returns
// its instance. It does not wait for the load: Ready tells when it is over.
//
// When an instance of the model has not ended and is not stopping, Swap
// starts nothing and returns that instance. When an instance of another
// model has not ended, Swap evicts it: it stops it with the stop reason swap
// and waits for its end first. It evicts only the instance whose ID is
// replace, so a load that somebody started in the workbench is never cut;
// any other instance makes Swap fail with the code busy. It never evicts an
// instance of a pinned model (code model_pinned) or one that answers a
// gateway request (code busy). The fleet holds one instance at a time, so
// the instance to evict is the least recently used one there is.
func (m *Manager) Swap(ctx context.Context, modelID, replace string) (apitypes.Instance, error) {
	m.mu.Lock()
	var active apitypes.Instance
	found, pinned := false, false
	if in := m.activeLocked(); in != nil {
		active, found = cloneSnapshot(in.snap), true
		pinned = m.pinnedLocked(in.snap.Model)
	}
	m.mu.Unlock()
	if found {
		switch {
		case active.Model == modelID && active.State != apitypes.InstanceStopping:
			return active, nil
		case replace == "" || active.ID != replace:
			return apitypes.Instance{}, errBusy(active.ID)
		case pinned:
			return apitypes.Instance{}, errPinned(active.ID, active.Model)
		case m.inFlight(active.ID) > 0:
			return apitypes.Instance{}, errBusy(active.ID)
		}
		if err := m.stopFor(ctx, active.ID, apitypes.StopReasonSwap); err != nil {
			return apitypes.Instance{}, err
		}
	}
	return m.Start(ctx, StartRequest{Model: modelID})
}

// Ready reports whether the instance is in the state ready. It fails when
// the fleet knows no such instance, and when the instance has ended: its
// load failed, or somebody stopped it.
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
	case in.snap.Failure != nil:
		return false, fmt.Errorf("the instance %s has ended: %s", id, in.snap.Failure.Message)
	}
	return false, fmt.Errorf("the instance %s has ended", id)
}
