package checkpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// readFolder reads a checkpoint folder that holds the given JSON files and
// one weight file.
func readFolder(t *testing.T, files map[string]string) *Info {
	t.Helper()
	all := map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": weightFile(nil, ternShardOne()...)}
	for name, text := range files {
		all[name] = []byte(text)
	}
	info, err := Read(t.Context(), writeFolder(t, all))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return info
}

func TestReadVisionOrigin(t *testing.T) {
	const audio = `{"feature_extractor_type": "TernFeatureExtractor", "feature_size": 80, "sampling_rate": 16000}`
	tests := []struct {
		name  string
		files map[string]string
		want  bool
		from  Origin
	}{
		{"no sign", map[string]string{"config.json": `{"model_type": "tern"}`}, false, OriginUnknown},
		{"a vision config", map[string]string{"config.json": `{"vision_config": {"image_size": 448}}`}, true, OriginMetadata},
		{"a vision config under a thinker config", map[string]string{"config.json": `{"thinker_config": {"vision_config": {}}}`}, true, OriginMetadata},
		{"a key that names a vision tower", map[string]string{"config.json": `{"mm_vision_tower": "tern/vit-large"}`}, true, OriginMetadata},
		{"a vision config of null", map[string]string{"config.json": `{"vision_config": null}`}, false, OriginUnknown},
		{"an image processor", map[string]string{"preprocessor_config.json": `{"image_processor_type": "TernImageProcessor"}`}, true, OriginMetadata},
		{"a processor with the mean of its images", map[string]string{"preprocessor_config.json": `{"do_normalize": true, "image_mean": [0.5, 0.5, 0.5]}`}, true, OriginMetadata},
		{"a processor with the deviation of its images", map[string]string{"preprocessor_config.json": `{"image_std": [0.5, 0.5, 0.5]}`}, true, OriginMetadata},
		{"an older image processor", map[string]string{"preprocessor_config.json": `{"feature_extractor_type": "TernFeatureExtractor", "image_mean": [0.5]}`}, true, OriginMetadata},
		{"a processor for images and audio", map[string]string{"preprocessor_config.json": `{"image_processor_type": "TernImageProcessor", "sampling_rate": 16000}`}, true, OriginMetadata},
		{"a processor that does not say what it prepares", map[string]string{"preprocessor_config.json": `{"do_resize": true, "size": 224}`}, true, OriginFileName},
		{"an empty processor config", map[string]string{"preprocessor_config.json": `{}`}, true, OriginFileName},
		{"a processor with keys of null", map[string]string{"preprocessor_config.json": `{"image_processor_type": null, "sampling_rate": null}`}, true, OriginFileName},
		{"a feature extractor for audio", map[string]string{"preprocessor_config.json": audio}, false, OriginUnknown},
		{"a processor with a sampling rate", map[string]string{"preprocessor_config.json": `{"sampling_rate": 16000}`}, false, OriginUnknown},
		{"the last value of a key counts", map[string]string{"preprocessor_config.json": `{"image_mean": [0.5], "image_mean": null, "sampling_rate": 16000}`}, false, OriginUnknown},
		{"audio in the processor, vision in the config", map[string]string{"config.json": `{"vision_config": {}}`, "preprocessor_config.json": audio}, true, OriginMetadata},
		{"the other processor configs are no sign", map[string]string{"processor_config.json": `{"image_processor_type": "X"}`, "video_preprocessor_config.json": `{"image_mean": [0.5]}`}, false, OriginUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := readFolder(t, tt.files)
			if info.HasVision != tt.want || info.VisionOrigin != tt.from {
				t.Errorf("HasVision = %v (%s), want %v (%s)", info.HasVision, info.VisionOrigin, tt.want, tt.from)
			}
		})
	}
}

func TestReadQuantOrigin(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string]string
		wantMethod string
		wantFormat string
		from       Origin
	}{
		{"nothing stated", map[string]string{"config.json": `{"model_type": "tern"}`}, "", "", OriginUnknown},
		{"a quantisation config", map[string]string{"config.json": `{"quantization_config": {"quant_method": "awq", "bits": 4}}`}, "awq", "", OriginMetadata},
		{"a quantisation config without a method", map[string]string{"config.json": `{"quantization_config": {"load_in_4bit": true}}`}, "", "", OriginMetadata},
		{"an empty quantisation config", map[string]string{"config.json": `{"quantization_config": {}}`}, "", "", OriginMetadata},
		{"a quantisation config of null", map[string]string{"config.json": `{"quantization_config": null}`}, "", "", OriginUnknown},
		{"a quantisation config that is a string", map[string]string{"config.json": `{"quantization_config": "awq"}`}, "", "", OriginUnknown},
		{"a compression config", map[string]string{"config.json": `{"compression_config": {"quant_method": "sparseml", "format": "int-quantized"}}`}, "sparseml", "int-quantized", OriginMetadata},
		{"both: the quantisation config wins", map[string]string{"config.json": `{"compression_config": {"quant_method": "sparseml"}, "quantization_config": {"quant_method": "compressed-tensors", "format": "pack-quantized"}}`}, "compressed-tensors", "pack-quantized", OriginMetadata},
		{"a quantisation config of null and a compression config", map[string]string{"config.json": `{"quantization_config": null, "compression_config": {"format": "int-quantized"}}`}, "", "int-quantized", OriginMetadata},
		{"a quantisation config under the text config", map[string]string{"config.json": `{"text_config": {"quantization_config": {"quant_method": "gptq"}}}`}, "gptq", "", OriginMetadata},
		{"the top level wins over the text config", map[string]string{"config.json": `{"text_config": {"quantization_config": {"quant_method": "gptq"}}, "compression_config": {"quant_method": "sparseml"}}`}, "sparseml", "", OriginMetadata},
		{"a quantisation config under another config is not used", map[string]string{"config.json": `{"vision_config": {"quantization_config": {"quant_method": "awq"}}}`}, "", "", OriginUnknown},
		{"the last quantisation config counts", map[string]string{"config.json": `{"quantization_config": {"quant_method": "awq"}, "quantization_config": {"format": "x"}}`}, "", "x", OriginMetadata},
		{"the last quantisation config is no object", map[string]string{"config.json": `{"quantization_config": {"quant_method": "awq"}, "quantization_config": 4}`}, "", "", OriginUnknown},
		{"the last text config has none", map[string]string{"config.json": `{"text_config": {"quantization_config": {"quant_method": "awq"}}, "text_config": {}}`}, "", "", OriginUnknown},
		{"the last method counts", map[string]string{"config.json": `{"quantization_config": {"quant_method": "awq", "quant_method": 4, "format": "a", "format": "b"}}`}, "", "b", OriginMetadata},
		{"the file of the GPTQ tools", map[string]string{"quantize_config.json": `{"bits": 4, "group_size": 128, "desc_act": false}`}, "gptq", "", OriginFileName},
		{"the file of the GPTQ tools with a method", map[string]string{"quantize_config.json": `{"bits": 4, "quant_method": "gptq_v2"}`}, "gptq_v2", "", OriginMetadata},
		{"the file of the GPTQ tools with a method of another kind", map[string]string{"quantize_config.json": `{"quant_method": 4}`}, "gptq", "", OriginFileName},
		{"config.json wins over the file", map[string]string{"config.json": `{"quantization_config": {"bits": 4}}`, "quantize_config.json": `{"quant_method": "gptq"}`}, "", "", OriginMetadata},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := readFolder(t, tt.files)
			if info.QuantMethod != tt.wantMethod || info.QuantFormat != tt.wantFormat || info.QuantOrigin != tt.from {
				t.Errorf("QuantMethod, QuantFormat = %q, %q (%s), want %q, %q (%s)", info.QuantMethod, info.QuantFormat, info.QuantOrigin, tt.wantMethod, tt.wantFormat, tt.from)
			}
		})
	}
}

