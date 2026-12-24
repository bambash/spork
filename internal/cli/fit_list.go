package cli

import (
	"context"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fitReader is what the read of the labels asks of the daemon. *client.Client
// has these methods. None of them starts or stops an instance.
type fitReader interface {
	FitList(ctx context.Context) (apitypes.FitListResponse, error)
	ModelSettings(ctx context.Context, model string) (apitypes.ModelSettingsResponse, error)
}

// readFitList returns the fit labels of the library, as the Models page shows
// them. The list route searches for no engine copy. When every listed model
// of an engine says that no copy is known, the settings of one model are read,
// which finds the copy, and the list is read once more. models are the models
// that the caller shows, without drafts.
func readFitList(ctx context.Context, api fitReader, models []apitypes.Model) (apitypes.FitListResponse, error) {
	list, err := bounded(ctx, api.FitList)
	if err != nil {
		return apitypes.FitListResponse{}, err
	}
	first := uncheckedEngineModels(models, list)
	if len(first) == 0 {
		return list, nil
	}
	for _, id := range first {
		// A failed read leaves the engine unchecked, and the list says so.
		_, _ = bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
			return api.ModelSettings(c, id)
		})
	}
	return bounded(ctx, api.FitList)
}

// uncheckedEngineModels returns the ID of the first listed model of each
// engine, in the order of models, when every listed model of that engine says
// that no copy of the engine is known. The Models page uses the same rule.
func uncheckedEngineModels(models []apitypes.Model, list apitypes.FitListResponse) []string {
	byID := make(map[string]apitypes.FitListEntry, len(list.Models))
	for _, e := range list.Models {
		byID[e.Model] = e
	}
	type group struct {
		first string
		all   bool
	}
	groups := make(map[string]*group)
	var engines []string
	for _, m := range models {
		e, listed := byID[m.ID]
		if !listed {
			continue
		}
		unchecked := e.Unavailable != nil && *e.Unavailable == apitypes.FitUnavailableEngineNotChecked
		g, seen := groups[m.Engine]
		if !seen {
			g = &group{first: m.ID, all: true}
			groups[m.Engine] = g
			engines = append(engines, m.Engine)
		}
		g.all = g.all && unchecked
	}
	var out []string
	for _, engine := range engines {
		if g := groups[engine]; g.all {
			out = append(out, g.first)
		}
	}
	return out
}
