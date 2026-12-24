package prep

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/bambash/spork/internal/api/apitypes"
)

// VisionRule is what the converter needs for the vision part of a checkpoint. The converter
// reads all of it after it wrote the largest section. The zero value checks nothing.
type VisionRule struct {
	// ModelTypes lists the values of vision_config.model_type that the converter takes.
	ModelTypes []string
	// Falsy is the key of vision_config that must be absent or empty.
	Falsy string
	// Counts lists the keys of vision_config that the converter reads as a whole number
	// and stores in 32 bits without a sign.
	Counts []string
	// HiddenAct is the value of vision_config.hidden_act.
	HiddenAct string
	// TemporalPatch is the value of vision_config.temporal_patch_size.
	TemporalPatch float64
	// Preprocessor is the file that holds NumberLists.
	Preprocessor string
	// NumberLists lists the keys of Preprocessor that must hold a list of numbers.
	NumberLists []string
	// Depth is the key of vision_config that holds the number of blocks.
	Depth string
	// Prefix starts the name of every vision tensor.
	Prefix string
	// BlockTensors lists the names in each block, after Prefix and "blocks.N.".
	BlockTensors []string
	// Tensors lists the other names, after Prefix.
	Tensors []string
	// PatchTensor is the name after Prefix of the tensor with 5 dimensions and 2 in the third.
	PatchTensor string
	// Types lists the types that the converter reads.
	Types []string
}

// isZero reports whether the rule checks nothing.
func (v VisionRule) isZero() bool { return len(v.ModelTypes) == 0 }

// clone returns a copy whose slices the caller may change.
func (v VisionRule) clone() VisionRule {
	v.ModelTypes = slices.Clone(v.ModelTypes)
	v.Counts = slices.Clone(v.Counts)
	v.NumberLists = slices.Clone(v.NumberLists)
	v.BlockTensors = slices.Clone(v.BlockTensors)
	v.Tensors = slices.Clone(v.Tensors)
	v.Types = slices.Clone(v.Types)
	return v
}

// qwen35Vision returns the rule of mmproj (checkpoint_qwen35.py, lines 578 to 604). Each
// key and each value is the one that the function reads.
func qwen35Vision() VisionRule {
	return VisionRule{
		ModelTypes: []string{"qwen3_5_vision", "qwen3_5_moe_vision", "qwen3_5_moe", "qwen3_5",
			"qwen4_vision", "qwen4_moe_vision", "qwen4_exp_vision"},
		Falsy: "deepstack_visual_indexes",
		Counts: []string{"out_hidden_size", "patch_size", "hidden_size", "intermediate_size",
			"depth", "num_heads", "spatial_merge_size"},
		HiddenAct:     "gelu_pytorch_tanh",
		TemporalPatch: 2,
		Preprocessor:  "preprocessor_config.json",
		NumberLists:   []string{"image_mean", "image_std"},
		Depth:         "depth",
		Prefix:        "model.visual.",
		BlockTensors: []string{
			"attn.qkv.weight", "attn.qkv.bias", "attn.proj.weight", "attn.proj.bias",
			"mlp.linear_fc1.weight", "mlp.linear_fc1.bias", "mlp.linear_fc2.weight", "mlp.linear_fc2.bias",
			"norm1.weight", "norm1.bias", "norm2.weight", "norm2.bias",
		},
		Tensors: []string{
			"merger.norm.weight", "merger.norm.bias",
			"merger.linear_fc1.weight", "merger.linear_fc1.bias",
			"merger.linear_fc2.weight", "merger.linear_fc2.bias",
			"patch_embed.proj.bias", "pos_embed.weight",
		},
		PatchTensor: "patch_embed.proj.weight",
		Types:       []string{"BF16", "F32", "I64"},
	}
}

// numberState says what Python's int() does with a JSON value.
type numberState int

const (
	// numberBad is a value that int() refuses, or a missing value.
	numberBad numberState = iota
	// numberOK is a value that int() takes.
	numberOK
	// numberUnknown is a value that prep does not judge. Python's int() takes some strings.
	numberUnknown
)

// pythonInt returns the value that Python's int() gives for the raw JSON value. The number
// counts only with numberOK.
func pythonInt(raw json.RawMessage) (float64, numberState) {
	if len(raw) == 0 {
		return 0, numberBad
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, numberUnknown // a number that is too large for a float64
	}
	switch x := v.(type) {
	case float64:
		return math.Trunc(x), numberOK
	case bool:
		if x {
			return 1, numberOK
		}
		return 0, numberOK
	case string:
		return 0, numberUnknown
	}
	return 0, numberBad
}

// pythonTruthy reports whether Python takes the raw JSON value as true. A missing value and
// a value that prep cannot decode are not.
func pythonTruthy(raw json.RawMessage) bool {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}