// The other JSON files are checked as config.json is: a damaged one is an
// error that names the file.
func TestReadDamagedSideFiles(t *testing.T) {
	for _, file := range []string{"preprocessor_config.json", "processor_config.json", "video_preprocessor_config.json", "quantize_config.json"} {
		for _, text := range []string{``, `[]`, `{"auto_map": {"AutoProcessor": "a.B"}`, `{"quant_method": "gptq",}`} {
			files := ternFolder()
			files[file] = []byte(text)
			_, err := Read(t.Context(), writeFolder(t, files))
			if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), file) {
				t.Errorf("%s with the text %q: error = %v, want ErrCorrupt that names the file", file, text, err)
			}
		}
	}
}

// The values that a model of the memory of a checkpoint needs.
func TestConfigValuesForTheFitModel(t *testing.T) {
	const facts = `"num_hidden_layers": 24, "num_attention_heads": 16, "num_key_value_heads": 4, "hidden_size": 2048, "head_dim": 128, "sliding_window": 4096`
	want := map[string]int64{"num_hidden_layers": 24, "num_attention_heads": 16, "num_key_value_heads": 4, "hidden_size": 2048, "head_dim": 128, "sliding_window": 4096}
	for prefix, text := range map[string]string{
		"":                            `{` + facts + `}`,
		"text_config.":                `{"model_type": "heron", "text_config": {` + facts + `}, "vision_config": {"hidden_size": 1024}}`,
		"thinker_config.text_config.": `{"thinker_config": {"text_config": {` + facts + `}, "audio_config": {"num_hidden_layers": 32}}}`,
	} {
		info := readFolder(t, map[string]string{"config.json": text})
		for key, value := range want {
			if got, ok := info.Config.Int(prefix + key); !ok || got != value {
				t.Errorf("config %s: Config.Int(%q) = %d, %v, want %d", text, prefix+key, got, ok, value)
			}
		}
	}
}

