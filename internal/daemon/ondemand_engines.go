package daemon

import (
	"slices"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

// Loading returns the ID of an instance of the model that is queued,
// starting or loading, or an empty text when there is none.
func (d demandFleet) Loading(modelID string) string {
	for _, in := range d.fleet.List() {
		if in.Model != modelID {
			continue
		}
		switch in.State {
		case apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading:
			return in.ID
		}
	}
	return ""
}

// AliasOwner returns the ID of the model whose short name is name, or an
// empty text, from the facts of the fleet. It reads memory only.
func (d demandFleet) AliasOwner(name string) (string, error) {
	owner, err := d.fleet.AliasOwner(name)
	return owner, loadFailureOf(err)
}

// onDemandFor returns the engines whose models the gateway loads on demand:
// the list of the config, and in demo mode the fake engine too, so the demo
// models load on demand as before. The config does not take the fake
// engine.
func onDemandFor(ids []string, demo bool) []string {
	out := slices.Clone(ids)
	if demo && !slices.Contains(out, string(engine.Fake)) {
		out = append(out, string(engine.Fake))
	}
	return out
}

// engineNamesOf returns the name that people read of each engine of the
// list, by engine ID.
func engineNamesOf(list *engineList) map[string]string {
	out := map[string]string{}
	if list == nil {
		return out
	}
	for _, e := range list.engines {
		out[string(e.ID())] = e.Name()
	}
	return out
}

// onDemandChoices returns the engines that gateway.on_demand_engines takes
// and this daemon runs, with their names. In demo mode there are none.
func (h *gatewayHost) onDemandChoices() []apitypes.GatewayEngine {
	out := []apitypes.GatewayEngine{}
	for _, id := range config.OnDemandEngineChoices() {
		if name, ok := h.engineNames[id]; ok {
			out = append(out, apitypes.GatewayEngine{ID: id, Name: name})
		}
	}
	return out
}