// checkVisionConfig returns the refusal of a vision_config that the converter does not take.
// A nil vision is a checkpoint without a vision part (D1661).
func checkVisionConfig(rule VisionRule, vision map[string]json.RawMessage) (string, map[string]any) {
	if rule.isZero() {
		return "", nil
	}
	if vision == nil {
		return apitypes.CodePrepSourceVisionMissing, nil
	}
	refuse := func(key string) (string, map[string]any) {
		return apitypes.CodePrepSourceVisionUnsupported, map[string]any{"key": key}
	}
	if !slices.Contains(rule.ModelTypes, stringOf(vision, "model_type")) {
		return refuse("model_type")
	}
	if pythonTruthy(vision[rule.Falsy]) {
		return refuse(rule.Falsy)
	}
	for _, key := range rule.Counts {
		n, state := pythonInt(vision[key])
		if state == numberBad || state == numberOK && (n < 0 || n > math.MaxUint32) {
			return refuse(key)
		}
	}
	if stringOf(vision, "hidden_act") != rule.HiddenAct {
		return refuse("hidden_act")
	}
	n, state := pythonInt(vision["temporal_patch_size"])
	if state == numberBad || state == numberOK && n != rule.TemporalPatch {
		return refuse("temporal_patch_size")
	}
	return "", nil
}

// checkPreprocessor returns the refusal of a preprocessor file that the converter cannot use.
// A file that cannot be read, or that is above the limit, passes: prep cannot judge it.
func checkPreprocessor(dir string, rule VisionRule) (string, map[string]any) {
	if rule.isZero() {
		return "", nil
	}
	data, ok := readSmallFile(filepath.Join(dir, rule.Preprocessor))
	if !ok {
		return "", nil
	}
	refuse := func(key string) (string, map[string]any) {
		return apitypes.CodePrepSourcePreprocessorInvalid, map[string]any{"file": rule.Preprocessor, "key": key}
	}
	// The converter reads the file as UTF-8 text and parses the text (checkpoint_qwen35.py,
	// line 587), so a byte-order mark or another encoding fails there too. Any text that
	// does not start an object fails in the converter: as JSON, or when it reads the first key.
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) {
		return refuse("")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		// Python's json module takes these two words as numbers, and Go does not.
		if bytes.Contains(data, []byte("NaN")) || bytes.Contains(data, []byte("Infinity")) {
			return "", nil
		}
		return refuse("")
	}
	for _, key := range rule.NumberLists {
		if !maybeNumbers(top[key]) {
			return refuse(key)
		}
	}
	return "", nil
}

// maybeNumbers reports whether Python can read the raw value as [float(x) for x in value].
// A string, or an object, can pass there, so prep does not judge it.
func maybeNumbers(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return true
	}
	switch x := v.(type) {
	case string, map[string]any:
		return true
	case []any:
		for _, item := range x {
			switch item.(type) {
			case float64, bool, string:
			default:
				return false
			}
		}
		return true
	}
	return false
}

// readSmallFile returns the bytes of a regular file of at most maxConfigBytes. It follows a
// link, as a model cache needs.
func readSmallFile(path string) ([]byte, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxConfigBytes {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return nil, false
	}
	return data, true
}

// checkVisionTensors returns the refusal of the first vision tensor that the converter cannot
// use, in the order that the converter reads them (checkpoint_qwen35.py, lines 607 to 621).
// It passes when a header cannot be judged, and it returns an error when ctx is canceled.
func checkVisionTensors(ctx context.Context, f *sourceFolder, rule VisionRule, vision map[string]json.RawMessage) (string, map[string]any, error) {
	if rule.isZero() {
		return "", nil, nil
	}
	if err := ctx.Err(); err != nil {
		return "", nil, fmt.Errorf("check vision tensors: %w", err)
	}
	depth, state := pythonInt(vision[rule.Depth])
	if state != numberOK {
		return "", nil, nil
	}
	tensors, err := f.tensorsWithPrefix(ctx, rule.Prefix)
	if errors.Is(err, errHeaderNotJudged) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	refuse := func(name, problem, file string) (string, map[string]any) {
		return apitypes.CodePrepSourceVisionTensor, map[string]any{
			"tensor": name, "problem": problem, "file": safeDetailName(file),
		}
	}
	// problemOf returns "" for a tensor that the converter reads.
	problemOf := func(name string) string {
		t, ok := tensors[name]
		switch {
		case !ok:
			return apitypes.PrepTensorMissing
		case !slices.Contains(rule.Types, t.DType):
			return apitypes.PrepTensorType
		}
		return ""
	}
	// A large depth ends at the first block that the files do not hold.
	for block := int64(0); block < int64(depth); block++ {
		for _, part := range rule.BlockTensors {
			name := fmt.Sprintf("%sblocks.%d.%s", rule.Prefix, block, part)
			if problem := problemOf(name); problem != "" {
				code, detail := refuse(name, problem, tensors[name].File)
				return code, detail, nil
			}
		}
	}
	for _, part := range append(slices.Clone(rule.Tensors), rule.PatchTensor) {
		name := rule.Prefix + part
		if problem := problemOf(name); problem != "" {
			code, detail := refuse(name, problem, tensors[name].File)
			return code, detail, nil
		}
	}
	patch := rule.Prefix + rule.PatchTensor
	if s := tensors[patch].Shape; len(s) != 5 || s[2] != 2 {
		code, detail := refuse(patch, apitypes.PrepTensorShape, tensors[patch].File)
		return code, detail, nil
	}
	return "", nil, nil
}