func TestConfigValues(t *testing.T) {
	long := strings.Repeat("x", maxValueTextBytes+1)
	key256 := strings.Repeat("k", maxValueKeyBytes)
	inner := strings.Repeat("k", maxValueKeyBytes-len("text_config."))
	ones := func(count int) string { return "[" + strings.Repeat("1, ", count-1) + "1]" }
	tests := []struct {
		name string
		text string
		want Values
		// The number of values that a limit leaves out.
		cut int
	}{
		{"every kind of scalar", `{"a": "text", "b": true, "c": false, "d": 7, "e": -7, "f": 18446744073709551615, "g": 1.5, "h": 1e3, "i": "",
			"j": 0e2, "k": -0, "l": 9223372036854775807, "m": -9223372036854775808, "n": 9223372036854775808, "o": -9223372036854775809, "p": 1E-2, "q": 40.0}`,
			Values{"a": "text", "b": true, "c": false, "d": int64(7), "e": int64(-7), "f": uint64(math.MaxUint64), "g": 1.5, "h": 1000.0, "i": "",
				"j": 0.0, "k": int64(0), "l": int64(math.MaxInt64), "m": int64(math.MinInt64), "n": uint64(1 << 63), "o": -9223372036854775809.0, "p": 0.01, "q": 40.0}, 0},
		{"what is no value", `{"a": null, "c": {"d": 1}, "e": 1, "f": [1, null], "g": [[1]], "h": [{"a": 1}, 2], "i": [null]}`, Values{"e": int64(1)}, 0},
		{"values above the limits", `{"a": "` + long + `", "b": 1` + strings.Repeat("0", maxNumberBytes) + `, "c": 1e999, "d": -1e999, "e": 1}`, Values{"e": int64(1)}, 4},
		{"a string at the limit", `{"a": "` + long[1:] + `"}`, Values{"a": long[1:]}, 0},
		{"an escaped string within the limit", `{"a": "` + escapeAll(long[1:]) + `"}`, Values{"a": long[1:]}, 0},
		{"an escaped string above the limit", `{"a": "` + escapeAll(long) + `"}`, Values{}, 1},
		{"an escaped key", `{"hidden` + escapeAll("_") + `size": 16}`, Values{"hidden_size": int64(16)}, 0},
		// A key that the values cannot hold does not count as cut: no caller
		// asks for it.
		{"keys at and above the limit", `{"` + key256 + `": 1, "` + key256 + `k": 2}`, Values{key256: int64(1)}, 0},
		{"keys of a config at and above the limit", `{"text_config": {"` + inner + `": 1, "` + inner + `k": 2}}`, Values{"text_config." + inner: int64(1)}, 0},
		{"a key with a dot", `{"a.b": 1, "text_config": {"c.d": 2, "e": 3}, "x.y_config": {"f": 4}, "g.h": [1]}`, Values{"text_config.e": int64(3)}, 0},
		{"an empty key", `{"": 1, "_config": {"": 2}}`, Values{"": int64(1), "_config.": int64(2)}, 0},
		{"the configs of the parts", `{"text_config": {"a": 1}, "vision_config": {"a": 2}, "audio_config": {}, "a": 3}`,
			Values{"text_config.a": int64(1), "vision_config.a": int64(2), "a": int64(3)}, 0},
		{"an object of another name is not walked", `{"id2label": {"0": "LABEL_0"}, "config": {"a": 1}, "task_configs": {"a": 1}, "rope_scalings": {"a": 1}, "my_rope_scaling": {"a": 1}}`, Values{}, 0},
		{"two configs deep", `{"thinker_config": {"a": 1, "text_config": {"b": 2}}}`, Values{"thinker_config.a": int64(1), "thinker_config.text_config.b": int64(2)}, 0},
		{"three configs deep is too deep", `{"a_config": {"b_config": {"c_config": {"d": 1, "e": "` + long + `"}, "e": 2}}}`, Values{"a_config.b_config.e": int64(2)}, 0},
		{"a config in a list is not walked", `{"text_config": [{"a": 1}]}`, Values{}, 0},

		{"the scaling of the positions", `{"rope_scaling": {"factor": 8.0, "rope_type": "yarn", "long_factor": [1.5, 2.5]}, "text_config": {"rope_scaling": {"factor": 32.0}}}`,
			Values{"rope_scaling.factor": 8.0, "rope_scaling.rope_type": "yarn", "rope_scaling.long_factor": []any{1.5, 2.5}, "text_config.rope_scaling.factor": 32.0}, 0},
		{"the scaling of the positions counts as a config for the depth", `{"thinker_config": {"text_config": {"rope_scaling": {"factor": 2.0}, "a": 1}}, "rope_scaling": {"a_config": {"b": 2, "rope_scaling": {"c": 3}}}}`,
			Values{"thinker_config.text_config.a": int64(1), "rope_scaling.a_config.b": int64(2)}, 0},
		{"the parameters of the positions", `{"rope_parameters": {"factor": 8.0, "rope_type": "yarn", "long_factor": [1.5, 2.5]}, "text_config": {"rope_parameters": {"factor": 32.0}}}`,
			Values{"rope_parameters.factor": 8.0, "rope_parameters.rope_type": "yarn", "rope_parameters.long_factor": []any{1.5, 2.5}, "text_config.rope_parameters.factor": 32.0}, 0},
		{"the parameters of the positions count as a config for the depth", `{"thinker_config": {"text_config": {"rope_parameters": {"factor": 2.0}, "a": 1}}}`,
			Values{"thinker_config.text_config.a": int64(1)}, 0},
		{"the parameters of the positions with a string too long", `{"rope_parameters": {"factor": 8.0, "rope_type": "` + long + `"}}`, Values{"rope_parameters.factor": 8.0}, 1},
		{"the parameters of the positions with a list above the limit", `{"rope_parameters": {"factor": 8.0, "long_factor": ` + ones(maxValueListLen+1) + `}}`, Values{"rope_parameters.factor": 8.0}, 1},
		{"a scaling of the positions that is no object", `{"rope_scaling": null, "text_config": {"rope_scaling": 7}}`, Values{"text_config.rope_scaling": int64(7)}, 0},
		{"the scaling of the positions twice", `{"rope_scaling": {"factor": 8.0, "rope_type": "yarn"}, "rope_scaling": {"factor": 4.0}}`, Values{"rope_scaling.factor": 4.0}, 0},

		{"lists", `{"layer_types": ["full_attention", "sliding_attention"], "eos_token_id": [1, 106], "kinds": ["a", 1, true, false, 1.5, 18446744073709551615, -1], "none": []}`,
			Values{"layer_types": []any{"full_attention", "sliding_attention"}, "eos_token_id": []any{int64(1), int64(106)},
				"kinds": []any{"a", int64(1), true, false, 1.5, uint64(math.MaxUint64), int64(-1)}, "none": []any{}}, 0},
		{"a list in a config", `{"text_config": {"layer_types": ["full_attention"]}}`, Values{"text_config.layer_types": []any{"full_attention"}}, 0},
		{"a list at the limit", `{"a": ` + ones(maxValueListLen) + `}`, Values{"a": slices.Repeat([]any{int64(1)}, maxValueListLen)}, 0},
		{"a list above the limit", `{"a": ` + ones(maxValueListLen+1) + `, "b": 1}`, Values{"b": int64(1)}, 1},
		{"a list with a string that is too long", `{"a": ["short", "` + long + `"], "b": 1}`, Values{"b": int64(1)}, 1},
		{"a list with a number that is too long", `{"a": [1` + strings.Repeat("0", maxNumberBytes) + `]}`, Values{}, 1},
		{"a list with a number that no float64 holds", `{"a": [1, 1e999]}`, Values{}, 1},
		// A list that holds another kind of value is no value, whatever its
		// length.
		{"a long list that is no value", `{"a": ` + strings.TrimSuffix(ones(maxValueListLen+1), "]") + `, null], "b": ["` + long + `", {}], "c": [[], "` + long + `"]}`, Values{}, 0},

		// The last value of a key counts, as for a loader.
		{"a key twice", `{"a": 1, "a": 2}`, Values{"a": int64(2)}, 0},
		{"a key twice, the last is null", `{"a": 1, "a": null}`, Values{}, 0},
		{"a key twice, the last is a list", `{"a": 1, "a": [2]}`, Values{"a": []any{int64(2)}}, 0},
		{"a key twice, the last is a list that is no value", `{"a": 1, "a": [null]}`, Values{}, 0},
		{"a key twice, the last is a list above the limit", `{"a": 1, "a": ` + ones(maxValueListLen+1) + `}`, Values{}, 1},
		{"a list twice", `{"a": [1, 2, 3], "a": ["b"]}`, Values{"a": []any{"b"}}, 0},
		{"a list, then a number", `{"a": [1, 2, 3], "a": 4}`, Values{"a": int64(4)}, 0},
		{"a key twice, the last is too long", `{"a": "short", "a": "` + long + `"}`, Values{}, 1},
		// The count is of the values that the reader passed: a value that a
		// later member replaces stays counted.
		{"a key twice, the first is too long", `{"a": "` + long + `", "a": "short"}`, Values{"a": "short"}, 1},
		{"a config twice", `{"text_config": {"a": 1, "b": 2}, "text_config": {"b": 3}}`, Values{"text_config.b": int64(3)}, 0},
		{"a config twice, the last is empty", `{"text_config": {"a": 1, "l": [1, 2]}, "text_config": {}}`, Values{}, 0},
		{"a config, then null", `{"text_config": {"a": 1}, "text_config": null}`, Values{}, 0},
		{"a config, then a number", `{"text_config": {"a": 1}, "text_config": 7}`, Values{"text_config": int64(7)}, 0},
		{"a config, then a list", `{"text_config": {"a": 1}, "text_config": [7]}`, Values{"text_config": []any{int64(7)}}, 0},
		{"a number, then a config", `{"text_config": 7, "text_config": {"a": 1}}`, Values{"text_config.a": int64(1)}, 0},
		{"a list, then a config", `{"text_config": [7, 8], "text_config": {"a": 1}}`, Values{"text_config.a": int64(1)}, 0},
		{"a config with a config twice", `{"thinker_config": {"text_config": {"a": 1}, "b": 2}, "thinker_config": {"c": 3}}`, Values{"thinker_config.c": int64(3)}, 0},
		{"an inner config twice", `{"thinker_config": {"text_config": {"a": 1}, "text_config": {"b": 2}, "c": 3}}`, Values{"thinker_config.text_config.b": int64(2), "thinker_config.c": int64(3)}, 0},
		{"the signs of a vision part", `{"vision_config": {"a": 1}, "visual": [1], "mm_vision_tower": "` + long + `", "use_vision": true, "vision_layers": [null]}`,
			Values{"vision_config.a": int64(1), "visual": []any{int64(1)}, "use_vision": true}, 1},
		{"no value", `{}`, Values{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := readConfig(t, tt.text)
			if !reflect.DeepEqual(c.values, tt.want) {
				t.Errorf("values = %#v, want %#v", c.values, tt.want)
			}
			if c.cut != tt.cut {
				t.Errorf("cut = %d, want %d", c.cut, tt.cut)
			}
		})
	}
}

