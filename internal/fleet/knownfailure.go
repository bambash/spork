package fleet

import (
	"context"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
)

// knownFailureLoadClass is the failure class and the failure code of a load on
// demand that a known failure refuses. No load ran.
const knownFailureLoadClass = "model_known_failure"

// knownFailuresOf returns the known failures of the model on the kind of GPU
// memory of this machine. It returns none while no machine profile is kept: a
// failure belongs to one kind of memory, so Spork claims none that it cannot
// tell. It reads memory only.
func (m *Manager) knownFailuresOf(entry ModelEntry) []apitypes.CatalogKnownFailure {
	if m.knownFailures == nil || m.fitMachineKept == nil {
		return nil
	}
	profile, ok := m.fitMachineKept()
	if !ok {
		return nil
	}
	var out []apitypes.CatalogKnownFailure
	for _, f := range m.knownFailures(entry.Fit) {
		if f.MemoryKind == profile.MemoryKind {
			out = append(out, f)
		}
	}
	return out
}

// checkDemandKnownFailure returns a *LoadError when a load on demand would
// unload a ready instance of another model, and the catalog holds a known
// failure of the requested model on the kind of GPU memory of this machine
// (D1557). The error is marked and has no time: no load ran, the fleet
// remembers nothing, and a retry gets the same answer.
//
// Another recipe of the loaded model passes: no other model is lost. A load
// that a person starts never comes here. The caller holds no lock.
func (m *Manager) checkDemandKnownFailure(ctx context.Context, want Want) error {
	if m.knownFailures == nil {
		return nil
	}
	m.mu.Lock()
	in := m.activeLocked()
	unloads := in != nil && in.snap.State == apitypes.InstanceReady && in.snap.Model != want.Model && m.queuedLoadLocked() == nil
	m.mu.Unlock()
	if !unloads {
		return nil
	}
	entry, err := m.resolveModel(ctx, want.Model)
	if err != nil {
		return err
	}
	failures := m.knownFailuresOf(entry)
	if len(failures) == 0 {
		return nil
	}
	return &LoadError{
		Model:  want.Model,
		Class:  knownFailureLoadClass,
		Code:   knownFailureLoadClass,
		Reason: m.knownFailureReason(entry, failures[0]),
		Marked: true,
	}
}

// knownFailureReason says what fails and with which version of the engine. A
// client of the gateway reads it: it holds no path and no name of a model.
func (m *Manager) knownFailureReason(entry ModelEntry, f apitypes.CatalogKnownFailure) string {
	name := string(entry.Engine)
	if adapter, ok := m.adapterOf(entry.Engine); ok {
		name = adapter.Name()
	}
	measured := fmt.Sprintf("This was measured with %s %s.", name, f.EngineVersion)
	if f.Code == apitypes.CatalogFailureLongPrompt {
		return "The model answers short prompts, and the engine fails on a long one. " + measured
	}
	return measured
}
