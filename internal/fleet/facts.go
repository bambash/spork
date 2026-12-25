package fleet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/modelname"
)

// OwnerFacts are the facts of a model that the owner set for the model list
// of the gateway. A nil field, or an empty list, is not set. They never
// change how an engine starts.
type OwnerFacts struct {
	// Alias is the short name of the model that a request can send. It is
	// empty when the owner set none.
	Alias string `json:"alias,omitempty"`
	// MaxOutputTokens is the longest reply in tokens.
	MaxOutputTokens *int `json:"max_output_tokens,omitempty"`
	// Vision says whether the model takes images.
	Vision *bool `json:"vision,omitempty"`
	// Reasoning says whether the model reasons.
	Reasoning *bool `json:"reasoning,omitempty"`
	// ReasoningLevels are the reasoning levels that the model takes, in the
	// order of reasoningLevels.
	ReasoningLevels []string `json:"reasoning_levels,omitempty"`
}

// isEmpty reports whether no fact is set.
func (o OwnerFacts) isEmpty() bool {
	return o.Alias == "" && o.MaxOutputTokens == nil && o.Vision == nil && o.Reasoning == nil && len(o.ReasoningLevels) == 0
}

// clone returns a copy that shares no memory with o.
func (o OwnerFacts) clone() OwnerFacts {
	out := OwnerFacts{Alias: o.Alias, ReasoningLevels: slices.Clone(o.ReasoningLevels)}
	if o.MaxOutputTokens != nil {
		n := *o.MaxOutputTokens
		out.MaxOutputTokens = &n
	}
	if o.Vision != nil {
		v := *o.Vision
		out.Vision = &v
	}
	if o.Reasoning != nil {
		r := *o.Reasoning
		out.Reasoning = &r
	}
	return out
}

// ModelFacts is what the model list of the gateway states about one model,
// with where each fact comes from, and what the owner set.
type ModelFacts struct {
	// Model is the ID of the model.
	Model string
	// ContextLength is the context length in tokens that a request gets, or
	// 0 when it is not known (see contextOf).
	ContextLength int
	// ContextSource is where ContextLength comes from: one of the
	// ContextSource constants of package apitypes.
	ContextSource string
	// MaxOutputTokens is the longest reply in tokens that the list states,
	// or 0 when it states none.
	MaxOutputTokens int
	// MaxOutputSource is apitypes.FactSourceOwner, FactSourceDefault or
	// FactSourceNone.
	MaxOutputSource string
	// MaxOutputDefault is the longest reply when the owner sets none (see
	// defaultMaxOutput).
	MaxOutputDefault int
	// Vision says whether the list states that the model takes images.
	Vision bool
	// VisionSource is apitypes.FactSourceOwner or FactSourceDetected.
	VisionSource string
	// VisionDetected says that the model files hold an image part.
	VisionDetected bool
	// Reasoning says whether the model reasons, or nil when it is not known.
	Reasoning *bool
	// ReasoningSource is apitypes.FactSourceOwner, or FactSourceNone when
	// Reasoning is nil.
	ReasoningSource string
	// ReasoningLevels are the reasoning levels that the owner set. It is
	// never nil.
	ReasoningLevels []string
	// Owner holds what the owner set.
	Owner OwnerFacts
	// RequestName is the name that a request sends for the model: the short
	// name, else the served name, else the model ID (see modelname.Public).
	// Facts, SaveFacts and ClearFacts fill it. Advertised leaves it empty.
	RequestName string
}

// Advertised is one model of the model source with the facts that the
// model list of the gateway states.
type Advertised struct {
	// Entry is the model as the model source lists it.
	Entry ModelEntry
	// Facts are the facts of the model.
	Facts ModelFacts
	// Unsupported says that the engine copy does not know the architecture
	// of the model, so a load of it fails. It is false when the copy knows
	// it, and when Spork cannot tell.
	Unsupported bool
	// Recipes are the names of the recipes of the model, sorted. It is empty
	// when the model has none, or when the settings cannot be read.
	Recipes []string
	// KnownFailures are the known failures of the model on the kind of GPU
	// memory of this machine. It is empty when Spork knows none.
	KnownFailures []apitypes.CatalogKnownFailure
}

// reasoningLevels returns the reasoning levels that the owner can set, in
// their order.
func reasoningLevels() []string {
	return []string{
		apitypes.ReasoningLevelNone, apitypes.ReasoningLevelMinimal, apitypes.ReasoningLevelLow,
		apitypes.ReasoningLevelMedium, apitypes.ReasoningLevelHigh, apitypes.ReasoningLevelXHigh,
		apitypes.ReasoningLevelMax,
	}
}