// The elements of a list count as values, so lists cannot make the values
// larger than their limit.
func TestConfigValuesCountTheElementsOfAList(t *testing.T) {
	list := func(count int) string { return "[" + strings.Repeat("1, ", count-1) + "1]" }
	var text strings.Builder
	text.WriteString(`{`)
	// Four lists fill the values but for ten places.
	for n := range 4 {
		count := maxValueListLen
		if n == 3 {
			count -= 10
		}
		fmt.Fprintf(&text, `"list_%d": %s, `, n, list(count))
	}
	text.WriteString(`"too_long": ` + list(11) + `, "fits": ` + list(8) + `, "a": 1, "empty": [], "b": 2, "late": [3], "later": [], "c": 4,`)
	// A list that the values hold can change when the values are full.
	text.WriteString(`"fits": ["x"], "grown": [1, 2, 3, 4, 5, 6], "again": [8], "never": [9], "model_type": "tern", "architectures": ["TernModel"]}`)
	c := readConfig(t, text.String())

	want := Values{"a": int64(1), "empty": []any{}, "fits": []any{"x"}, "grown": []any{int64(1), int64(2), int64(3), int64(4), int64(5), int64(6)}, "again": []any{int64(8)}}
	total := 0
	for n := range 4 {
		count := maxValueListLen
		if n == 3 {
			count -= 10
		}
		want[fmt.Sprintf("list_%d", n)] = slices.Repeat([]any{int64(1)}, count)
		total += count
	}
	if !reflect.DeepEqual(c.values, want) {
		for key, value := range c.values {
			if _, ok := want[key]; !ok {
				t.Errorf("the values hold %s = %v", key, value)
			}
		}
		for key := range want {
			if !reflect.DeepEqual(c.values[key], want[key]) {
				t.Errorf("values[%s] = %v, want %v", key, c.values[key], want[key])
			}
		}
	}
	// too_long, b, late, later and c found no room. Then the short list in
	// the place of fits made room for six elements and for one more. never,
	// the model type and the architectures found none.
	if c.cut != 5+3 {
		t.Errorf("cut = %d, want 8", c.cut)
	}
	if places := total + 1 + 1 + 1 + 6 + 1; places != maxValues {
		t.Errorf("the test holds %d values with the elements of the lists, want the limit %d", places, maxValues)
	}
	if c.modelType != "tern" || !slices.Equal(c.architectures, []string{"TernModel"}) {
		t.Errorf("modelType, architectures = %q, %v: the limit of the values hides a fact", c.modelType, c.architectures)
	}
}

// A hostile config.json can put junk in front of a value that a caller
// needs. The count of the cut values tells the caller that a key that the
// values do not hold can be in the file.
func TestReadSaysThatTheConfigIsCut(t *testing.T) {
	junk := func(count int) string {
		var b strings.Builder
		for n := range count {
			fmt.Fprintf(&b, `"junk_%d": %d, `, n, n)
		}
		return b.String()
	}
	tests := []struct {
		name string
		text string
		held bool
		cut  int
	}{
		{"1024 junk keys in front of the key", `{` + junk(maxValues) + `"num_hidden_layers": 32}`, false, 1},
		{"1023 junk keys in front of the key", `{` + junk(maxValues-1) + `"num_hidden_layers": 32}`, true, 0},
		{"1024 junk keys after the key", `{"num_hidden_layers": 32, ` + junk(maxValues) + `"junk": 0}`, true, 2},
		{"junk in a config in front of the key", `{"junk_config": {` + junk(maxValues) + `"last": 0}, "text_config": {"num_hidden_layers": 32}}`, false, 2},
		{"a long list in front of the key", `{"junk": [` + strings.Repeat("0, ", maxValueListLen) + `0], "num_hidden_layers": 32}`, true, 1},
		{"a value that is too long", `{"num_hidden_layers": 32, "note": "` + strings.Repeat("n", maxValueTextBytes+1) + `"}`, true, 1},
		{"nothing is cut", `{"num_hidden_layers": 32, "note": "` + strings.Repeat("n", maxValueTextBytes) + `", "id2label": {"0": "` + strings.Repeat("n", 1000) + `"}}`, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := readFolder(t, map[string]string{"config.json": tt.text})
			if held := statesKey(info.Config, "num_hidden_layers"); held != tt.held {
				t.Errorf("Config holds num_hidden_layers: %v, want %v", held, tt.held)
			}
			if info.ConfigCut != tt.cut {
				t.Errorf("ConfigCut = %d, want %d", info.ConfigCut, tt.cut)
			}
			// A caller that finds no key must look at the count.
			if !tt.held && info.ConfigCut == 0 {
				t.Error("the key is not there and nothing says that the values are cut")
			}
		})
	}
}

func TestConfigValuesLimit(t *testing.T) {
	var text strings.Builder
	text.WriteString(`{"text_config": {`)
	for n := range maxValues / 2 {
		fmt.Fprintf(&text, `"inner_%d": %d, `, n, n)
	}
	text.WriteString(`"last": true}, `)
	for n := range maxValues {
		fmt.Fprintf(&text, `"key_%d": %d, `, n, n)
	}
	// The values are full here. A key that they hold can still change, and
	// the facts with a field of their own are read all the same.
	text.WriteString(`"key_0": "changed", "key_1": null, "late": 1, "later": 2, "model_type": "tern", "max_position_embeddings": 4096,
		"quantization_config": {"quant_method": "awq"}, "auto_map": {"AutoModel": "a.B"}, "architectures": ["TernModel"]}`)
	c := readConfig(t, text.String())
	if len(c.values) != maxValues {
		t.Errorf("got %d values, want the limit %d", len(c.values), maxValues)
	}
	inner := 0
	for key := range c.values {
		if strings.HasPrefix(key, "text_config.") {
			inner++
		}
	}
	if inner != maxValues/2+1 {
		t.Errorf("got %d values of the text config, want %d: they count to the limit", inner, maxValues/2+1)
	}
	if v, _ := c.values.Text("key_0"); v != "changed" {
		t.Errorf("key_0 = %#v, want the last value", c.values["key_0"])
	}
	if _, ok := c.values["key_1"]; ok {
		t.Error("key_1 is there, its last value is null")
	}
	// key_1 made room for one more key.
	if n, _ := c.values.Int("late"); n != 1 {
		t.Errorf("late = %#v, want 1", c.values["late"])
	}
	for _, key := range []string{"later", "model_type", "max_position_embeddings", fmt.Sprintf("key_%d", maxValues-1)} {
		if _, ok := c.values[key]; ok {
			t.Errorf("the key %s is there, it comes after the limit", key)
		}
	}
	if c.modelType != "tern" || c.context != 4096 || !c.quant.found || c.quant.method != "awq" || c.autoMap.members != 1 || len(c.architectures) != 1 {
		t.Errorf("modelType, context, quant, autoMap, architectures = %q, %d, %+v, %+v, %v: the limit of the values hides a fact", c.modelType, c.context, c.quant, c.autoMap, c.architectures)
	}
	// The text config left room for 511 of the 1024 keys. The key later, the
	// three facts that are scalars and the architectures found no room
	// either.
	if want := maxValues/2 + 1 + 5; c.cut != want {
		t.Errorf("cut = %d, want %d", c.cut, want)
	}
}

