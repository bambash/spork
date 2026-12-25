package gateway

import "slices"

// listEntry returns the entry of GET /v1/models for a model of the model
// list.
//
// The keys of an earlier Spork keep their names and their value types: id,
// object, created, owned_by, state, engine, format and context_length. The
// other keys carry the facts that harnesses and gateways read from an
// OpenAI-compatible model list, in the names they read. A proxy in front of
// Spork passes on only the keys that it knows; one known proxy reads
// context_window and nothing else, so the context goes out under both
// names. A fact that Spork does not know is left out, never sent as 0 or
// null, because a client takes a 0 as a real limit.
func listEntry(m Model, id, state string, created int64) map[string]any {
	entry := map[string]any{
		"id": id, "object": "model", "created": created, "owned_by": "spork",
		"state": state, "engine": m.Engine, "format": m.Format,
	}
	input := []string{"text"}
	if m.Vision {
		input = append(input, "image")
	}
	entry["architecture"] = map[string]any{"input_modalities": input, "output_modalities": []string{"text"}}
	top := map[string]any{}
	if m.ContextLength > 0 {
		entry["context_length"] = m.ContextLength
		entry["context_window"] = m.ContextLength
		top["context_length"] = m.ContextLength
	}
	if m.MaxOutputTokens > 0 {
		entry["max_output_tokens"] = m.MaxOutputTokens
		entry["max_completion_tokens"] = m.MaxOutputTokens
		top["max_completion_tokens"] = m.MaxOutputTokens
	}
	if len(top) > 0 {
		entry["top_provider"] = top
	}
	// The names of the recipes are listed only with the model. The context
	// keys describe the model as it is loaded, or its saved settings.
	if len(m.Recipes) > 0 {
		entry["recipes"] = slices.Clone(m.Recipes)
	}
	if len(m.KnownFailures) > 0 {
		entry["known_failures"] = slices.Clone(m.KnownFailures)
	}
	if m.Reasoning != nil {
		entry["reasoning"] = *m.Reasoning
		if *m.Reasoning {
			// Spork does not know whether the engine serves tool calls for
			// the model, so "tools" is never in the list.
			entry["supported_parameters"] = []string{"reasoning"}
			if len(m.ReasoningLevels) > 0 {
				entry["reasoning_levels"] = slices.Clone(m.ReasoningLevels)
			}
		}
	}
	return entry
}