// Advertised returns every model of the model source with its facts. It
// reads the model source once, as Servable does. The facts come from memory.
// For the architecture mark, it reads the program file of an engine copy
// once, and keeps the answer. It runs no program and probes no copy, so the
// gateway can call it for every request of its model list.
func (m *Manager) Advertised(ctx context.Context) ([]Advertised, error) {
	// A file that was not read is tried again, so the owner's facts and the
	// saved context come back by themselves. The list does not wait for it:
	// known tries once, and the answer is memory either way.
	_ = m.saved.known()
	_ = m.facts.known()
	entries, err := m.models.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the models: %w", err)
	}
	contexts := m.instanceContexts()
	unsupported := m.unsupportedAmong(ctx, entries)
	out := make([]Advertised, 0, len(entries))
	for _, e := range entries {
		out = append(out, Advertised{
			Entry: e, Facts: m.factsOf(e, contexts), Unsupported: unsupported[e.Ref.ID] != nil,
			Recipes: m.recipeNames(e.Ref.ID), KnownFailures: m.knownFailuresOf(e),
		})
	}
	return out, nil
}

// Facts returns the facts that the model list of the gateway states about
// the model now, with what the owner set. For an ID that the model source
// does not know it fails with the code model_not_found. It probes no engine
// copy.
func (m *Manager) Facts(ctx context.Context, modelID string) (ModelFacts, error) {
	entry, err := m.resolveModel(ctx, modelID)
	if err != nil {
		return ModelFacts{}, err
	}
	// The facts are not shown while the file cannot be read: an empty list
	// would look like a loss. A start does not read them.
	if err := m.facts.known(); err != nil {
		return ModelFacts{}, err
	}
	return m.withRequestName(ctx, entry.Ref.ID, m.factsOf(entry, m.instanceContexts()))
}

// SaveFacts checks the facts and saves them as the facts that the owner set
// for the model, in place of the ones before. Facts with nothing set clear
// them. It returns the facts of the model after the save. The saved launch
// settings of the model do not change.
//
// A fact that breaks a rule fails with the code fact_invalid and the field,
// and nothing changes: the longest reply is a whole number from 1 to the
// context that the list states, or to apitypes.MaxOutputMost when that
// context is not known; the reasoning levels need reasoning to be true, and
// are at most apitypes.ReasoningLevelsMax of the levels of reasoningLevels,
// each once. The levels are saved in the order of reasoningLevels. For an unknown model
// it fails with the code model_not_found.
func (m *Manager) SaveFacts(ctx context.Context, modelID string, facts OwnerFacts) (ModelFacts, error) {
	entry, err := m.resolveModel(ctx, modelID)
	if err != nil {
		return ModelFacts{}, err
	}
	contexts := m.instanceContexts()
	length, _ := m.contextOf(entry, contexts)
	checked, err := checkOwnerFacts(facts, length)
	if err != nil {
		return ModelFacts{}, err
	}
	if checked.Alias != "" {
		if err := m.checkAlias(ctx, entry, checked.Alias); err != nil {
			return ModelFacts{}, err
		}
	}
	if err := m.facts.set(entry.Ref.ID, checked); err != nil {
		return ModelFacts{}, err
	}
	return m.withRequestName(ctx, entry.Ref.ID, m.factsOf(entry, contexts))
}

// ClearFacts removes the facts that the owner set for the model and returns
// the facts of the model after that. The saved launch settings of the model
// do not change. Its errors are those of Facts, and a failed write of the
// file.
func (m *Manager) ClearFacts(ctx context.Context, modelID string) (ModelFacts, error) {
	entry, err := m.resolveModel(ctx, modelID)
	if err != nil {
		return ModelFacts{}, err
	}
	if err := m.facts.set(entry.Ref.ID, OwnerFacts{}); err != nil {
		return ModelFacts{}, err
	}
	return m.withRequestName(ctx, entry.Ref.ID, m.factsOf(entry, m.instanceContexts()))
}

// resolveModel returns the model with the ID, or an error with the code
// model_not_found for an ID that the model source does not know.
func (m *Manager) resolveModel(ctx context.Context, modelID string) (ModelEntry, error) {
	entry, err := m.models.Resolve(ctx, modelID)
	switch {
	case errors.Is(err, ErrModelNotFound):
		return ModelEntry{}, errModelNotFound(modelID, err)
	case err != nil:
		return ModelEntry{}, fmt.Errorf("resolve the model: %w", err)
	}
	return entry, nil
}

