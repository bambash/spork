package fleet

import (
	"context"
	"fmt"
	"slices"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Policy returns the rules by which the fleet stops a model by itself: the
// idle time and the pinned models. The result shares no memory with the
// fleet, and its list of pinned models is never nil.
func (m *Manager) Policy() apitypes.FleetPolicy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clonePolicy(m.policy)
}

// SetPolicy checks the policy, applies it and saves it in the state file. It
// returns the policy as the fleet keeps it: the pinned models sorted, each
// one named once. The watcher of a ready instance follows the new policy at
// once, so an instance that has been idle for longer than a new, shorter
// idle time stops now.
//
// A value out of range fails with the code invalid_request, and nothing
// changes. When the save fails, the fleet follows the new policy until the
// daemon stops, and SetPolicy returns the error of the save.
func (m *Manager) SetPolicy(p apitypes.FleetPolicy) (apitypes.FleetPolicy, error) {
	clean, err := checkPolicy(p)
	if err != nil {
		return apitypes.FleetPolicy{}, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return apitypes.FleetPolicy{}, ErrClosed
	}
	m.policy = clean
	// Every watcher that waits on the old context looks at the policy again.
	m.endPolicyCtx()
	m.policyCtx, m.endPolicyCtx = context.WithCancel(m.ctx)
	// Close must not return before the save below. The count goes up under the
	// mutex and before Close sets closed, so Close sees it.
	m.work.Add(1)
	m.mu.Unlock()
	defer m.work.Done()

	if err := m.save(); err != nil {
		return apitypes.FleetPolicy{}, fmt.Errorf("save the policy of the fleet: %w", err)
	}
	m.log.Info("the policy of the fleet changed",
		"idle_unload_minutes", clean.IdleUnloadMinutes, "pinned_models", len(clean.Pinned))
	if m.events != nil {
		m.events.Publish(apitypes.TopicFleetPolicy, clonePolicy(clean))
	}
	return clonePolicy(clean), nil
}

// restorePolicy takes the policy of the state file. A policy that the checks
// refuse is dropped, and the fleet starts with no idle time and no pinned
// model. It runs in New, before any other goroutine uses the Manager.
func (m *Manager) restorePolicy(saved apitypes.FleetPolicy) {
	policy, err := checkPolicy(saved)
	if err != nil {
		m.log.Warn("the fleet does not take the policy of its state file; it starts with no idle unload and no pinned model",
			"error", err.Error())
		return
	}
	m.mu.Lock()
	m.policy = policy
	m.mu.Unlock()
}

// pinnedLocked reports whether the policy pins the model. The caller holds
// the mutex.
func (m *Manager) pinnedLocked(modelID string) bool {
	return slices.Contains(m.policy.Pinned, modelID)
}

// checkPolicy returns the policy with its pinned models sorted and each one
// named once, or an error with the code invalid_request.
func checkPolicy(p apitypes.FleetPolicy) (apitypes.FleetPolicy, error) {
	if p.IdleUnloadMinutes < 0 || p.IdleUnloadMinutes > apitypes.IdleUnloadMinutesMax {
		return apitypes.FleetPolicy{}, errInvalidPolicy("idle_unload_minutes", fmt.Sprintf(
			"The idle time must be a whole number of minutes from 0 to %d. 0 turns idle unload off.",
			apitypes.IdleUnloadMinutesMax))
	}
	if len(p.Pinned) > apitypes.PinnedMax {
		return apitypes.FleetPolicy{}, errInvalidPolicy("pinned", fmt.Sprintf(
			"Spork keeps %d pinned models at most, and the list holds %d.", apitypes.PinnedMax, len(p.Pinned)))
	}
	pinned := make([]string, 0, len(p.Pinned))
	for _, id := range p.Pinned {
		if id == "" || len(id) > apitypes.PinnedIDMaxBytes {
			return apitypes.FleetPolicy{}, errInvalidPolicy("pinned", fmt.Sprintf(
				"Each pinned model must be the ID of a model, of 1 to %d bytes.", apitypes.PinnedIDMaxBytes))
		}
		pinned = append(pinned, id)
	}
	slices.Sort(pinned)
	return apitypes.FleetPolicy{IdleUnloadMinutes: p.IdleUnloadMinutes, Pinned: slices.Compact(pinned)}, nil
}

// clonePolicy returns a copy that shares no memory with p. Its list of
// pinned models is never nil.
func clonePolicy(p apitypes.FleetPolicy) apitypes.FleetPolicy {
	p.Pinned = append([]string{}, p.Pinned...)
	return p
}
