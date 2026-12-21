package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
)

// handleModelSettings sends the launch settings of the engine of a model,
// as the copy of the engine on this machine offers them, with the saved
// settings of the model and what a start with no settings sends now. The
// first request for an engine waits for the search for its copy, as a
// start does.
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
// list and object in it is a list or an object, never null.
func settingsResponse(in fleet.ModelSettings) apitypes.ModelSettingsResponse {
	out := apitypes.ModelSettingsResponse{
		Model:          in.Model,
		Engine:         string(in.Engine),
		EngineName:     in.EngineName,
		ContextLength:  in.ContextLength,
		ContextKey:     in.Schema.ContextKey,
		ContextDefault: in.ContextDefault,
		Settings:       make([]apitypes.Setting, 0, len(in.Schema.Settings)),
		Saved:          make(map[string]any, len(in.Saved)),
		SavedProblems:  append([]apitypes.LaunchProblem{}, in.Effective.LeftOut...),
		Effective:      make([]apitypes.EffectiveSetting, 0, len(in.Effective.Options)),
	}
	for _, st := range in.Schema.Settings {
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
			JSON:    jsonBoundsOf(st.JSON),
		})
	}
	for key, value := range in.Saved {
		out.Saved[key] = value.Any()
	}
	for _, key := range in.Effective.Options.Keys() {
		out.Effective = append(out.Effective, apitypes.EffectiveSetting{
			Key:    key,
			Value:  in.Effective.Options[key].Any(),
			Source: in.Effective.Sources[key],
		})
	}
	out.Proposal = apitypes.LaunchProposal{
		Status:  in.Proposal.Status,
		Reason:  in.Proposal.Reason,
		Ignored: in.Proposal.Ignored,
		Applies: in.Proposal.Applies,
		Values:  make([]apitypes.ProposedSetting, 0, len(in.Proposal.Proposals)),
	}
	for _, p := range in.Proposal.Proposals {
		out.Proposal.Values = append(out.Proposal.Values, apitypes.ProposedSetting{
			Key:            p.Key,
			Value:          p.Value.Any(),
			Rule:           p.Rule,
			Note:           p.Note,
			Verified:       p.Verified,
			Reason:         p.Reason,
			Replaces:       p.Replaces.Any(),
			ReplacesSource: p.ReplacesSource,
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

// jsonBoundsOf returns the wire form of the bounds of a JSON setting. It is
// nil for a setting that has no JSON bounds.
func jsonBoundsOf(spec *engine.JSONSpec) *apitypes.SettingJSONBounds {
	if spec == nil {
		return nil
	}
	out := &apitypes.SettingJSONBounds{
		MaxBytes: spec.MaxBytes,
		MaxDepth: spec.MaxDepth,
		MaxKeys:  spec.MaxKeys,
		Denied:   []string{},
		Fields:   make([]apitypes.SettingJSONField, 0, len(spec.Fields)),
	}
	if open := spec.Open; open != nil {
		out.Open = true
		out.KeyPattern = open.KeyPattern
		out.Denied = append(out.Denied, open.Denied...)
		out.Scalars = open.Scalars
		out.ValuePattern = open.ValuePattern
		out.ValueNoDoubleDot = open.ValueNoDoubleDot
	}
	for _, f := range spec.Fields {
		out.Fields = append(out.Fields, apitypes.SettingJSONField{
			Key:     f.Key,
			Type:    string(f.Type),
			Min:     optionalNumber(f.Min),
			Max:     optionalNumber(f.Max),
			Choices: append([]string{}, f.Choices...),
			MaxLen:  f.MaxLen,
			Pattern: f.Pattern,
		})
	}
	return out
}

// checkLaunchValues answers 400 for launch settings that do not fit the
// schema of the engine of the model, or that name a path which is not a
// folder of a model in the library. It reports whether every value fits.
//
// A start and a save of the settings of a model both call it. The daemon
// checks each value again when it takes it, so this check is the one that
// gives the key and the code to the client. A key that the schema does not
// list is left to the fleet. The message names keys and never a value or a
// folder of the machine. The top-level code is CodeOptionValueInvalid, and
// each problem carries its own code.
func checkLaunchValues(ctx context.Context, w http.ResponseWriter, service Fleet, modelID string,
	options map[string]any, failure, outcome string) bool {
	settings, err := service.Settings(ctx, modelID)
	if err != nil {
		writeFleetError(w, err, failure)
		return false
	}
	var found []*engine.Error
	var paths []pathValue
	for _, key := range slices.Sorted(maps.Keys(options)) {
		st, known := settings.Schema.Lookup(key)
		if !known {
			continue
		}
		one, err := engine.OptionsFrom(map[string]any{key: options[key]})
		if err == nil {
			err = st.Check(one[key])
		}
		if err != nil {
			found = append(found, engine.Errors(err)...)
			continue
		}
		values, err := pathsOf(st, one[key])
		if err != nil {
			found = append(found, engine.Errors(err)...)
			continue
		}
		paths = append(paths, values...)
	}
	if len(paths) > 0 {
		folders, err := modelFolders(ctx, service)
		if err != nil {
			writeFleetError(w, err, failure)
			return false
		}
		for _, p := range paths {
			if !inModelFolders(p.value, folders) {
				found = append(found, p.refusal())
			}
		}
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
		"The engine cannot take these launch settings: "+strings.Join(texts, "; ")+". "+outcome,
		map[string]any{"key": problems[0].Key, "problems": problems})
	return false
}

// pathValue is one path that a launch setting names. Field is the key of
// the path inside a JSON value, and it is empty when the setting is the path.
type pathValue struct {
	key, field, value string
}

// refusal returns the error for a path that is not a folder of a model.
func (p pathValue) refusal() *engine.Error {
	if p.field == "" {
		return engine.NewError(engine.CodeOptionPathRefused, p.key,
			"option %q is not a folder of a model in your library, or it does not exist", p.key)
	}
	return engine.NewError(engine.CodeOptionPathRefused, p.key,
		"option %q has the key %q with a path that is not a folder of a model in your library, or it does not exist",
		p.key, p.field)
}

// pathsOf returns the paths that a checked value of a setting names: the
// value itself for a path setting, and each path field of a JSON value. A
// value that fits its setting is one JSON object, so it parses again.
func pathsOf(st engine.Setting, v engine.Value) ([]pathValue, error) {
	text, ok := v.AsString()
	if !ok {
		return nil, nil
	}
	switch st.Type {
	case engine.TypePath:
		return []pathValue{{key: st.Key, value: text}}, nil
	case engine.TypeJSON:
		if st.JSON == nil {
			return nil, nil
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			return nil, engine.NewError(engine.CodeOptionJSONInvalid, st.Key, "option %q is not a JSON object", st.Key)
		}
		var out []pathValue
		for _, f := range st.JSON.Fields {
			if f.Type != engine.JSONPath {
				continue
			}
			if value, ok := obj[f.Key].(string); ok {
				out = append(out, pathValue{key: st.Key, field: f.Key, value: value})
			}
		}
		return out, nil
	}
	return nil, nil
}

// modelFolders returns the folders of the models that the fleet lists, with
// their links resolved. A model file counts as its folder. A model whose
// path cannot be read is left out, so it holds no path.
func modelFolders(ctx context.Context, service Fleet) ([]string, error) {
	models, err := service.Models(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the models: %w", err)
	}
	folders := make([]string, 0, len(models))
	for _, m := range models {
		if m.Path == "" {
			continue
		}
		dir := m.Path
		info, err := os.Stat(dir)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			dir = filepath.Dir(dir)
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		folders = append(folders, resolved)
	}
	return folders, nil
}

// inModelFolders reports whether p is a plain absolute path that exists, and
// that lies in one of the folders once its links are resolved. A link inside
// a model folder that leads out of it fails here.
func inModelFolders(p string, folders []string) bool {
	if engine.CheckPath(p) != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	return engine.PathWithin(resolved, folders)
}
