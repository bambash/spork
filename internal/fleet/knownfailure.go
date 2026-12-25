package fleet

import "github.com/bambash/spork/internal/api/apitypes"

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