// config.json can have any number of values and of objects. The reader keeps
// a bounded number of small values and makes nothing for the rest.
func TestConfigDoesNotGrowWithTheFile(t *testing.T) {
	const count = 200_000
	build := func(member func(n int) string) string {
		var b strings.Builder
		b.WriteString(`{`)
		for n := range count {
			b.WriteString(member(n))
			b.WriteString(`, `)
		}
		b.WriteString(`"model_type": "tern"}`)
		return b.String()
	}
	texts := map[string]string{
		"many numbers":           build(func(n int) string { return fmt.Sprintf(`"key_%d": %d`, n, 1000+n) }),
		"many strings":           build(func(n int) string { return fmt.Sprintf(`"key_%d": "value %d"`, n, n) }),
		"many empty configs":     build(func(n int) string { return fmt.Sprintf(`"part_%d_config": {}`, n) }),
		"many configs":           build(func(n int) string { return fmt.Sprintf(`"part_%d_config": {"a_config": {"b": [1, 2]}}`, n) }),
		"one config many times":  build(func(int) string { return `"text_config": {"a_config": {}, "b": null}` }),
		"many signs":             build(func(n int) string { return fmt.Sprintf(`"vision_%d": [null]`, n) }),
		"many signs with values": build(func(n int) string { return fmt.Sprintf(`"vision_%d": [%d]`, n, 1000+n) }),
		"many empty lists":       build(func(n int) string { return fmt.Sprintf(`"list_%d": []`, n) }),
		"many lists of nulls":    build(func(n int) string { return fmt.Sprintf(`"list_%d": [null, %d]`, n, 1000+n) }),
		"one long list":          `{"list": [` + strings.Repeat(`1000, "text", `, count) + `true], "model_type": "tern"}`,
		"many architectures":     `{"architectures": [` + strings.Repeat(`"TernModel", `, count) + `"TernModel"], "model_type": "tern"}`,
		"many labels":            `{"id2label": {` + strings.Repeat(`"0": "LABEL", `, count) + `"1": "LABEL"}, "model_type": "tern"}`,
		"a long key":             `{"` + strings.Repeat("k", 4<<20) + `": 1, "model_type": "tern"}`,
		"a long value":           `{"note": "` + strings.Repeat("v", 4<<20) + `", "model_type": "tern"}`,
	}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			var c config
			var err error
			got := allocated(func() { err = c.read(newLexer(strings.NewReader(text))) })
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			held := 0
			for _, value := range c.values {
				held += places(value)
			}
			if c.modelType != "tern" || held > maxValues {
				t.Errorf("modelType = %q with %d values", c.modelType, held)
			}
			// The read buffer is 64 KiB. The values hold at most 1024 keys
			// and strings of at most 256 bytes each.
			if limit := uint64(1 << 20); got > limit {
				t.Errorf("the read of %d bytes allocated %d, want at most %d", len(text), got, limit)
			}
		})
	}
}

// The reader learns the length of a list only at its end. So it decodes the
// elements of a list up to the room that the values have, also when the list
// then is too long or finds no room. What it decodes in vain is in proportion
// to the text that it read, and is free again after the list.
func TestConfigListsTakeNoMoreThanTheirText(t *testing.T) {
	const count = 200_000
	short := strings.Repeat(`"ab", `, maxValueListLen) + `"ab"`
	texts := map[string]string{
		"many lists": func() string {
			var b strings.Builder
			b.WriteString(`{`)
			for n := range count {
				fmt.Fprintf(&b, `"list_%d": [%d, "a", true], `, n, 1000+n)
			}
			b.WriteString(`"model_type": "tern"}`)
			return b.String()
		}(),
		"many lists that are one element too long": `{` + strings.Repeat(`"list": [`+short+`], `, count/maxValueListLen) + `"model_type": "tern"}`,
		"many long lists":                          `{` + strings.Repeat(`"list": [`+strings.Repeat(`1000, `, 2*maxValueListLen)+`1000], `, count/maxValueListLen) + `"model_type": "tern"}`,
		"one list many times":                      `{` + strings.Repeat(`"list": [1000, "ab", 1002], `, count) + `"model_type": "tern"}`,
	}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			var c config
			var err error
			got := allocated(func() { err = c.read(newLexer(strings.NewReader(text))) })
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if c.modelType != "tern" || len(c.values) > maxValues {
				t.Errorf("modelType = %q with %d values", c.modelType, len(c.values))
			}
			if limit := uint64(1<<20 + 8*len(text)); got > limit {
				t.Errorf("the read of %d bytes allocated %d, want at most %d", len(text), got, limit)
			}
		})
	}
}

// asList returns a value of a Values as a list. It returns nil for a value
// that is no list.
func asList(value any) []any {
	list, _ := value.([]any)
	return list
}

