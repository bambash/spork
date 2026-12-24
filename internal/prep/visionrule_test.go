package prep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

// visionTensors returns the tensors of an invented header of a checkpoint: the head and the
// draft layer that the other checks read, two blocks of the vision part, and the other vision
// tensors. Each tensor is BF16 with the shape of one value, except the patch tensor, which has
// the shape that the converter takes.
func visionTensors() map[string]map[string]any {
	tensors := map[string]map[string]any{}
	add := func(name string, shape ...int) {
		tensors[name] = map[string]any{"dtype": "BF16", "shape": shape, "data_offsets": []int{0, 4}}
	}
	add("lm_head.weight", 1)
	add("mtp.norm.weight", 1)
	for _, block := range []string{"0", "1"} {
		prefix := "model.visual.blocks." + block + "."
		add(prefix+"attn.qkv.weight", 1)
		add(prefix+"attn.qkv.bias", 1)
		add(prefix+"attn.proj.weight", 1)
		add(prefix+"attn.proj.bias", 1)
		add(prefix+"mlp.linear_fc1.weight", 1)
		add(prefix+"mlp.linear_fc1.bias", 1)
		add(prefix+"mlp.linear_fc2.weight", 1)
		add(prefix+"mlp.linear_fc2.bias", 1)
		add(prefix+"norm1.weight", 1)
		add(prefix+"norm1.bias", 1)
		add(prefix+"norm2.weight", 1)
		add(prefix+"norm2.bias", 1)
	}
	add("model.visual.merger.norm.weight", 1)
	add("model.visual.merger.norm.bias", 1)
	add("model.visual.merger.linear_fc1.weight", 1)
	add("model.visual.merger.linear_fc1.bias", 1)
	add("model.visual.merger.linear_fc2.weight", 1)
	add("model.visual.merger.linear_fc2.bias", 1)
	add("model.visual.patch_embed.proj.bias", 1)
	add("model.visual.pos_embed.weight", 1)
	add("model.visual.patch_embed.proj.weight", 32, 3, 2, 16, 16)
	return tensors
}

// visionHeader returns the header text of visionTensors, after edit has changed them. A nil
// edit keeps them as they are.
func visionHeader(t *testing.T, edit func(tensors map[string]map[string]any)) string {
	t.Helper()
	tensors := visionTensors()
	if edit != nil {
		edit(tensors)
	}
	out, err := json.Marshal(tensors)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// setDType returns an edit that gives every tensor the type dtype.
func setDType(dtype string) func(map[string]map[string]any) {
	return func(tensors map[string]map[string]any) {
		for _, tensor := range tensors {
			tensor["dtype"] = dtype
		}
	}
}

// visionFolder makes a checkpoint folder whose weights files hold the header texts, and
// returns it as a source folder.
func visionFolder(t *testing.T, files map[string]string) *sourceFolder {
	t.Helper()
	dir := t.TempDir()
	writeWeights(t, dir, files)
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// visionNames returns the names of the vision part of visionTensors, sorted.
func visionNames() []string {
	var names []string
	for name := range visionTensors() {
		if strings.HasPrefix(name, "model.visual.") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// TestVisionTensorsOfTheConverterPass checks that a checkpoint whose vision tensors the
// converter reads has no refusal, whatever the type of the tensors is, and whichever weights
// file holds them.
func TestVisionTensorsOfTheConverterPass(t *testing.T) {
	vision := visionOf(t, "")
	shard := "model-00001-of-00001.safetensors"
	tests := []struct {
		name  string
		files map[string]string
	}{
		{name: "BF16", files: map[string]string{shard: visionHeader(t, nil)}},
		{name: "F32", files: map[string]string{shard: visionHeader(t, setDType("F32"))}},
		{name: "I64", files: map[string]string{shard: visionHeader(t, setDType("I64"))}},
		{name: "in another file", files: map[string]string{
			shard:                      tensorHeader("lm_head.weight"),
			"model-visual.safetensors": visionHeader(t, nil),
		}},
		{name: "in tensors/", files: map[string]string{
			shard:                              tensorHeader("lm_head.weight"),
			"tensors/model-visual.safetensors": visionHeader(t, nil),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail, err := checkVisionTensors(context.Background(), visionFolder(t, tt.files), qwen35Vision(), vision)
			if code != "" || detail != nil || err != nil {
				t.Errorf("checkVisionTensors = (%q, %v, %v), want a pass", code, detail, err)
			}
		})
	}
}

// TestVisionTensorIsMissingFromEveryName checks that each name of the vision part is needed:
// a checkpoint without it is refused, and the detail names the tensor and no file.
func TestVisionTensorIsMissingFromEveryName(t *testing.T) {
	vision := visionOf(t, "")
	for _, name := range visionNames() {
		t.Run(name, func(t *testing.T) {
			header := visionHeader(t, func(tensors map[string]map[string]any) { delete(tensors, name) })
			f := visionFolder(t, map[string]string{"model-00001-of-00001.safetensors": header})
			code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), vision)
			want := map[string]any{"tensor": name, "problem": apitypes.PrepTensorMissing, "file": ""}
			if err != nil || code != apitypes.CodePrepSourceVisionTensor || !reflect.DeepEqual(detail, want) {
				t.Errorf("checkVisionTensors = (%q, %v, %v), want %v", code, detail, err, want)
			}
		})
	}
}

// TestVisionTensorOfAnotherTypeIsRefused checks that a tensor of a type the converter does
// not read is refused, and that the detail names the tensor and its file.
func TestVisionTensorOfAnotherTypeIsRefused(t *testing.T) {
	const name = "model.visual.blocks.1.norm2.bias"
	for _, dtype := range []string{"F16", "F8_E4M3", "U8"} {
		t.Run(dtype, func(t *testing.T) {
			header := visionHeader(t, func(tensors map[string]map[string]any) { tensors[name]["dtype"] = dtype })
			f := visionFolder(t, map[string]string{"model-00001-of-00001.safetensors": header})
			code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), visionOf(t, ""))
			want := map[string]any{"tensor": name, "problem": apitypes.PrepTensorType, "file": "model-00001-of-00001.safetensors"}
			if err != nil || code != apitypes.CodePrepSourceVisionTensor || !reflect.DeepEqual(detail, want) {
				t.Errorf("checkVisionTensors = (%q, %v, %v), want %v", code, detail, err, want)
			}
		})
	}
}

