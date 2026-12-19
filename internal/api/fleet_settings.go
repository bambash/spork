package api

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"spork/internal/api/apitypes"
	"spork/internal/engine"
	"spork/internal/fleet"
)

// handleModelSettings sends the launch settings of the engine of a model,
// as the copy of the engine on this machine offers them. The first request
// for an engine waits for the search for its copy, as a start does.
func (s *Server) handleModelSettings(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	settings, err := service.Settings(r.Context(), id)
	if err != nil {
		writeFleetError(w, err, "Spork could not read the launch settings of the engine.")
		return
	}
	WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// settingsResponse returns the wire form of the settings of the fleet. Every
// list in it is a list, never null.
func settingsResponse(in fleet.ModelSettings) apitypes.ModelSettingsResponse {
	out := apitypes.ModelSettingsResponse{
		Model:         in.Model,
		Engine:        string(in.Engine),
		EngineName:    in.EngineName,
		ContextLength: in.ContextLength,
		Settings:      make([]apitypes.Setting, 0, len(in.Schema.Settings)),
	}
	for _, st := range in.Schema.Settings {
		if out.ContextKey == "" && isContextKey(st.Key) {
			out.ContextKey = st.Key
		}
		out.Settings = append(out.Settings, apitypes.Setting{
			Key:     st.Key,
			Label:   settingLabel(st.Key),
			Help:    st.Help,
			Type:    string(st.Type),
			Group:   string(st.Group),
			Unit:    st.Unit,
			Min:     optionalNumber(st.Min),
			Max:     optionalNumber(st.Max),
			Choices: append([]string{}, st.Choices...),
			Default: st.Default.Any(),
		})
	}
	return out
}

// optionalNumber returns the value, or nil when it is unknown.
func optionalNumber(o engine.Opt[float64]) *float64 {
	if v, ok := o.Get(); ok {
		return &v
	}
	return nil
}

// isContextKey reports whether an option name sets the context size. The
// schema of an engine has no mark for it, so the names are listed here, one
// for each adapter: the fake engine, Basalt, llama.cpp and vLLM.
func isContextKey(key string) bool {
	switch key {
	case "context", "max-context", "ctx-size", "max-model-len":
		return true
	}
	return false
}

// settingLabel returns the name of a setting for people: its key with a
// blank for each dash and a capital first letter. "max-context" gives "Max
// context". The schema of an engine has no label of its own, and a key is
// lower-case ASCII (engine.CheckKey).
func settingLabel(key string) string {
	text := strings.ReplaceAll(key, "-", " ")
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// checkStartValues answers 400 for launch settings whose value does not fit
// the setting of the same key in the schema, and reports whether every value
// fits. An option that the schema does not list is left to the fleet, which
// knows the options that Spork sets itself and the ones it refuses.
func checkStartValues(w http.ResponseWriter, schema engine.Schema, options map[string]any) bool {
	var found []*engine.Error
	for _, key := range slices.Sorted(maps.Keys(options)) {
		st, known := schema.Lookup(key)
		if !known {
			continue
		}
		one, err := engine.OptionsFrom(map[string]any{key: options[key]})
		if err == nil {
			err = st.Check(one[key])
		}
		found = append(found, engine.Errors(err)...)
	}
	if len(found) == 0 {
		return true
	}
	problems := make([]apitypes.LaunchProblem, 0, len(found))
	texts := make([]string, 0, len(found))
	for _, e := range found {
		problems = append(problems, apitypes.LaunchProblem{Code: string(e.Code), Key: e.Key, Message: e.Message})
		texts = append(texts, e.Message)
	}
	WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeOptionValueInvalid,
		"The engine cannot start with these launch settings: "+strings.Join(texts, "; ")+". Nothing was started.",
		map[string]any{"key": problems[0].Key, "problems": problems})
	return false
}