func TestValuesAccessors(t *testing.T) {
	v := Values{"text": "tern", "yes": true, "whole": int64(24), "large": uint64(math.MaxUint64), "float": 4096.0, "fraction": 0.5, "huge": 1e300,
		"list": []any{"full_attention", int64(2)}, "empty": []any{}}
	if list, ok := v.List("list"); !ok || !slices.Equal(list, []any{"full_attention", int64(2)}) {
		t.Errorf("List = %v, %v", list, ok)
	}
	if list, ok := v.List("empty"); !ok || len(list) != 0 {
		t.Errorf("List of a list without elements = %v, %v", list, ok)
	}
	for _, key := range []string{"text", "yes", "whole", "none"} {
		if list, ok := v.List(key); ok || list != nil {
			t.Errorf("List(%s) = %v, %v, want no list", key, list, ok)
		}
	}
	for _, key := range []string{"list", "empty"} {
		_, isText := v.Text(key)
		_, isBool := v.Bool(key)
		_, isInt := v.Int(key)
		_, isFloat := v.Float(key)
		if isText || isBool || isInt || isFloat {
			t.Errorf("the list %s is given as a scalar", key)
		}
	}
	for value, want := range map[any]int{"a": 1, int64(7): 1, true: 1, visionSign{}: 1} {
		if got := places(value); got != want {
			t.Errorf("places(%v) = %d, want %d", value, got, want)
		}
	}
	for count, want := range map[int]int{0: 1, 1: 1, 2: 2, maxValueListLen: maxValueListLen} {
		if got := places(make([]any, count)); got != want {
			t.Errorf("places of a list of %d elements = %d, want %d", count, got, want)
		}
	}
	if s, ok := v.Text("text"); !ok || s != "tern" {
		t.Errorf("Text = %q, %v", s, ok)
	}
	if b, ok := v.Bool("yes"); !ok || !b {
		t.Errorf("Bool = %v, %v", b, ok)
	}
	for key, want := range map[string]int64{"whole": 24, "float": 4096} {
		if n, ok := v.Int(key); !ok || n != want {
			t.Errorf("Int(%s) = %d, %v, want %d", key, n, ok, want)
		}
	}
	for _, key := range []string{"text", "yes", "large", "fraction", "huge", "none"} {
		if n, ok := v.Int(key); ok {
			t.Errorf("Int(%s) = %d, want no whole number", key, n)
		}
	}
	for key, want := range map[string]float64{"whole": 24, "large": math.MaxUint64, "float": 4096, "fraction": 0.5, "huge": 1e300} {
		if f, ok := v.Float(key); !ok || f != want {
			t.Errorf("Float(%s) = %v, %v, want %v", key, f, ok, want)
		}
	}
	for _, key := range []string{"text", "yes", "none"} {
		if _, ok := v.Float(key); ok {
			t.Errorf("Float(%s) gave a number", key)
		}
	}
	for _, key := range []string{"text", "whole", "none"} {
		if _, ok := v.Bool(key); ok {
			t.Errorf("Bool(%s) gave a bool", key)
		}
	}
	for _, key := range []string{"yes", "whole", "none"} {
		if _, ok := v.Text(key); ok {
			t.Errorf("Text(%s) gave a string", key)
		}
	}
	var none Values
	if _, ok := none.Int("whole"); ok {
		t.Error("a nil Values gave a value")
	}
}

func TestChooseShards(t *testing.T) {
	set := func(prefix string, count int) []string {
		var names []string
		for n := 1; n <= count; n++ {
			names = append(names, setName(prefix, n, count))
		}
		return names
	}
	tests := []struct {
		name    string
		present []string
		want    []string
	}{
		{"nothing", nil, nil},
		{"the standard file", []string{"model.safetensors"}, []string{"model.safetensors"}},
		{"the standard file beside others", []string{"adapter_model.safetensors", "consolidated.safetensors", "model.safetensors"}, []string{"model.safetensors"}},
		{"no standard name", []string{"consolidated.safetensors", "tern.safetensors"}, []string{"consolidated.safetensors", "tern.safetensors"}},
		{"a set", set("model", 3), set("model", 3)},
		{"a set with one file present", []string{"model-00002-of-00003.safetensors"}, set("model", 3)},
		{"a set beside the standard file", []string{"model-00001-of-00002.safetensors", "model.safetensors"}, set("model", 2)},
		{"a set beside a consolidated file", []string{"consolidated.safetensors", "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"}, set("model", 2)},
		{"a set with another name", []string{"model.safetensors", "tern-9b-00001-of-00002.safetensors"}, set("tern-9b", 2)},
		{"the set with the standard name wins", append(set("a", 4), "model-00001-of-00002.safetensors"), set("model", 2)},
		{"the set with the most files wins", []string{"a-00001-of-00003.safetensors", "b-00001-of-00003.safetensors", "b-00002-of-00003.safetensors"}, set("b", 3)},
		{"the first set by name wins a tie", []string{"a-00001-of-00002.safetensors", "b-00001-of-00002.safetensors"}, set("a", 2)},
		{"two sets with the standard name", []string{"model-00001-of-00002.safetensors", "model-00001-of-00003.safetensors", "model-00002-of-00003.safetensors"}, set("model", 3)},
	}
	for _, tt := range tests {
		if got := chooseShards(tt.present); !slices.Equal(got, tt.want) {
			t.Errorf("%s: chooseShards(%v) = %v, want %v", tt.name, tt.present, got, tt.want)
		}
	}
}

// A folder can hold the weights twice. The reader counts them once.
func TestReadDoesNotCountTheWeightsTwice(t *testing.T) {
	one := weightFile(nil, ternShardOne()...)
	two := weightFile(nil, ternShardTwo()...)
	all := weightFile(nil, append(ternShardOne(), ternShardTwo()...)...)
	tests := []struct {
		name   string
		files  map[string][]byte
		shards []string
		others []string
	}{
		{"a consolidated file beside the standard file",
			map[string][]byte{"model.safetensors": all, "consolidated.safetensors": all},
			[]string{"model.safetensors"}, []string{"consolidated.safetensors"}},
		{"a consolidated file beside a set",
			map[string][]byte{"model-00001-of-00002.safetensors": one, "model-00002-of-00002.safetensors": two, "consolidated.safetensors": all},
			[]string{"model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"}, []string{"consolidated.safetensors"}},
		{"the standard file beside a set",
			map[string][]byte{"model-00001-of-00002.safetensors": one, "model-00002-of-00002.safetensors": two, "model.safetensors": all},
			[]string{"model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"}, []string{"model.safetensors"}},
		{"a consolidated file beside the shards of an index",
			map[string][]byte{"model-00001-of-00002.safetensors": one, "model-00002-of-00002.safetensors": two, "consolidated.safetensors": all, "model.safetensors.index.json": []byte(ternIndex)},
			[]string{"model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"}, []string{"consolidated.safetensors"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.files["config.json"] = []byte(ternConfig)
			dir := writeFolder(t, tt.files)
			info, err := Read(t.Context(), dir)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			var shards, others []string
			var disk int64
			for _, s := range info.Shards {
				shards = append(shards, filepath.Base(s.Path))
				disk += int64(len(tt.files[filepath.Base(s.Path)]))
			}
			for _, w := range info.OtherWeights {
				others = append(others, filepath.Base(w.Path))
				if w.DiskBytes != int64(len(tt.files[filepath.Base(w.Path)])) || w.Path != filepath.Join(dir, filepath.Base(w.Path)) {
					t.Errorf("OtherWeights has %+v", w)
				}
			}
			if !slices.Equal(shards, tt.shards) || !slices.Equal(others, tt.others) {
				t.Errorf("Shards = %v, OtherWeights = %v, want %v and %v", shards, others, tt.shards, tt.others)
			}
			if info.Params != ternParams || info.Tensors != ternTensors || info.DiskBytes != disk || info.StatedBytes != disk || !info.Complete() {
				t.Errorf("Params, Tensors, DiskBytes, StatedBytes = %d, %d, %d, %d, want the model once: %d, %d, %d, %d",
					info.Params, info.Tensors, info.DiskBytes, info.StatedBytes, ternParams, ternTensors, disk, disk)
			}
		})
	}
}

