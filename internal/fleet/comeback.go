package fleet

import (
	"maps"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// startNote is what a start knows beyond its request. The zero value is a
// start that a person asked for.
type startNote struct {
	// reason becomes Instance.StartReason: one of the StartReason constants
	// of package apitypes, or empty.
	reason string
	// onDemand says that the gateway asked for the load. When the load of
	// such a start fails before the model is ready, the model gets a mark
	// (see marksLoad).
	onDemand bool
	// comeback is the model that the swap of this start stopped while it was
	// ready. The fleet starts it again when this load fails before its model
	// is ready. It is nil for every other start.
	comeback *comebackTarget
	// evict is the ID of the instance that a swap replaces, or "". reserve
	// lets the start take the place while this instance has not ended, and
	// the start stops it with the stop reason swap right after the
	// reservation.
	evict string
	// expectSeq, when it is not 0, makes the start fail as busy unless the
	// last start that took the place has this number.
	expectSeq uint64
	// exact says that the options of the start are all that the instance
	// ran with, so the start reads no saved settings, also when the options
	// are empty.
	exact bool
	// queued is the queued instance that this start continues, or nil. The
	// start takes its ID, and it stops the instance evict only when every
	// step before the process is ready.
	queued *instance
	// recipe is the recipe that a comeback runs with, so the instance shows
	// it. It is not a request for the recipe: the options of a comeback are
	// exact, and they are sent as they are.
	recipe string
}

// comebackTarget is a model that a swap stopped, with the launch settings
// that its instance ran with.
type comebackTarget struct {
	model string
	// recipe is the recipe that the instance was loaded with, or "". The
	// comeback names it, so the instance shows it again. Its options are
	// exact, so a recipe that has changed or gone since does not change it.
	recipe  string
	options map[string]any
	// exact says that options are all that the instance ran with, so the
	// start reads no saved settings, also when options is empty. It is false
	// for an instance that this daemon did not start: its snapshot shows only
	// the values that differ from the default.
	exact bool
}

// comebackOptions returns the launch settings that an instance ran with, as
// the named options of a start: the options that its start sent, or, for an
// instance that this daemon did not start, the settings that its snapshot
// shows. The second result is true for the first case. A start that names
// its options does not read the saved settings, so a change of them does not
// change the model that comes back.
func comebackOptions(sent engine.Options, shown map[string]any) (map[string]any, bool) {
	out := map[string]any{}
	if sent != nil {
		for key, value := range sent {
			out[key] = value.Any()
		}
		return out, true
	}
	maps.Copy(out, shown)
	return out, false
}

// bringBack starts the model that a swap stopped, after the load on demand
// that took its place failed before its model was ready. seq is the number
// of that failed start: when another start took the place since, bringBack
// starts nothing. The new instance has no model to bring back, so a model
// comes back once at most. A failure is logged and ends there.
func (m *Manager) bringBack(target *comebackTarget, seq uint64) {
	// The model ran a moment ago, so its architecture is not checked again.
	snap, _, err := m.start(m.ctx, StartRequest{Model: target.model, Options: target.options, IgnoreUnsupported: true},
		startNote{reason: apitypes.StartReasonSwapFailed, expectSeq: seq, exact: target.exact, recipe: target.recipe})
	if err != nil {
		m.log.Warn("the fleet could not load the model again that a failed load on demand had unloaded",
			"model", target.model, "error", err.Error())
		return
	}
	m.log.Info("the fleet loads the model again that a failed load on demand had unloaded",
		"model", target.model, "instance", snap.ID)
}