// factsOf returns the facts of the model. contexts holds the context of each
// model that has an instance (instanceContexts). It reads memory only.
func (m *Manager) factsOf(entry ModelEntry, contexts map[string]int) ModelFacts {
	owner := m.facts.get(entry.Ref.ID)
	out := ModelFacts{
		Model:           entry.Ref.ID,
		MaxOutputSource: apitypes.FactSourceNone,
		Vision:          entry.Ref.Vision,
		VisionSource:    apitypes.FactSourceDetected,
		VisionDetected:  entry.Ref.Vision,
		ReasoningSource: apitypes.FactSourceNone,
		ReasoningLevels: []string{},
		Owner:           owner,
	}
	out.ContextLength, out.ContextSource = m.contextOf(entry, contexts)
	out.MaxOutputDefault = defaultMaxOutput(out.ContextLength)
	switch {
	// An owner's value that is not below a known context is not stated: a
	// reply cannot be as long as the whole context. The default is stated
	// instead, so a harness never asks for more than the prompt leaves. The
	// stored value does not change.
	case owner.MaxOutputTokens != nil && (out.ContextLength <= 0 || *owner.MaxOutputTokens < out.ContextLength):
		out.MaxOutputTokens, out.MaxOutputSource = *owner.MaxOutputTokens, apitypes.FactSourceOwner
	case out.MaxOutputDefault > 0:
		out.MaxOutputTokens, out.MaxOutputSource = out.MaxOutputDefault, apitypes.FactSourceDefault
	}
	if owner.Vision != nil {
		out.Vision, out.VisionSource = *owner.Vision, apitypes.FactSourceOwner
	}
	if owner.Reasoning != nil {
		reasons := *owner.Reasoning
		out.Reasoning, out.ReasoningSource = &reasons, apitypes.FactSourceOwner
	}
	if len(owner.ReasoningLevels) > 0 {
		out.ReasoningLevels = slices.Clone(owner.ReasoningLevels)
	}
	return out
}

// withRequestName fills in the name that a request sends for the model. The
// name depends on the other models, so it reads the model source.
func (m *Manager) withRequestName(ctx context.Context, modelID string, facts ModelFacts) (ModelFacts, error) {
	entries, err := m.models.List(ctx)
	if err != nil {
		return ModelFacts{}, fmt.Errorf("list the models: %w", err)
	}
	names := modelname.Public(m.nameEntries(entries))
	facts.RequestName = modelID
	for i, e := range entries {
		if e.Ref.ID == modelID {
			facts.RequestName = names[i]
			break
		}
	}
	return facts, nil
}

// contextOf returns the context length that a request for the model gets,
// and where it comes from:
//
//   - the context of its instance, when one is queued, starting, loading or
//     ready (instanceContexts);
//   - else the saved context setting, which a start with no settings sends
//     (launchOptions);
//   - else the context that the model files state. A start with no settings
//     gets it: on an engine whose cache grows with the conversation the
//     full-context rule sends it, and llama.cpp, vLLM and the fake engine
//     use it when the setting is left out.
//
// It returns 0 and apitypes.ContextSourceNone when none is known. It needs
// no copy of the engine (see sentContext).
func (m *Manager) contextOf(entry ModelEntry, contexts map[string]int) (int, string) {
	if n := contexts[entry.Ref.ID]; n > 0 {
		return n, apitypes.ContextSourceInstance
	}
	if adapter, err := m.engines.Get(entry.Engine); err == nil {
		if n := sentContext(adapter, m.saved.get(entry.Ref.ID)); n > 0 {
			return n, apitypes.ContextSourceSaved
		}
	}
	if entry.Ref.ContextLength > 0 {
		return entry.Ref.ContextLength, apitypes.ContextSourceModel
	}
	return 0, apitypes.ContextSourceNone
}

// instanceContexts returns the context length of each model that has an
// instance in the state queued, starting, loading or ready, by model ID.
// The context of an instance is the one that its engine reports, or the one
// of its model until the engine reports one, but never more than the
// context that its start sent: a harness must not size a prompt beyond what
// the engine holds. When several live instances have the same model, the
// smallest known context is kept, so no instance is sized beyond what it
// holds. An instance with no known context does not count.
func (m *Manager) instanceContexts() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int{}
	for _, in := range m.list {
		switch in.snap.State {
		case apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady:
		default:
			continue
		}
		n := in.snap.ContextLength
		if sent := sentContext(in.adapter, in.options); sent > 0 && (n <= 0 || sent < n) {
			n = sent
		}
		if n <= 0 {
			continue
		}
		if prev := out[in.snap.Model]; prev == 0 || n < prev {
			out[in.snap.Model] = n
		}
	}
	return out
}

