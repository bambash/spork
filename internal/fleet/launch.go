package fleet

import (
	"fmt"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/recipe"
)

// LaunchOptions are the launch settings that a start sends to the engine
// adapter, with where each one comes from.
type LaunchOptions struct {
	// Options are the values by option name.
	Options engine.Options
	// Sources holds, for each key of Options, one of the SettingSource
	// constants of package apitypes.
	Sources map[string]string
	// LeftOut lists the saved settings that the start does not send,
	// because the engine no longer takes their key or their value.
	LeftOut []apitypes.LaunchProblem
}

// launchOptions applies the rule of every start (design 6.1). The settings
// route uses it with no requested options to say what a start with none
// sends.
//
//   - A start that names settings sends those, and nothing of the saved
//     settings or of the proposal. An empty set names none.
//   - A start that names none sends the saved settings of the model that
//     the schema takes. LeftOut names the others.
//   - A start that names none, for a model with no saved settings, sends
//     the proposed values. The caller passes none when the owner ignores
//     the proposal. Package recipe has checked each value against the
//     schema.
//   - Then, when the settings hold no context key of the schema, the schema
//     marks the engine as one whose cache grows with the conversation, and
//     the model states a context length, the start sends that length, cut
//     to the largest value that the setting takes.
//
// The result shares no map with the arguments. Its maps and its list are
// never nil.
func launchOptions(requested, saved engine.Options, proposed []recipe.Proposal, schema engine.Schema, contextLength int) LaunchOptions {
	out := LaunchOptions{Options: engine.Options{}, Sources: map[string]string{}, LeftOut: []apitypes.LaunchProblem{}}
	switch {
	case len(requested) > 0:
		for key, value := range requested {
			out.Options[key] = value
			out.Sources[key] = apitypes.SettingSourceRequest
		}
	case len(saved) > 0:
		for _, key := range saved.Keys() {
			if problem, refused := savedProblem(schema, key, saved[key]); refused {
				out.LeftOut = append(out.LeftOut, problem)
				continue
			}
			out.Options[key] = saved[key]
			out.Sources[key] = apitypes.SettingSourceSaved
		}
	default:
		for _, p := range proposed {
			out.Options[p.Key] = p.Value
			out.Sources[p.Key] = apitypes.SettingSourceProposal
		}
	}
	if key, value, ok := fullContext(schema, contextLength); ok {
		if _, set := out.Options[key]; !set {
			out.Options[key] = value
			out.Sources[key] = apitypes.SettingSourceDefaultContext
		}
	}
	return out
}

// launchChoice applies the order of the settings of a start: the options of
// the request; or else the settings of the recipe that the request names; or
// else the saved settings and the proposal, as launchOptions applies them.
// The caller passes no saved settings and no proposal for a request with
// options or with a recipe, so neither is sent beside them.
func launchChoice(requested, named, saved engine.Options, proposed []recipe.Proposal, schema engine.Schema, contextLength int) LaunchOptions {
	if len(requested) == 0 && len(named) > 0 {
		return recipeLaunch(named, schema, contextLength)
	}
	return launchOptions(requested, saved, proposed, schema, contextLength)
}

// recipeLaunch returns what a start with a recipe sends: the rule of the
// saved settings, with the recipe in their place and no proposal. A value
// that the engine no longer takes is left out and listed, as a saved value is.
func recipeLaunch(named engine.Options, schema engine.Schema, contextLength int) LaunchOptions {
	out := launchOptions(nil, named, nil, schema, contextLength)
	for key, source := range out.Sources {
		if source == apitypes.SettingSourceSaved {
			out.Sources[key] = apitypes.SettingSourceRecipe
		}
	}
	return out
}

// leftOutMessageMax is the longest message of a launch problem that a start
// leaves out, in bytes, before the ellipsis. The message of an engine can
// hold the refused value, and a saved value can be long.
const leftOutMessageMax = 256

// savedProblem returns why the engine does not take a saved value, and true.
// It returns false when the engine takes the value.
func savedProblem(schema engine.Schema, key string, value engine.Value) (apitypes.LaunchProblem, bool) {
	st, ok := schema.Lookup(key)
	if !ok {
		return apitypes.LaunchProblem{
			Code:    string(engine.CodeOptionUnknown),
			Key:     key,
			Message: boundedMessage(fmt.Sprintf("The engine no longer takes the setting %q, so a start leaves the saved value out.", key)),
		}, true
	}
	err := st.Check(value)
	if err == nil {
		return apitypes.LaunchProblem{}, false
	}
	reason := err.Error()
	if found := engine.Errors(err); len(found) > 0 {
		reason = found[0].Message
	}
	return apitypes.LaunchProblem{
		Code:    string(engine.CodeOptionValueInvalid),
		Key:     key,
		Message: boundedMessage("The saved value does not fit the setting (" + reason + "), so a start leaves it out."),
	}, true
}

// boundedMessage returns text cut to leftOutMessageMax bytes and an
// ellipsis, or text itself when it is short enough. The cut falls on the
// start of a UTF-8 sequence, so the result is valid UTF-8.
func boundedMessage(text string) string {
	if len(text) <= leftOutMessageMax {
		return text
	}
	cut := leftOutMessageMax
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

// fullContext returns the context key of the schema and the full context
// length of the model as its value, when a start whose settings hold no
// context length gets that length. That is only on an engine whose cache
// grows with the conversation, for a model that states its context length,
// and when the setting takes the value. A length above the largest value
// of the setting is cut to that value.
func fullContext(schema engine.Schema, contextLength int) (string, engine.Value, bool) {
	if !schema.ContextGrows || schema.ContextKey == "" || contextLength <= 0 {
		return "", engine.Value{}, false
	}
	st, ok := schema.Lookup(schema.ContextKey)
	if !ok || st.Type != engine.TypeInt {
		return "", engine.Value{}, false
	}
	length := int64(contextLength)
	if most, ok := st.Max.Get(); ok && float64(length) > most {
		length = int64(most)
	}
	value := engine.Int(length)
	if st.Check(value) != nil {
		return "", engine.Value{}, false
	}
	return schema.ContextKey, value, true
}

// problemKeys returns the keys of the problems, in their order.
func problemKeys(problems []apitypes.LaunchProblem) []string {
	keys := make([]string, 0, len(problems))
	for _, p := range problems {
		keys = append(keys, p.Key)
	}
	return keys
}
