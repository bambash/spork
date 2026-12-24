package prep

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// maxConfigBytes is the largest config.json that prep reads. The largest real
// config seen is 93 KB, and the library reader allows 100 MiB. A file of this
// size is not a config that a recipe can judge.
const maxConfigBytes = 4 << 20

// compressedNVFP4Format is the format of a compressed-tensors NVFP4 export.
const compressedNVFP4Format = "nvfp4-pack-quantized"

// The steps that a config.json can fail at. Each names a step and never a path, so
// a log line that carries it shows no folder.
const (
	stepMissing    = "missing"
	stepNotRegular = "not a regular file"
	stepTooLarge   = "too large"
	stepStat       = "stat"
	stepOpen       = "open"
	stepRead       = "read"
	stepNotJSON    = "not JSON"
	stepNotObject  = "not an object"
	stepTrailing   = "data after the object"
)

// configError is a config.json that prep cannot read. Step names the check that
// failed. The error holds no path and no text of the file, because the log and the
// answer must show neither.
type configError struct {
	Step string
}

// Error returns the step of the failure.
func (e *configError) Error() string {
	return "read config.json: " + e.Step
}

// checkpointConfig holds the facts of config.json that the recipes check. Each
// key is matched exactly, as Python's json module matches it.
type checkpointConfig struct {
	// ModelType is the top-level model_type. It is "" when the key is absent or
	// is not a string.
	ModelType string
	// TextModelType is text_config.model_type, or ModelType without a text_config.
	// It is "" when text_config is present and is not an object.
	TextModelType string
	// Text is the text config: text_config when it is an object, else the top
	// level. It is nil when text_config is present and is not an object.
	Text map[string]json.RawMessage
	// Quant is the first quantization config found: the top-level
	// quantization_config, then compression_config, then the text config's
	// quantization_config.
	Quant quantFacts
	// TopQuant is the top-level quantization_config alone. Meta's release is
	// judged by this one only.
	TopQuant quantFacts
	// Vision is the top-level vision_config. It is nil when the key is absent, is null, or
	// is not an object. An empty object is not nil.
	Vision map[string]json.RawMessage
}

// quantFacts holds what a quantization config states.
type quantFacts struct {
	// Found is true when a quantization config was found.
	Found bool
	// Method and Algo are quant_method and quant_algo.
	Method, Algo string
	// Format is format.
	Format string
	// GroupFormats lists the format of each config group that has one.
	GroupFormats []string
}

// readCheckpointConfig reads config.json of the checkpoint folder. It opens no
// other file. The file must be a regular file of at most maxConfigBytes, so a
// link or a reparse point is refused. An error is a *configError.
func readCheckpointConfig(dir string) (checkpointConfig, error) {
	path := filepath.Join(dir, "config.json")
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return checkpointConfig{}, &configError{Step: stepMissing}
		}
		return checkpointConfig{}, &configError{Step: stepStat}
	}
	if !fi.Mode().IsRegular() {
		return checkpointConfig{}, &configError{Step: stepNotRegular}
	}
	if fi.Size() > maxConfigBytes {
		return checkpointConfig{}, &configError{Step: stepTooLarge}
	}
	f, err := os.Open(path)
	if err != nil {
		return checkpointConfig{}, &configError{Step: stepOpen}
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return checkpointConfig{}, &configError{Step: stepStat}
	}
	if !opened.Mode().IsRegular() {
		return checkpointConfig{}, &configError{Step: stepNotRegular}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return checkpointConfig{}, &configError{Step: stepRead}
	}
	if len(data) > maxConfigBytes {
		return checkpointConfig{}, &configError{Step: stepTooLarge}
	}
	return parseCheckpointConfig(data)
}

// configStep returns the step of a configError, and "unknown" for any other error.
func configStep(err error) string {
	var ce *configError
	if errors.As(err, &ce) {
		return ce.Step
	}
	return "unknown"
}

// parseCheckpointConfig decodes config.json. The top level must be one object, and
// nothing may follow it. The last of duplicate keys wins, as it does in Python.
// A value of the wrong kind counts as absent, except text_config: the converter
// reads text_config whenever the key is present, so a value that is not an object
// leaves no text config for any recipe to match.
func parseCheckpointConfig(data []byte) (checkpointConfig, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return checkpointConfig{}, &configError{Step: stepNotObject}
		}
		return checkpointConfig{}, &configError{Step: stepNotJSON}
	}
	if top == nil {
		return checkpointConfig{}, &configError{Step: stepNotObject}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return checkpointConfig{}, &configError{Step: stepTrailing}
	}
	cfg := checkpointConfig{
		ModelType:     stringOf(top, "model_type"),
		TextModelType: stringOf(top, "model_type"),
		Text:          top,
	}
	if raw, ok := top["text_config"]; ok {
		text, isObject := decodeObject(raw)
		cfg.Text = text
		cfg.TextModelType = ""
		if isObject {
			cfg.TextModelType = stringOf(text, "model_type")
		}
	}
	cfg.TopQuant, _ = quantOf(top["quantization_config"])
	cfg.Vision, _ = objectOf(top, "vision_config")
	for _, raw := range []json.RawMessage{top["quantization_config"], top["compression_config"], cfg.Text["quantization_config"]} {
		if q, ok := quantOf(raw); ok {
			cfg.Quant = q
			break
		}
	}
	return cfg, nil
}

