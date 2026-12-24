package prep

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// visionOf returns the vision_config object of visionMembers, with the members of extra
// added. A member of extra replaces the member of the same name, as the last of duplicate
// keys does in Python's json module. The extra text may be "".
func visionOf(t *testing.T, extra string) map[string]json.RawMessage {
	t.Helper()
	text := "{" + visionMembers
	if extra != "" {
		text += "," + extra
	}
	vision, ok := decodeObject(json.RawMessage(text + "}"))
	if !ok {
		t.Fatalf("the invented vision_config is not an object: %s", text)
	}
	return vision
}

// visionWithout returns the vision_config object of visionMembers without the member of key.
func visionWithout(t *testing.T, key string) map[string]json.RawMessage {
	t.Helper()
	vision := visionOf(t, "")
	delete(vision, key)
	return vision
}

// preprocessorFolder returns a checkpoint folder whose preprocessor_config.json holds text.
func preprocessorFolder(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "preprocessor_config.json"), text)
	return dir
}

// utf16LE returns the text in UTF-16 little endian, without a byte-order mark. The text is ASCII.
func utf16LE(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		b.WriteByte(text[i])
		b.WriteByte(0)
	}
	return b.String()
}

// TestCheckVisionConfig checks that each part of the vision rule refuses a vision_config
// that the converter does not take, and names the key of the part.
func TestCheckVisionConfig(t *testing.T) {
	rule := qwen35Vision()
	type refusal struct {
		name   string
		vision map[string]json.RawMessage
		code   string
		key    string
	}
	tests := []refusal{
		{name: "no vision_config", vision: nil, code: apitypes.CodePrepSourceVisionMissing},
		{name: "another model_type", vision: visionOf(t, `"model_type":"qwen2_vl"`), code: apitypes.CodePrepSourceVisionUnsupported, key: "model_type"},
		{name: "a model_type that is missing", vision: visionWithout(t, "model_type"), code: apitypes.CodePrepSourceVisionUnsupported, key: "model_type"},
		{name: "deepstack layers", vision: visionOf(t, `"deepstack_visual_indexes":[8]`), code: apitypes.CodePrepSourceVisionUnsupported, key: "deepstack_visual_indexes"},
		{name: "deepstack as a number", vision: visionOf(t, `"deepstack_visual_indexes":1`), code: apitypes.CodePrepSourceVisionUnsupported, key: "deepstack_visual_indexes"},
		{name: "a negative out_hidden_size", vision: visionOf(t, `"out_hidden_size":-1`), code: apitypes.CodePrepSourceVisionUnsupported, key: "out_hidden_size"},
		{name: "a patch_size above 32 bits", vision: visionOf(t, `"patch_size":4294967296`), code: apitypes.CodePrepSourceVisionUnsupported, key: "patch_size"},
		{name: "a gelu activation", vision: visionOf(t, `"hidden_act":"gelu"`), code: apitypes.CodePrepSourceVisionUnsupported, key: "hidden_act"},
		{name: "a missing activation", vision: visionWithout(t, "hidden_act"), code: apitypes.CodePrepSourceVisionUnsupported, key: "hidden_act"},
		{name: "a temporal patch of 3", vision: visionOf(t, `"temporal_patch_size":3`), code: apitypes.CodePrepSourceVisionUnsupported, key: "temporal_patch_size"},
		{name: "a missing temporal patch", vision: visionWithout(t, "temporal_patch_size"), code: apitypes.CodePrepSourceVisionUnsupported, key: "temporal_patch_size"},
	}
	for _, key := range rule.Counts {
		tests = append(tests,
			refusal{name: "a missing " + key, vision: visionWithout(t, key), code: apitypes.CodePrepSourceVisionUnsupported, key: key},
			refusal{name: key + " as null", vision: visionOf(t, fmt.Sprintf(`%q:null`, key)), code: apitypes.CodePrepSourceVisionUnsupported, key: key},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail := checkVisionConfig(rule, tt.vision)
			if code != tt.code {
				t.Fatalf("checkVisionConfig code = %q, want %q", code, tt.code)
			}
			var want map[string]any
			if tt.key != "" {
				want = map[string]any{"key": tt.key}
			}
			if !reflect.DeepEqual(detail, want) {
				t.Errorf("detail = %v, want %v", detail, want)
			}
		})
	}
}

// TestCheckVisionConfigTakesWhatTheConverterTakes checks the values that the converter takes
// in another form than the usual one. Each of them passes.
func TestCheckVisionConfigTakesWhatTheConverterTakes(t *testing.T) {
	rule := qwen35Vision()
	tests := []struct {
		name   string
		vision map[string]json.RawMessage
	}{
		{name: "the good config", vision: visionOf(t, "")},
		{name: "a depth of 2.0", vision: visionOf(t, `"depth":2.0`)},
		{name: "a depth of 2.9", vision: visionOf(t, `"depth":2.9`)},
		{name: "a depth of true", vision: visionOf(t, `"depth":true`)},
		{name: "a depth of the string 2", vision: visionOf(t, `"depth":"2"`)},
		{name: "a temporal patch of 2.9", vision: visionOf(t, `"temporal_patch_size":2.9`)},
		{name: "an empty deepstack list", vision: visionOf(t, `"deepstack_visual_indexes":[]`)},
		{name: "a null deepstack", vision: visionOf(t, `"deepstack_visual_indexes":null`)},
		{name: "a deepstack of 0", vision: visionOf(t, `"deepstack_visual_indexes":0`)},
		{name: "a deepstack of false", vision: visionOf(t, `"deepstack_visual_indexes":false`)},
		{name: "no deepstack key", vision: visionWithout(t, "deepstack_visual_indexes")},
	}
	for _, mt := range rule.ModelTypes {
		tests = append(tests, struct {
			name   string
			vision map[string]json.RawMessage
		}{name: "model_type " + mt, vision: visionOf(t, fmt.Sprintf(`"model_type":%q`, mt))})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail := checkVisionConfig(rule, tt.vision)
			if code != "" || detail != nil {
				t.Errorf("checkVisionConfig = (%q, %v), want a pass", code, detail)
			}
		})
	}
}