func TestHeaderStatedBytes(t *testing.T) {
	f32 := entry("F32", "[1]", "[0,4]")
	tests := []struct {
		name      string
		header    string
		dataBytes int
		// The bytes of data that the header states.
		want int64
	}{
		{"no tensor", `{}`, 0, 0},
		{"no tensor and data", `{}`, 16, 0},
		{"one tensor", `{"a":` + f32 + `}`, 4, 4},
		{"data after the tensors", `{"a":` + f32 + `}`, 64, 4},
		{"a gap between the tensors", `{"a":` + f32 + `,"b":` + entry("F32", "[1]", "[8,12]") + `}`, 12, 12},
		{"tensors out of order", `{"b":` + entry("F32", "[1]", "[4,8]") + `,"a":` + f32 + `}`, 8, 8},
		{"an empty tensor at the end", `{"a":` + f32 + `,"b":` + entry("F32", "[0]", "[8,8]") + `}`, 8, 8},
	}
	for _, tt := range tests {
		data := rawWeightFile(tt.header, tt.dataBytes)
		h, err := parseBytes(data)
		if err != nil {
			t.Fatalf("%s: ParseHeader: %v", tt.name, err)
		}
		if want := lengthBytes + int64(len(tt.header)) + tt.want; h.StatedBytes != want || h.StatedBytes > int64(len(data)) {
			t.Errorf("%s: StatedBytes = %d in a file of %d bytes, want %d", tt.name, h.StatedBytes, len(data), want)
		}

		// A file that is cut inside its data still states its size.
		for cut := 1; cut <= tt.dataBytes && int64(len(data)-cut) < h.StatedBytes; cut++ {
			size := int64(len(data) - cut)
			n, err := headerLength(bytes.NewReader(data), size)
			if err != nil {
				t.Fatalf("%s: headerLength: %v", tt.name, err)
			}
			got, stated, err := walkHeader(t.Context(), bytes.NewReader(data), size, n)
			if got != nil || !errors.Is(err, ErrTruncated) || stated != h.StatedBytes {
				t.Errorf("%s cut by %d: walkHeader = %v, %d, %v, want ErrTruncated and the stated size %d", tt.name, cut, got, stated, err, h.StatedBytes)
			}
		}
	}

	// With any other error, the stated size is not known.
	data := rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":7}`, 4)
	n, err := headerLength(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("headerLength: %v", err)
	}
	if h, stated, err := walkHeader(t.Context(), bytes.NewReader(data), int64(len(data)), n); h != nil || stated != 0 || !errors.Is(err, ErrCorrupt) {
		t.Errorf("walkHeader of a damaged header = %v, %d, %v, want ErrCorrupt and no size", h, stated, err)
	}
}

// The first tensor whose data is not there is named in the error.
func TestTruncationNamesTheFirstTensor(t *testing.T) {
	header := `{"model.embed.weight":` + entry("F32", "[1]", "[0,4]") + `,"model.norm.weight":` + entry("F32", "[1]", "[4,8]") +
		`,"model.head.weight":` + entry("F32", "[1]", "[8,12]") + `}`
	_, err := parseBytes(rawWeightFile(header, 6))
	if !errors.Is(err, ErrTruncated) || !strings.Contains(err.Error(), `tensor 2 ("model.norm.weight")`) {
		t.Errorf("error = %v, want ErrTruncated that names the second tensor", err)
	}
}

func TestReadShardsHeaderBudget(t *testing.T) {
	shard := weightFile(nil, ternShardOne()...)
	header, err := headerLength(bytes.NewReader(shard), int64(len(shard)))
	if err != nil {
		t.Fatalf("headerLength: %v", err)
	}
	names := []string{"a.safetensors", "b.safetensors", "c.safetensors", "d.safetensors"}
	dir := writeFolder(t, map[string][]byte{
		"a.safetensors": shard,
		// A shard that ends inside its header takes nothing from the budget:
		// the reader does not walk it.
		"b.safetensors": shard[:lengthBytes+10],
		"c.safetensors": shard,
		"d.safetensors": shard,
	})

	budget := 3 * header
	set, err := readShards(t.Context(), dir, names, &budget)
	if err != nil {
		t.Fatalf("readShards with a budget for the three whole headers: %v", err)
	}
	if len(set.shards) != 4 || !set.shards[1].Truncated || set.tensors != 9 || budget != 0 {
		t.Errorf("shards = %+v, tensors = %d, %d bytes of the budget left", set.shards, set.tensors, budget)
	}

	budget = 3*header - 1
	_, err = readShards(t.Context(), dir, names, &budget)
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "d.safetensors") {
		t.Errorf("readShards with a budget of one byte less: error = %v, want ErrCorrupt that names the last shard", err)
	}

	// The budget of Read is far above the headers of a test.
	if maxHeadersBytes < 2*maxHeaderBytes || maxHeadersBytes > 4*maxHeaderBytes {
		t.Errorf("maxHeadersBytes = %d, want a small multiple of the limit of one header, %d", maxHeadersBytes, maxHeaderBytes)
	}
}

// The header of a shard that is cut inside its data states a size. A hostile
// header can state any size, so the sum of the shards is checked.
func TestReadStatedBytesOfHostileShards(t *testing.T) {
	const huge = 1 << 62
	shard := rawWeightFile(`{"a":`+entry("U8", fmt.Sprintf("[%d]", uint64(huge)), fmt.Sprintf("[0,%d]", uint64(huge)))+`}`, 16)
	header, err := headerLength(bytes.NewReader(shard), int64(len(shard)))
	if err != nil {
		t.Fatalf("headerLength: %v", err)
	}

	dir := writeFolder(t, map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": shard})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := Shard{Path: filepath.Join(dir, "model.safetensors"), Present: true, DiskBytes: int64(len(shard)), StatedBytes: lengthBytes + header + huge, Truncated: true}
	if len(info.Shards) != 1 || info.Shards[0] != want || info.StatedBytes != want.StatedBytes || info.Params != 0 || info.Complete() {
		t.Errorf("Shards = %+v, StatedBytes = %d, Params = %d, want %+v and no parameters", info.Shards, info.StatedBytes, info.Params, want)
	}

	dir = writeFolder(t, map[string][]byte{
		"config.json":                      []byte(`{}`),
		"model-00001-of-00002.safetensors": shard,
		"model-00002-of-00002.safetensors": shard,
	})
	_, err = Read(t.Context(), dir)
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "model-00002-of-00002.safetensors") {
		t.Errorf("two shards that state 2^62 bytes each: error = %v, want ErrCorrupt that names the second shard", err)
	}
}