// TestPatchTensorOfAnotherShapeIsRefused checks the shape of the patch tensor: five dimensions,
// with 2 in the third. Another shape is refused, and the detail names the tensor and its file.
func TestPatchTensorOfAnotherShapeIsRefused(t *testing.T) {
	const name = "model.visual.patch_embed.proj.weight"
	shapes := [][]int{{32, 3, 2, 16}, {32, 3, 1, 16, 16}, {32, 3, 2, 16, 16, 1}}
	for _, shape := range shapes {
		t.Run(fmt.Sprint(shape), func(t *testing.T) {
			header := visionHeader(t, func(tensors map[string]map[string]any) { tensors[name]["shape"] = shape })
			f := visionFolder(t, map[string]string{"model-00001-of-00001.safetensors": header})
			code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), visionOf(t, ""))
			want := map[string]any{"tensor": name, "problem": apitypes.PrepTensorShape, "file": "model-00001-of-00001.safetensors"}
			if err != nil || code != apitypes.CodePrepSourceVisionTensor || !reflect.DeepEqual(detail, want) {
				t.Errorf("checkVisionTensors = (%q, %v, %v), want %v", code, detail, err, want)
			}
		})
	}
}

// TestVisionTensorsAreNotJudged checks the cases where a vision tensor seems to be missing,
// but the check cannot read every file that may hold it. Each case passes: a checkpoint that
// the converter takes is never refused.
func TestVisionTensorsAreNotJudged(t *testing.T) {
	const shard = "model-00001-of-00001.safetensors"
	const patchTensor = "model.visual.patch_embed.proj.weight"
	// missingMerger is a shard that lacks one vision tensor, so a judged check would refuse it.
	missingMerger := visionHeader(t, func(tensors map[string]map[string]any) {
		delete(tensors, "model.visual.merger.norm.weight")
	})
	tests := []struct {
		name    string
		files   map[string]string
		vision  map[string]json.RawMessage
		prepare func(f *sourceFolder)
	}{
		{name: "a damaged header", files: map[string]string{shard: `{"lm_head.weight":`}},
		{name: "a file that does not open", files: map[string]string{shard: missingMerger}, prepare: func(f *sourceFolder) {
			f.openFile = func(string) (io.ReadCloser, int64, error) { return nil, 0, errors.New("cannot open") }
		}},
		{name: "a name in two files", files: map[string]string{
			shard:                      missingMerger,
			"model-visual.safetensors": tensorHeader("model.visual.blocks.0.norm1.weight"),
		}},
		{name: "a budget that runs out", files: map[string]string{shard: missingMerger}, prepare: func(f *sourceFolder) {
			f.headerBudget = int64(len(missingMerger)) - 1
		}},
		{name: "a depth that is a string", files: map[string]string{shard: missingMerger}, vision: visionOf(t, `"depth":"2"`)},
		// A tensor entry that cannot be read as a tensor of the header is not judged, so the
		// checkpoint passes. The patch tensor carries each defect, because its shape is read.
		{name: "a tensor without a dtype", files: map[string]string{shard: visionHeader(t, func(ts map[string]map[string]any) {
			delete(ts[patchTensor], "dtype")
		})}},
		{name: "a tensor without a shape", files: map[string]string{shard: visionHeader(t, func(ts map[string]map[string]any) {
			delete(ts[patchTensor], "shape")
		})}},
		{name: "a dtype that is a number", files: map[string]string{shard: visionHeader(t, func(ts map[string]map[string]any) {
			ts[patchTensor]["dtype"] = 16
		})}},
		{name: "a shape that is a string", files: map[string]string{shard: visionHeader(t, func(ts map[string]map[string]any) {
			ts[patchTensor]["shape"] = "32,3,2,16,16"
		})}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := visionFolder(t, tt.files)
			if tt.prepare != nil {
				tt.prepare(f)
			}
			vision := tt.vision
			if vision == nil {
				vision = visionOf(t, "")
			}
			code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), vision)
			if code != "" || detail != nil || err != nil {
				t.Errorf("checkVisionTensors = (%q, %v, %v), want a pass", code, detail, err)
			}
		})
	}
}