// TestCheckPreprocessor checks that a preprocessor file the converter cannot use is refused.
// A file that is not an object is refused with the empty key. Any other refusal names its key.
func TestCheckPreprocessor(t *testing.T) {
	rule := qwen35Vision()
	tests := []struct {
		name string
		text string
		key  string
	}{
		{name: "an empty file", text: "", key: ""},
		{name: "a web page", text: "<!DOCTYPE html><html></html>", key: ""},
		{name: "a pointer text", text: "version https://example.invalid/spec/v1\noid sha256:0\nsize 1\n", key: ""},
		{name: "a list", text: `[{"image_mean":[0.5],"image_std":[0.5]}]`, key: ""},
		{name: "an object that is cut", text: `{"image_mean":[0.5],"image_std":[0.5]`, key: ""},
		{name: "a missing image_mean", text: `{"image_std":[0.5]}`, key: "image_mean"},
		{name: "a null image_mean", text: `{"image_mean":null,"image_std":[0.5]}`, key: "image_mean"},
		{name: "a number as image_mean", text: `{"image_mean":0.5,"image_std":[0.5]}`, key: "image_mean"},
		{name: "a list in a list", text: `{"image_mean":[[0.5]],"image_std":[0.5]}`, key: "image_mean"},
		{name: "a null in image_mean", text: `{"image_mean":[null],"image_std":[0.5]}`, key: "image_mean"},
		{name: "a missing image_std", text: `{"image_mean":[0.5]}`, key: "image_std"},
		{name: "a null in image_std", text: `{"image_mean":[0.5],"image_std":[null]}`, key: "image_std"},
		// The converter reads the file as UTF-8 text and parses it (checkpoint_qwen35.py, line 587),
		// so these encodings fail in the converter, and the refusal is kept.
		{name: "a UTF-8 byte-order mark before the object", text: "\xEF\xBB\xBF" + goodPreprocessor, key: ""},
		{name: "UTF-16 little endian with its mark", text: "\xFF\xFE" + utf16LE(goodPreprocessor), key: ""},
		{name: "UTF-16 little endian without a mark", text: utf16LE(goodPreprocessor), key: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail := checkPreprocessor(preprocessorFolder(t, tt.text), rule)
			if code != apitypes.CodePrepSourcePreprocessorInvalid {
				t.Fatalf("checkPreprocessor code = %q, want %s", code, apitypes.CodePrepSourcePreprocessorInvalid)
			}
			want := map[string]any{"file": "preprocessor_config.json", "key": tt.key}
			if !reflect.DeepEqual(detail, want) {
				t.Errorf("detail = %v, want %v", detail, want)
			}
		})
	}
}

// TestCheckPreprocessorTakesWhatTheConverterTakes checks the preprocessor files that the
// converter takes in another form, and the files that prep cannot judge. Each of them passes.
func TestCheckPreprocessorTakesWhatTheConverterTakes(t *testing.T) {
	rule := qwen35Vision()
	tests := []struct {
		name string
		dir  func(t *testing.T) string
	}{
		{name: "the good file", dir: func(t *testing.T) string { return preprocessorFolder(t, goodPreprocessor) }},
		{name: "more keys", dir: func(t *testing.T) string {
			return preprocessorFolder(t, `{"image_mean":[0.5,0.5,0.5],"image_std":[0.5,0.5,0.5],"resample":3}`)
		}},
		{name: "empty lists", dir: func(t *testing.T) string { return preprocessorFolder(t, `{"image_mean":[],"image_std":[]}`) }},
		{name: "a string in a list", dir: func(t *testing.T) string {
			return preprocessorFolder(t, `{"image_mean":["0.5"],"image_std":[0.5]}`)
		}},
		{name: "NaN, which Python reads", dir: func(t *testing.T) string {
			return preprocessorFolder(t, `{"image_mean":[NaN],"image_std":[0.5]}`)
		}},
		{name: "a file above the limit", dir: func(t *testing.T) string {
			return preprocessorFolder(t, strings.Repeat(" ", maxConfigBytes+1))
		}},
		{name: "a missing file", dir: func(t *testing.T) string { return t.TempDir() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail := checkPreprocessor(tt.dir(t), rule)
			if code != "" || detail != nil {
				t.Errorf("checkPreprocessor = (%q, %v), want a pass", code, detail)
			}
		})
	}
}

// TestVisionRuleIsZeroOnlyWhenItChecksNothing checks that a zero rule passes any vision part,
// and that the Qwen3.5 rule checks one.
func TestVisionRuleIsZeroOnlyWhenItChecksNothing(t *testing.T) {
	if code, detail := checkVisionConfig(VisionRule{}, nil); code != "" || detail != nil {
		t.Errorf("a zero rule refused a missing vision part: (%q, %v)", code, detail)
	}
	if code, _ := checkPreprocessor(t.TempDir(), VisionRule{}); code != "" {
		t.Errorf("a zero rule refused a folder with no preprocessor file: %q", code)
	}
	if qwen35Vision().isZero() {
		t.Errorf("the Qwen3.5 rule is zero, so it checks nothing")
	}
}