func TestInfoEncodesAsJSON(t *testing.T) {
	folders := map[string]map[string][]byte{
		"a whole checkpoint": ternFolder(),
		"an odd config": {
			"config.json": []byte("{\"model_type\": \"caf\xe9\", \"auto_map\": {\"Auto\xff\": 7, \"AutoModel\": \"a\xff.B\"}, \"note\xff\": \"caf\xe9\"," +
				" \"big\": 18446744073709551615, \"tiny\": 5e-324, \"huge\": 1.7976931348623157e308, \"vision_config\": {\"a\": -0.0}," +
				" \"layer_types\": [\"caf\xe9\", 18446744073709551615, 5e-324, true], \"none\": [], \"long\": \"" + strings.Repeat("n", maxValueTextBytes+1) + "\"}"),
			"generation_config.json":   []byte(`{"temperature": 1e-320, "top_p": 1.7976931348623157e308, "top_k": 9007199254740992}`),
			"model.safetensors":        weightFile(map[string]string{"note": "caf\xe9"}, ternShardOne()...),
			"consolidated.safetensors": []byte("not read"),
		},
	}
	missing := ternFolder()
	delete(missing, "model-00002-of-00002.safetensors")
	folders["a shard is missing"] = missing

	for name, files := range folders {
		info, err := Read(t.Context(), writeFolder(t, files))
		if err != nil {
			t.Fatalf("%s: Read: %v", name, err)
		}
		text, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("%s: the Info does not encode as JSON: %v", name, err)
		}
		var back struct {
			ModelType    string
			DiskBytes    int64
			Shards       []Shard
			Config       map[string]any
			ConfigCut    int
			CustomCode   CustomCode
			VisionOrigin Origin
		}
		if err := json.Unmarshal(text, &back); err != nil {
			t.Fatalf("%s: the JSON of the Info does not decode: %v", name, err)
		}
		if back.DiskBytes != info.DiskBytes || len(back.Shards) != len(info.Shards) || len(back.Config) != len(info.Config) ||
			back.ConfigCut != info.ConfigCut || back.CustomCode.Required != info.CustomCode.Required || back.VisionOrigin != info.VisionOrigin {
			t.Errorf("%s: the JSON of the Info gives %+v", name, back)
		}
		// A list stays a list, also one without elements.
		for key, value := range info.Config {
			if list, isList := value.([]any); isList {
				if got, ok := back.Config[key].([]any); !ok || len(got) != len(list) {
					t.Errorf("%s: the JSON of the Info gives %#v for the list %s of %d elements", name, back.Config[key], key, len(list))
				}
			}
		}
		if name == "an odd config" && (info.ConfigCut != 1 || len(asList(info.Config["layer_types"])) != 4 || info.Config["none"] == nil) {
			t.Errorf("%s: ConfigCut = %d, Config = %#v, want one value cut and the two lists", name, info.ConfigCut, info.Config)
		}
	}
}

// ctxAfter is a context that ends after a number of checks, so a test can
// end it between two steps of a read.
type ctxAfter struct {
	context.Context
	checks int
}

func (c *ctxAfter) Err() error {
	if c.checks--; c.checks < 0 {
		return context.Canceled
	}
	return nil
}

func TestReadStopsWhenTheContextEnds(t *testing.T) {
	files := ternFolder()
	files["preprocessor_config.json"] = []byte(`{"image_processor_type": "TernImageProcessor"}`)
	files["quantize_config.json"] = []byte(`{"bits": 4}`)
	files["consolidated.safetensors"] = []byte("not read")
	dir := writeFolder(t, files)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("Read with a context that ended: error = %v, want context.Canceled", err)
	}

	// Count the checks of a whole read, then end the context at each.
	whole := &ctxAfter{Context: t.Context(), checks: 1 << 20}
	if _, err := Read(whole, dir); err != nil {
		t.Fatalf("Read: %v", err)
	}
	checks := 1<<20 - whole.checks
	// One at the start, one for the list of the folder, one for each weight
	// file, and at least one for each JSON file and each shard.
	if checks < 1+1+3+7+2 {
		t.Fatalf("Read checked the context %d times, want a check between the files", checks)
	}
	for n := range checks {
		_, err := Read(&ctxAfter{Context: t.Context(), checks: n}, dir)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the context ends at check %d of %d: error = %v, want context.Canceled", n+1, checks, err)
		}
		for _, kind := range []error{ErrNotCheckpoint, ErrNotSafetensors, ErrTruncated, ErrCorrupt} {
			if errors.Is(err, kind) {
				t.Fatalf("the context ends at check %d: the error %q has the kind %q", n+1, err, kind)
			}
		}
	}
}

// A long header is read in pieces, and the reader checks the context before
// each piece.
func TestParseHeaderStopsWhenTheContextEnds(t *testing.T) {
	var header strings.Builder
	header.WriteString(`{"__metadata__":{"format":"pt"}`)
	for n := range 20_000 {
		fmt.Fprintf(&header, `,"model.layers.%d.weight":{"dtype":"F32","shape":[1],"data_offsets":[%d,%d]}`, n, 4*n, 4*n+4)
	}
	header.WriteString("}")
	data := rawWeightFile(header.String(), 4*20_000)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ParseHeader(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Errorf("ParseHeader with a context that ended: error = %v, want context.Canceled", err)
	}

	whole := &ctxAfter{Context: t.Context(), checks: 1 << 20}
	if _, err := ParseHeader(whole, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	checks := 1<<20 - whole.checks
	if pieces := len(data)/(64<<10) - 1; checks < pieces {
		t.Fatalf("ParseHeader checked the context %d times for a header of %d bytes, want at least %d", checks, header.Len(), pieces)
	}
	for n := range checks {
		_, err := ParseHeader(&ctxAfter{Context: t.Context(), checks: n}, bytes.NewReader(data), int64(len(data)))
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrCorrupt) || errors.Is(err, ErrTruncated) {
			t.Fatalf("the context ends at check %d of %d: error = %v, want context.Canceled without a kind", n+1, checks, err)
		}
	}
}

// A JSON file is read in pieces as a header is.
func TestJSONFileStopsWhenTheContextEnds(t *testing.T) {
	text := `{"note": "` + strings.Repeat("n", 300<<10) + `", "model_type": "tern"}`
	dir := writeFolder(t, map[string][]byte{"config.json": []byte(text)})
	var c config
	whole := &ctxAfter{Context: t.Context(), checks: 1 << 20}
	if _, err := readJSONFile(whole, dir, "config.json", c.read); err != nil || c.modelType != "tern" {
		t.Fatalf("readJSONFile: %v, modelType = %q", err, c.modelType)
	}
	checks := 1<<20 - whole.checks
	if checks < 4 {
		t.Fatalf("readJSONFile checked the context %d times for a file of %d bytes", checks, len(text))
	}
	for n := range checks {
		found, err := readJSONFile(&ctxAfter{Context: t.Context(), checks: n}, dir, "config.json", new(config).read)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "config.json") {
			t.Fatalf("the context ends at check %d of %d: found = %v, error = %v, want context.Canceled that names the file", n+1, checks, found, err)
		}
	}
}
