package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/modelname"
)

// maxIDsShown is the most model IDs that the answer for an ambiguous name
// lists.
const maxIDsShown = 5

// nameEntries returns the names of the models for package modelname, in the
// order of models.
func nameEntries(models []Model) []modelname.Entry {
	out := make([]modelname.Entry, len(models))
	for i, m := range models {
		out[i] = modelname.Entry{ID: m.ID, Served: m.Name, Alias: m.Alias, Draft: m.Draft}
	}
	return out
}

// unreadName is the answer for a name that fits no model while the file with
// the short names cannot be read. The model of the name can have that short
// name, so Spork refuses it and does not answer model_not_found.
var unreadName = problem{http.StatusServiceUnavailable, codeStateUnreadable,
	"Spork cannot read the file with the short names of the models, and no model has the name in the model field. " +
		"Wait a minute and send the request again. The Spork workbench shows the log."}

// lookup returns the model that a name in the model field names, and the
// recipe after the last colon when the whole name names no model. The whole
// text is tried first, so a model whose ID holds a colon keeps its name. The
// answer for a name that two or more models have is the problem
// model_ambiguous, and nothing loads or stops. found is false when no model
// fits, and p is nil then, unless the short names cannot be read.
func (d *Demand) lookup(ctx context.Context, name string, scope Scope) (m Model, recipe string, found bool, p *problem) {
	models, err := d.fleet.Models(ctx)
	if err != nil {
		d.log.Warn("the gateway could not list the models", "error", err.Error())
		return Model{}, "", false, nil
	}
	entries := nameEntries(models)
	hits, base := modelname.Resolve(entries, name), name
	if len(hits) == 0 {
		if b, r, ok := modelname.Split(name); ok {
			hits, base, recipe = modelname.Resolve(entries, b), b, r
		}
	}
	switch {
	case len(hits) == 1:
		return models[hits[0]], recipe, true, nil
	case len(hits) > 1:
		ids := make([]string, 0, len(hits))
		for _, i := range hits {
			ids = append(ids, models[i].ID)
		}
		refusal := ambiguousName(ids, scope)
		return Model{}, "", false, &refusal
	}
	// A short name can be in a file that was not read. Then a name that
	// fits nothing may still belong to a model. The short names hold no
	// colon, so the base is the name to ask for.
	if _, err := d.fleet.AliasOwners(base); base != "" && isNotRead(err) {
		return Model{}, "", false, &unreadName
	}
	return Model{}, "", false, nil
}

// aliasConflict returns the refusal for a served name of the loaded target t
// when a listed model other than t has that name as its short name, or nil.
// The name then fits two models, and the rule refuses it. The facts of a model
// that the model source no longer lists do not count. A short name that the
// fleet cannot read does not refuse either.
func (d *Demand) aliasConflict(ctx context.Context, name string, t Target, scope Scope) *problem {
	if name == t.ModelID {
		return nil
	}
	owners, err := d.fleet.AliasOwners(name)
	if err != nil || len(owners) == 0 {
		return nil
	}
	models, err := d.fleet.Models(ctx)
	if err != nil {
		return nil
	}
	ids := []string{t.ModelID}
	for _, owner := range owners {
		if owner != t.ModelID && slices.ContainsFunc(models, func(m Model) bool { return m.ID == owner }) {
			ids = append(ids, owner)
		}
	}
	if len(ids) == 1 {
		return nil
	}
	refusal := ambiguousName(ids, scope)
	return &refusal
}

// ambiguousName builds the answer for a name that fits two or more models.
// It lists the model IDs, five at most. A key of the scope inference may not
// list the models, so its answer holds no ID.
func ambiguousName(ids []string, scope Scope) problem {
	if scope == ScopeInference || len(ids) == 0 {
		return problem{http.StatusConflict, codeModelAmbiguous,
			"More than one model has the name in the model field. Send the model ID. The Spork workbench shows it."}
	}
	shown := ids
	more := ""
	if len(ids) > maxIDsShown {
		shown = ids[:maxIDsShown]
		more = " and " + strconv.Itoa(len(ids)-maxIDsShown) + " more"
	}
	return problem{http.StatusConflict, codeModelAmbiguous,
		"More than one model has the name in the model field. Send one of these model IDs: " +
			strings.Join(shown, ", ") + more + "."}
}

// sendAs puts the served name of the model into the body, when the request
// used another name for it: a short name, or a name with a recipe. The engine
// knows only the served name, so the request must carry that one. A request
// that already uses the served name or the model ID is not changed, and
// neither is one that names no served name. The model ID is never replaced.
func sendAs(body *heldBody, f bodyFacts, served, id string) {
	if !f.named || served == "" || f.model == served || f.model == id {
		return
	}
	text, err := json.Marshal(served)
	if err != nil {
		return
	}
	body.replace(f.modelFrom, f.modelTo, text)
}