// sentContext returns the context length that the options set with the
// context key of the engine, or 0.
//
// It needs no copy of the engine. Finding the copy can mean a probe that
// runs its help texts, which can take a minute, and the model list must not
// wait for that. The schema that the adapter gives for a build that takes
// exactly these options names the context key when the options hold it,
// with the limits of that setting. A value that the setting does not take
// counts as none, because a start leaves it out (savedProblem). The one
// case where a start sends less than this says is a saved context that the
// copy on the machine no longer takes at all.
func sentContext(adapter engine.Engine, options engine.Options) int {
	if adapter == nil || len(options) == 0 {
		return 0
	}
	schema := adapter.Schema(engine.NewCapabilities(options.Keys(), nil, nil))
	if schema.ContextKey == "" {
		return 0
	}
	value, ok := options[schema.ContextKey]
	if !ok {
		return 0
	}
	if _, refused := savedProblem(schema, schema.ContextKey, value); refused {
		return 0
	}
	// A value that came through JSON is a float, so the check takes any
	// whole number.
	f, ok := value.AsFloat()
	if !ok || f < 1 || f > math.MaxInt32 || f != math.Trunc(f) {
		return 0
	}
	return int(f)
}

// defaultMaxOutput returns the longest reply that the list states when the
// owner set none: a quarter of the context, at most
// apitypes.MaxOutputDefaultMost tokens, and 0 when the context is not known.
// A harness that asks for this many tokens keeps three quarters of the
// context for its prompt, so llama.cpp, vLLM and Basalt do not refuse the
// request for the sum of the two.
func defaultMaxOutput(contextLength int) int {
	if contextLength <= 0 {
		return 0
	}
	return min(contextLength/4, apitypes.MaxOutputDefaultMost)
}

// checkOwnerFacts returns the facts with the reasoning levels in the order
// of reasoningLevels, or an error with the code fact_invalid. contextLength
// is the context that the list states, or 0 when it is not known.
func checkOwnerFacts(in OwnerFacts, contextLength int) (OwnerFacts, error) {
	out := in.clone()
	if out.Alias != "" && modelname.CheckAlias(out.Alias) != nil {
		return OwnerFacts{}, errFactInvalid(apitypes.FactFieldAlias,
			"The short name must have 1 to 64 lower case letters, digits, dots or dashes, and must start and end with a letter or a digit.")
	}
	if n := out.MaxOutputTokens; n != nil {
		most, bound := contextLength, "the context that the model list states"
		if most <= 0 {
			most, bound = apitypes.MaxOutputMost, "the most that Spork takes while it does not know the context"
		}
		if *n < 1 || *n > most {
			return OwnerFacts{}, errFactInvalid(apitypes.FactFieldMaxOutputTokens,
				fmt.Sprintf("The longest reply must be a whole number from 1 to %d tokens: %s.", most, bound))
		}
	}
	// Levels say how a model reasons, so they need reasoning to be true. A
	// list of levels with reasoning false or not set is refused, and the
	// levels are not kept.
	if len(out.ReasoningLevels) > 0 && (out.Reasoning == nil || !*out.Reasoning) {
		return OwnerFacts{}, errFactInvalid(apitypes.FactFieldReasoningLevels,
			"Reasoning levels need Reasons set to Yes.")
	}
	if len(out.ReasoningLevels) > apitypes.ReasoningLevelsMax {
		return OwnerFacts{}, errFactInvalid(apitypes.FactFieldReasoningLevels,
			fmt.Sprintf("A model has %d reasoning levels at most.", apitypes.ReasoningLevelsMax))
	}
	known := reasoningLevels()
	seen := map[string]bool{}
	for i, level := range out.ReasoningLevels {
		switch {
		case !slices.Contains(known, level):
			return OwnerFacts{}, errFactInvalid(apitypes.FactFieldReasoningLevels,
				fmt.Sprintf("Entry %d of the reasoning levels is not a reasoning level. Use some of: %s.", i+1, strings.Join(known, ", ")))
		case seen[level]:
			return OwnerFacts{}, errFactInvalid(apitypes.FactFieldReasoningLevels,
				fmt.Sprintf("Entry %d of the reasoning levels names a level that is in the list already. Name each level once.", i+1))
		}
		seen[level] = true
	}
	var ordered []string
	for _, level := range known {
		if seen[level] {
			ordered = append(ordered, level)
		}
	}
	out.ReasoningLevels = ordered
	return out, nil
}

// errFactInvalid is the error of a fact that breaks a rule. The detail
// names the field.
func errFactInvalid(field, message string) *Error {
	return &Error{
		Code:    apitypes.CodeFactInvalid,
		Message: message + " Nothing was saved.",
		Detail:  map[string]any{"field": field},
	}
}