// quantOf reads a quantization config. It reports false when the value is absent
// or is not an object.
func quantOf(raw json.RawMessage) (quantFacts, bool) {
	m, ok := decodeObject(raw)
	if !ok {
		return quantFacts{}, false
	}
	q := quantFacts{
		Found:  true,
		Method: stringOf(m, "quant_method"),
		Algo:   stringOf(m, "quant_algo"),
		Format: stringOf(m, "format"),
	}
	groups, _ := objectOf(m, "config_groups")
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		group, ok := decodeObject(groups[name])
		if !ok {
			continue
		}
		if format := stringOf(group, "format"); format != "" {
			q.GroupFormats = append(q.GroupFormats, format)
		}
	}
	return q, true
}

// objectOf returns the object under the key. It reports false when the key is
// absent, is null, or is not an object.
func objectOf(m map[string]json.RawMessage, key string) (map[string]json.RawMessage, bool) {
	return decodeObject(m[key])
}

// decodeObject returns the object that the raw JSON value holds. It reports false
// when the value is absent, is null, or is not an object.
func decodeObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

// stringOf returns the string under the key, or "" when the key is absent or is not
// a string.
func stringOf(m map[string]json.RawMessage, key string) string {
	var out string
	if err := json.Unmarshal(m[key], &out); err != nil {
		return ""
	}
	return out
}

// checkConfig returns the code of the first check that the config fails, with its
// detail. It returns "" when the config passes. The detail holds only the keys of
// the rule and the fixed words of the codes. It never holds a value of the file.
func checkConfig(rule ConfigRule, cfg checkpointConfig) (string, map[string]any) {
	if rule.TextModelType != "" && cfg.TextModelType != rule.TextModelType {
		return apitypes.CodePrepRecipeNotForSource, nil
	}
	for _, key := range rule.TextAbsent {
		if _, ok := cfg.Text[key]; ok {
			return apitypes.CodePrepSourceShapeUnsupported, map[string]any{"key": key}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(rule.TextInts)) {
		if !isWholeNumber(cfg.Text[key], rule.TextInts[key]) {
			return apitypes.CodePrepSourceShapeUnsupported, map[string]any{"key": key}
		}
	}
	if rule.Quant == QuantAny || quantAccepted(rule.Quant, cfg) {
		return "", nil
	}
	return apitypes.CodePrepSourceNotNVFP4, map[string]any{
		"need":  needOf(rule.Quant),
		"found": foundOf(cfg),
	}
}

// nvfp4Algo reports whether a Model Optimizer quant_algo names an NVFP4 export. The
// value MIXED_PRECISION is the export of Meta's release. An algo that holds NVFP4 in
// any letter case (NVFP4, W4A16_NVFP4, NVFP4_AWQ) is one too. FP8 and an empty
// value are not.
func nvfp4Algo(algo string) bool {
	return algo == "MIXED_PRECISION" || strings.Contains(strings.ToUpper(algo), "NVFP4")
}

// quantAccepted reports whether config.json states a quantization that the rule
// takes.
func quantAccepted(q Quant, cfg checkpointConfig) bool {
	switch q {
	case QuantNVFP4:
		f := cfg.Quant
		if f.Found && f.Method == "modelopt" && nvfp4Algo(f.Algo) {
			return true
		}
		return f.Found && f.Method == "compressed-tensors" &&
			(f.Format == compressedNVFP4Format || slices.Contains(f.GroupFormats, compressedNVFP4Format))
	case QuantNVFP4ModelOptMixed:
		f := cfg.TopQuant
		return f.Found && f.Method == "modelopt" && f.Algo == "MIXED_PRECISION"
	}
	return false
}

// foundOf returns the word of the detail that says what config.json states: "none"
// when it names no quantization, else "other". A quantization in text_config counts.
func foundOf(cfg checkpointConfig) string {
	if cfg.Quant.Found {
		return apitypes.PrepFoundOther
	}
	return apitypes.PrepFoundNone
}

// needOf returns the word of the detail that names what the recipe takes.
func needOf(q Quant) string {
	if q == QuantNVFP4ModelOptMixed {
		return apitypes.PrepNeedNVFP4ModelOptMixed
	}
	return apitypes.PrepNeedNVFP4
}

// isWholeNumber reports whether the raw JSON value is a number equal to want. A
// value of another kind, or a missing value, is not. 48.0 equals 48 and passes.
// The converter reads these keys with int(), so it would also take "48" and 48.5
// as 48. Prep refuses them anyway: a real config writes whole numbers. The check
// is stricter than the converter here, and only for these keys.
func isWholeNumber(raw json.RawMessage, want int64) bool {
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return false
	}
	return f == float64(want)
}