// TestVisionTensorCheckIgnoresABrokenLink checks that a link to a missing weights file is not
// judged as an absent name. The test is skipped where the system allows no symbolic link.
func TestVisionTensorCheckIgnoresABrokenLink(t *testing.T) {
	dir := t.TempDir()
	writeWeights(t, dir, map[string]string{"model-00001-of-00001.safetensors": visionHeader(t, func(tensors map[string]map[string]any) {
		delete(tensors, "model.visual.merger.norm.weight")
	})})
	if err := os.Symlink(filepath.Join(dir, "missing.bin"), filepath.Join(dir, "model-visual.safetensors")); err != nil {
		t.Skipf("the system does not allow a symbolic link: %v", err)
	}
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), visionOf(t, ""))
	if code != "" || detail != nil || err != nil {
		t.Errorf("checkVisionTensors = (%q, %v, %v), want a pass", code, detail, err)
	}
}

// TestVisionTensorCheckStopsWhenItIsCanceled checks that a canceled context is an error, so the
// caller neither refuses nor passes the checkpoint.
func TestVisionTensorCheckStopsWhenItIsCanceled(t *testing.T) {
	f := visionFolder(t, map[string]string{"model-00001-of-00001.safetensors": visionHeader(t, nil)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, detail, err := checkVisionTensors(ctx, f, qwen35Vision(), visionOf(t, ""))
	if !errors.Is(err, context.Canceled) || code != "" || detail != nil {
		t.Errorf("checkVisionTensors = (%q, %v, %v), want the cancellation and no refusal", code, detail, err)
	}
}

// TestVisionTensorCheckEndsWithALargeDepth checks that a depth of 4294967295 stops at the first
// block that the files do not hold. A loop that ran every block would not finish in the time.
func TestVisionTensorCheckEndsWithALargeDepth(t *testing.T) {
	f := visionFolder(t, map[string]string{"model-00001-of-00001.safetensors": visionHeader(t, nil)})
	vision := visionOf(t, `"depth":4294967295`)
	type result struct {
		code   string
		detail map[string]any
		err    error
	}
	done := make(chan result, 1)
	go func() {
		code, detail, err := checkVisionTensors(context.Background(), f, qwen35Vision(), vision)
		done <- result{code, detail, err}
	}()
	select {
	case got := <-done:
		want := map[string]any{"tensor": "model.visual.blocks.2.attn.qkv.weight", "problem": apitypes.PrepTensorMissing, "file": ""}
		if got.err != nil || got.code != apitypes.CodePrepSourceVisionTensor || !reflect.DeepEqual(got.detail, want) {
			t.Errorf("checkVisionTensors = (%q, %v, %v), want %v", got.code, got.detail, got.err, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("checkVisionTensors did not end: the loop runs every block of the depth")
	}
}

// TestTheHeaderChecksShareOneBudget checks that the draft-head check and the vision check read
// one budget of a folder: each read lowers the budget that the other check sees.
func TestTheHeaderChecksShareOneBudget(t *testing.T) {
	shard := visionHeader(t, nil)
	aux := tensorHeader("mtp.norm.weight")
	f := visionFolder(t, map[string]string{
		"model-00001-of-00001.safetensors": shard,
		"model-auxiliary.safetensors":      aux,
	})
	if code, _, err := checkDraftHead(context.Background(), f, "mtp."); code != "" || err != nil {
		t.Fatalf("checkDraftHead = (%q, %v), want a pass", code, err)
	}
	afterDraft := int64(maxTensorHeaders) - f.headerBudget
	if want := int64(len(shard) + len(aux)); afterDraft != want {
		t.Errorf("the draft-head check spent %d bytes, want %d: its reads count", afterDraft, want)
	}
	if code, _, err := checkVisionTensors(context.Background(), f, qwen35Vision(), visionOf(t, "")); code != "" || err != nil {
		t.Fatalf("checkVisionTensors = (%q, %v), want a pass", code, err)
	}
	if spent := int64(maxTensorHeaders) - f.headerBudget; spent != afterDraft+int64(len(shard)+len(aux)) {
		t.Errorf("the two checks spent %d bytes, want %d: the vision check starts from the draft-head budget", spent, afterDraft+int64(len(shard)+len(aux)))
	}
}
