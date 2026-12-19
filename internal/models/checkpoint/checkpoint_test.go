package checkpoint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The sizes of the test model "Tern 9B": see ternShardOne and ternShardTwo.
const (
	ternTensors = 7
	ternParams  = 64*16 + 16*16 + 16 + 16*16 + 16 + 8 + 1
)

func ternParamsByDType() map[string]int64 {
	return map[string]int64{"BF16": 64*16 + 16*16 + 16*16, "F32": 16 + 16 + 1, "I64": 8}
}

func TestRead(t *testing.T) {
	files := ternFolder()
	dir := writeFolder(t, files)
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !slices.Equal(info.Architectures, []string{"TernForCausalLM"}) || info.ModelType != "tern" {
		t.Errorf("Architectures, ModelType = %v, %q", info.Architectures, info.ModelType)
	}
	if info.DType != "bfloat16" || info.DTypeOrigin != OriginMetadata {
		t.Errorf("DType = %q (%s), want bfloat16 (metadata)", info.DType, info.DTypeOrigin)
	}
	if info.QuantMethod != "" || info.QuantFormat != "" || info.QuantOrigin != OriginUnknown {
		t.Errorf("QuantMethod = %q, QuantFormat = %q (%s), want nothing stated", info.QuantMethod, info.QuantFormat, info.QuantOrigin)
	}
	if info.HasVision || info.VisionOrigin != OriginUnknown || info.CustomCode.Required {
		t.Errorf("HasVision = %v (%s), CustomCode = %+v, want none", info.HasVision, info.VisionOrigin, info.CustomCode)
	}
	wantConfig := Values{"architectures": []any{"TernForCausalLM"}, "model_type": "tern", "torch_dtype": "bfloat16",
		"max_position_embeddings": int64(65536), "hidden_size": int64(16), "vocab_size": int64(64)}
	if !reflect.DeepEqual(info.Config, wantConfig) || info.ConfigCut != 0 {
		t.Errorf("Config = %#v with %d values cut, want %#v and none cut", info.Config, info.ConfigCut, wantConfig)
	}
	if info.ContextLength != 65536 || info.ContextLengthKey != "max_position_embeddings" || info.TokenizerMaxLength != 65536 {
		t.Errorf("ContextLength = %d from %q, TokenizerMaxLength = %d", info.ContextLength, info.ContextLengthKey, info.TokenizerMaxLength)
	}
	if !info.HasChatTemplate {
		t.Error("HasChatTemplate = false, want true")
	}
	s := info.Sampling
	if s.Temperature == nil || *s.Temperature != 0.7 || s.TopP == nil || *s.TopP != 0.9 || s.TopK == nil || *s.TopK != 40 ||
		s.MinP == nil || *s.MinP != 0.05 || s.RepetitionPenalty == nil || *s.RepetitionPenalty != 1.1 {
		t.Errorf("Sampling = %s", mustJSON(s))
	}

	one, two := "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"
	wantShards := []Shard{
		{Path: filepath.Join(dir, one), Present: true, DiskBytes: int64(len(files[one])), StatedBytes: int64(len(files[one]))},
		{Path: filepath.Join(dir, two), Present: true, DiskBytes: int64(len(files[two])), StatedBytes: int64(len(files[two]))},
	}
	if !info.HasIndex || !slices.Equal(info.Shards, wantShards) || !info.Complete() || info.OtherWeights != nil {
		t.Errorf("HasIndex = %v, Shards = %+v, Complete = %v, OtherWeights = %v, want %+v", info.HasIndex, info.Shards, info.Complete(), info.OtherWeights, wantShards)
	}
	if want := int64(len(files[one]) + len(files[two])); info.DiskBytes != want || info.StatedBytes != want {
		t.Errorf("DiskBytes, StatedBytes = %d, %d, want %d for both", info.DiskBytes, info.StatedBytes, want)
	}
	if info.Tensors != ternTensors || info.Params != ternParams || !maps.Equal(info.ParamsByDType, ternParamsByDType()) {
		t.Errorf("Tensors, Params = %d, %d, ParamsByDType = %v, want %d, %d, %v", info.Tensors, info.Params, info.ParamsByDType, ternTensors, ternParams, ternParamsByDType())
	}
}

func TestReadModelWithVisionAndCustomCode(t *testing.T) {
	dir := writeFolder(t, map[string][]byte{
		"config.json": []byte(`{
			"architectures": ["HeronForConditionalGeneration"],
			"auto_map": {"AutoConfig": "configuration_heron.HeronConfig", "AutoModel": "modeling_heron.HeronModel"},
			"model_type": "heron",
			"quantization_config": {"format": "nvfp4-pack-quantized", "quant_method": "compressed-tensors"},
			"text_config": {"max_position_embeddings": 131072},
			"vision_config": {"image_size": 448}
		}`),
		"tokenizer_config.json":  []byte(`{"auto_map": {"AutoTokenizer": ["tokenization_heron.HeronTokenizer", null]}, "model_max_length": 1000000000000000019884624838656}`),
		"chat_template.jinja":    []byte("{{ messages }}"),
		"configuration_heron.py": []byte("# invented\n"),
		"modeling_heron.py":      []byte("# invented\n"),
		"README.md":              []byte("# Heron\n"),
		"model.safetensors":      weightFile(nil, testTensor{"heron.weight", "U8", []int64{6, 4}}, testTensor{"heron.scale", "F32", []int64{2}}),
	})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !info.HasVision || info.VisionOrigin != OriginMetadata || !info.HasChatTemplate || info.HasIndex {
		t.Errorf("HasVision (%s), HasChatTemplate, HasIndex = %v, %v, %v, want true, true, false", info.VisionOrigin, info.HasVision, info.HasChatTemplate, info.HasIndex)
	}
	if info.QuantMethod != "compressed-tensors" || info.QuantFormat != "nvfp4-pack-quantized" || info.QuantOrigin != OriginMetadata {
		t.Errorf("QuantMethod, QuantFormat = %q, %q (%s)", info.QuantMethod, info.QuantFormat, info.QuantOrigin)
	}
	for key, want := range map[string]any{
		"model_type":                          "heron",
		"quantization_config.quant_method":    "compressed-tensors",
		"text_config.max_position_embeddings": int64(131072),
		"vision_config.image_size":            int64(448),
	} {
		if info.Config[key] != want {
			t.Errorf("Config[%q] = %#v, want %#v", key, info.Config[key], want)
		}
	}
	if info.ContextLength != 131072 || info.ContextLengthKey != "text_config.max_position_embeddings" || info.TokenizerMaxLength != 0 {
		t.Errorf("ContextLength = %d from %q, TokenizerMaxLength = %d", info.ContextLength, info.ContextLengthKey, info.TokenizerMaxLength)
	}
	code := info.CustomCode
	if !code.Required || code.AutoMap["AutoModel"] != "modeling_heron.HeronModel" || len(code.AutoMap) != 2 ||
		code.TokenizerAutoMap["AutoTokenizer"] != "tokenization_heron.HeronTokenizer" || code.ProcessorAutoMap != nil ||
		!slices.Equal(code.PythonFiles, []string{"configuration_heron.py", "modeling_heron.py"}) {
		t.Errorf("CustomCode = %+v", code)
	}
	// config.json states no type. Most parameters of the weights are U8.
	if info.DType != "uint8" || info.DTypeOrigin != OriginHeader {
		t.Errorf("DType = %q (%s), want uint8 (header)", info.DType, info.DTypeOrigin)
	}
	if info.Sampling != (Sampling{}) {
		t.Errorf("Sampling = %s, want nothing set", mustJSON(info.Sampling))
	}
	if len(info.Shards) != 1 || info.Shards[0].Path != filepath.Join(dir, "model.safetensors") || !info.Complete() || info.Params != 26 {
		t.Errorf("Shards = %+v, Complete = %v, Params = %d", info.Shards, info.Complete(), info.Params)
	}
}

func TestReadChatTemplateSources(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"none", nil, false},
		{"the tokenizer config", map[string]string{"tokenizer_config.json": `{"chat_template": "{{ messages }}"}`}, true},
		{"a tokenizer config without one", map[string]string{"tokenizer_config.json": `{"model_max_length": 4096}`}, false},
		{"a template file", map[string]string{"chat_template.jinja": "{{ messages }}"}, true},
		{"a template file in JSON", map[string]string{"chat_template.json": `{"chat_template": "{{ messages }}"}`}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": weightFile(nil)}
			for name, text := range tt.files {
				files[name] = []byte(text)
			}
			info, err := Read(t.Context(), writeFolder(t, files))
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if info.HasChatTemplate != tt.want {
				t.Errorf("HasChatTemplate = %v, want %v", info.HasChatTemplate, tt.want)
			}
		})
	}
}

func TestReadShardsWithoutIndex(t *testing.T) {
	one := weightFile(nil, ternShardOne()...)
	two := weightFile(nil, ternShardTwo()...)
	config := []byte(ternConfig)

	t.Run("a numbered set with a file missing", func(t *testing.T) {
		dir := writeFolder(t, map[string][]byte{
			"config.json":                      config,
			"model-00001-of-00003.safetensors": one,
			"model-00003-of-00003.safetensors": two,
		})
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		want := []Shard{
			{Path: filepath.Join(dir, "model-00001-of-00003.safetensors"), Present: true, DiskBytes: int64(len(one)), StatedBytes: int64(len(one))},
			{Path: filepath.Join(dir, "model-00002-of-00003.safetensors")},
			{Path: filepath.Join(dir, "model-00003-of-00003.safetensors"), Present: true, DiskBytes: int64(len(two)), StatedBytes: int64(len(two))},
		}
		if !slices.Equal(info.Shards, want) || info.Complete() || info.HasIndex {
			t.Errorf("Shards = %+v, Complete = %v, HasIndex = %v, want %+v", info.Shards, info.Complete(), info.HasIndex, want)
		}
		if info.DiskBytes != int64(len(one)+len(two)) || info.Params != ternParams {
			t.Errorf("DiskBytes, Params = %d, %d: they count the shards that are present", info.DiskBytes, info.Params)
		}
		// Nothing states the size of the shard that is missing.
		if info.StatedBytes != 0 {
			t.Errorf("StatedBytes = %d, want 0 for a size that is not known", info.StatedBytes)
		}
	})

	t.Run("without a standard name, every safetensors file is a shard", func(t *testing.T) {
		dir := writeFolder(t, map[string][]byte{
			"config.json":               config,
			"tern.safetensors":          one,
			"adapter_model.safetensors": two,
			"model.safetensors.bak":     []byte("not weights"),
			"notes.txt":                 []byte("not weights"),
		})
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		want := []Shard{
			{Path: filepath.Join(dir, "adapter_model.safetensors"), Present: true, DiskBytes: int64(len(two)), StatedBytes: int64(len(two))},
			{Path: filepath.Join(dir, "tern.safetensors"), Present: true, DiskBytes: int64(len(one)), StatedBytes: int64(len(one))},
		}
		if !slices.Equal(info.Shards, want) || !info.Complete() || info.OtherWeights != nil {
			t.Errorf("Shards = %+v, Complete = %v, OtherWeights = %v, want %+v", info.Shards, info.Complete(), info.OtherWeights, want)
		}
	})

	t.Run("a folder with the name of a weight file is no shard", func(t *testing.T) {
		dir := writeFolder(t, map[string][]byte{"config.json": config, "model.safetensors": one})
		if err := os.Mkdir(filepath.Join(dir, "cache.safetensors"), 0o700); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(info.Shards) != 1 || !info.Complete() {
			t.Errorf("Shards = %+v, want the one file", info.Shards)
		}
	})
}

// Without an index, a numbered set that is whole is the model. A set that is
// not whole gives way to a whole model.safetensors.
func TestReadChoosesTheSetOrTheStandardFile(t *testing.T) {
	const (
		first    = "model-00001-of-00002.safetensors"
		second   = "model-00002-of-00002.safetensors"
		standard = "model.safetensors"
		// The parameters of the first shard.
		firstParams = 64*16 + 16*16 + 16
	)
	one := weightFile(nil, ternShardOne()...)
	two := weightFile(nil, ternShardTwo()...)
	all := weightFile(nil, append(ternShardOne(), ternShardTwo()...)...)
	short := all[:len(all)-8]
	damage := rawWeightFile(`{"a":7}`, 0)
	text := []byte("version https://example.invalid/spec/v1\nsize 123\n")
	tests := []struct {
		name     string
		files    map[string][]byte
		shards   []string
		others   []string
		complete bool
		params   int64
	}{
		// The four cases of the rule.
		{"a whole set and a whole file", map[string][]byte{first: one, second: two, standard: all},
			[]string{first, second}, []string{standard}, true, ternParams},
		{"a set that is not whole and a whole file", map[string][]byte{first: one, standard: all},
			[]string{standard}, []string{first}, true, ternParams},
		{"a set and a file that are not whole", map[string][]byte{first: one, standard: short},
			[]string{first, second}, []string{standard}, false, firstParams},
		{"a set that is not whole and no file", map[string][]byte{first: one},
			[]string{first, second}, nil, false, firstParams},

		// The ways in which a set and a file are not whole.
		{"a whole set and a file that is cut short", map[string][]byte{first: one, second: two, standard: short},
			[]string{first, second}, []string{standard}, true, ternParams},
		{"a whole set and a damaged file", map[string][]byte{first: one, second: two, standard: damage},
			[]string{first, second}, []string{standard}, true, ternParams},
		{"a set with a file that is cut short and a whole file", map[string][]byte{first: one, second: two[:len(two)-8], standard: all},
			[]string{standard}, []string{first, second}, true, ternParams},
		{"a set with a file that ends in its header and a whole file", map[string][]byte{first: one[:12], second: two, standard: all},
			[]string{standard}, []string{first, second}, true, ternParams},
		{"a set with a damaged file and a whole file", map[string][]byte{first: one, second: damage, standard: all},
			[]string{standard}, []string{first, second}, true, ternParams},
		{"a set with a file of another kind and a whole file", map[string][]byte{first: text, second: two, standard: all},
			[]string{standard}, []string{first, second}, true, ternParams},
		{"a set that is not whole and a damaged file", map[string][]byte{first: one, standard: damage},
			[]string{first, second}, []string{standard}, false, firstParams},
		{"a set that is not whole and a file of another kind", map[string][]byte{first: one, standard: text},
			[]string{first, second}, []string{standard}, false, firstParams},
		{"a set that is not whole and an empty file", map[string][]byte{first: one, standard: nil},
			[]string{first, second}, []string{standard}, false, firstParams},
		{"a set with another name that is not whole and a whole file", map[string][]byte{"tern-00002-of-00002.safetensors": two, standard: all, "adapter.safetensors": one},
			[]string{standard}, []string{"adapter.safetensors", "tern-00002-of-00002.safetensors"}, true, ternParams},
		// The index names the files of the model, whatever else is there.
		{"an index, a shard that is missing and a whole file", map[string][]byte{first: one, standard: all, "model.safetensors.index.json": []byte(ternIndex)},
			[]string{first, second}, []string{standard}, false, firstParams},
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
				if _, there := tt.files[filepath.Base(s.Path)]; s.Present != there || s.DiskBytes != int64(len(tt.files[filepath.Base(s.Path)])) {
					t.Errorf("Shards has %+v", s)
				}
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
			if info.Complete() != tt.complete || info.Params != tt.params || info.DiskBytes != disk {
				t.Errorf("Complete = %v, Params = %d, DiskBytes = %d, want %v, %d, %d", info.Complete(), info.Params, info.DiskBytes, tt.complete, tt.params, disk)
			}
			// A whole choice states the size that it has.
			if tt.complete && (info.StatedBytes != disk || info.Tensors != ternTensors) {
				t.Errorf("StatedBytes = %d, Tensors = %d, want %d and %d", info.StatedBytes, info.Tensors, disk, ternTensors)
			}
		})
	}

	// With neither whole, a damaged file of the set is an error, as it is
	// without the standard file.
	for name, files := range map[string]map[string][]byte{
		"no standard file":                    {first: one, second: damage},
		"a standard file that is cut short":   {first: one, second: damage, standard: short},
		"a damaged standard file":             {first: text, second: two, standard: damage},
		"a standard file that is a text file": {first: one, second: damage, standard: text},
	} {
		files["config.json"] = []byte(ternConfig)
		info, err := Read(t.Context(), writeFolder(t, files))
		bad := first
		if bytes.Equal(files[second], damage) {
			bad = second
		}
		if info != nil || !damaged(err) || !strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), "shard "+standard) {
			t.Errorf("a damaged file of the set and %s: Read = %+v, %v, want an error that names %s", name, info, err, bad)
		}
	}
}

// The headers of the set and of the standard file come from one budget.
func TestReadWeightsHeaderBudget(t *testing.T) {
	one := weightFile(nil, ternShardOne()...)
	all := weightFile(nil, append(ternShardOne(), ternShardTwo()...)...)
	headerOne, err := headerLength(bytes.NewReader(one), int64(len(one)))
	if err != nil {
		t.Fatalf("headerLength: %v", err)
	}
	headerAll, err := headerLength(bytes.NewReader(all), int64(len(all)))
	if err != nil {
		t.Fatalf("headerLength: %v", err)
	}
	const first, second, standard = "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors", "model.safetensors"
	dir := writeFolder(t, map[string][]byte{first: one, standard: all})
	names := []string{first, second}
	present := []WeightFile{
		{Path: filepath.Join(dir, first), DiskBytes: int64(len(one))},
		{Path: filepath.Join(dir, standard), DiskBytes: int64(len(all))},
	}

	var info Info
	if err := info.readWeights(t.Context(), dir, names, present, headerOne+headerAll); err != nil {
		t.Fatalf("readWeights with a budget for both headers: %v", err)
	}
	if len(info.Shards) != 1 || info.Shards[0].Path != present[1].Path || !info.Complete() || !slices.Equal(info.OtherWeights, present[:1]) {
		t.Errorf("Shards = %+v, OtherWeights = %+v, want the standard file as the model", info.Shards, info.OtherWeights)
	}

	// The budget ends inside the header of the standard file, so the reader
	// cannot tell that the file is whole. The set stays the choice.
	info = Info{}
	if err := info.readWeights(t.Context(), dir, names, present, headerOne+headerAll-1); err != nil {
		t.Fatalf("readWeights with a budget of one byte less: %v", err)
	}
	if len(info.Shards) != 2 || info.Complete() || info.Params != 64*16+16*16+16 || !slices.Equal(info.OtherWeights, present[1:]) {
		t.Errorf("Shards = %+v, OtherWeights = %+v, want the set", info.Shards, info.OtherWeights)
	}

	// An error of the context is not a state of the files: the read stops,
	// at the set and at the standard file. The test counts the checks of a
	// whole read, then ends the context at each.
	counted := &ctxAfter{Context: t.Context(), checks: 1 << 20}
	if err := new(Info).readWeights(counted, dir, names, present, maxHeadersBytes); err != nil {
		t.Fatalf("readWeights: %v", err)
	}
	checks := 1<<20 - counted.checks
	// One for each file of the set, one for the standard file, and at least
	// one for each of the two headers.
	if checks < 2+1+2 {
		t.Fatalf("readWeights checked the context %d times, want a check for each file and each header", checks)
	}
	for n := range checks {
		info := new(Info)
		err := info.readWeights(&ctxAfter{Context: t.Context(), checks: n}, dir, names, present, maxHeadersBytes)
		if !errors.Is(err, context.Canceled) || damaged(err) || errors.Is(err, ErrTruncated) {
			t.Fatalf("the context ends at check %d of %d: error = %v, want context.Canceled and no kind", n+1, checks, err)
		}
		if info.Shards != nil || info.OtherWeights != nil {
			t.Fatalf("the context ends at check %d of %d: the Info has %+v", n+1, checks, info)
		}
	}
}

func TestReadShardsOfTheIndex(t *testing.T) {
	t.Run("a shard is missing", func(t *testing.T) {
		files := ternFolder()
		delete(files, "model-00002-of-00002.safetensors")
		dir := writeFolder(t, files)
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(info.Shards) != 2 || !info.Shards[0].Present || info.Shards[1].Present || info.Complete() {
			t.Errorf("Shards = %+v, Complete = %v, want the second not present", info.Shards, info.Complete())
		}
		if info.Shards[1].Path != filepath.Join(dir, "model-00002-of-00002.safetensors") || info.Shards[1].DiskBytes != 0 {
			t.Errorf("Shards[1] = %+v", info.Shards[1])
		}
		if info.Tensors != 3 || info.DiskBytes != info.Shards[0].DiskBytes {
			t.Errorf("Tensors = %d, DiskBytes = %d, want the first shard only", info.Tensors, info.DiskBytes)
		}
	})

	t.Run("every shard is missing", func(t *testing.T) {
		files := ternFolder()
		delete(files, "model-00001-of-00002.safetensors")
		delete(files, "model-00002-of-00002.safetensors")
		delete(files, "config.json")
		files["config.json"] = []byte(`{"model_type": "tern"}`)
		info, err := Read(t.Context(), writeFolder(t, files))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(info.Shards) != 2 || info.Complete() || info.DiskBytes != 0 || info.Params != 0 || len(info.ParamsByDType) != 0 {
			t.Errorf("Shards = %+v, DiskBytes = %d, Params = %d", info.Shards, info.DiskBytes, info.Params)
		}
		// Nothing states the type of the weights.
		if info.DType != "" || info.DTypeOrigin != OriginUnknown {
			t.Errorf("DType = %q (%s), want unknown", info.DType, info.DTypeOrigin)
		}
	})

	t.Run("a file outside the index is no shard", func(t *testing.T) {
		files := ternFolder()
		files["optimizer.safetensors"] = []byte("this file is not read")
		files["model-00003-of-00003.safetensors"] = weightFile(nil, ternShardOne()...)
		dir := writeFolder(t, files)
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(info.Shards) != 2 || !info.Complete() || info.Params != ternParams {
			t.Errorf("Shards = %+v, Params = %d, want the two of the index", info.Shards, info.Params)
		}
		others := []WeightFile{
			{Path: filepath.Join(dir, "model-00003-of-00003.safetensors"), DiskBytes: int64(len(files["model-00003-of-00003.safetensors"]))},
			{Path: filepath.Join(dir, "optimizer.safetensors"), DiskBytes: int64(len(files["optimizer.safetensors"]))},
		}
		if !slices.Equal(info.OtherWeights, others) || info.DiskBytes != info.Shards[0].DiskBytes+info.Shards[1].DiskBytes {
			t.Errorf("OtherWeights = %+v, DiskBytes = %d, want %+v and the bytes of the two shards", info.OtherWeights, info.DiskBytes, others)
		}
	})

	t.Run("a shard that is a folder is not present", func(t *testing.T) {
		files := ternFolder()
		delete(files, "model-00002-of-00002.safetensors")
		dir := writeFolder(t, files)
		if err := os.Mkdir(filepath.Join(dir, "model-00002-of-00002.safetensors"), 0o700); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), dir)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(info.Shards) != 2 || info.Shards[1].Present || info.Complete() {
			t.Errorf("Shards = %+v, want the second not present", info.Shards)
		}
	})
}

func TestReadNotACheckpoint(t *testing.T) {
	weights := weightFile(nil, ternShardOne()...)
	tests := []struct {
		name  string
		files map[string][]byte
		dirs  []string
	}{
		{"an empty folder", nil, nil},
		{"only config.json", map[string][]byte{"config.json": []byte(ternConfig)}, nil},
		{"a config.json of another kind", map[string][]byte{"config.json": []byte(`this is not JSON`), "notes.txt": nil}, nil},
		{"weights of another format", map[string][]byte{"config.json": []byte(ternConfig), "pytorch_model.bin": []byte("invented")}, nil},
		{"weights without config.json", map[string][]byte{"model.safetensors": weights, "tokenizer_config.json": []byte(ternTokenizerConfig)}, nil},
		{"config.json is a folder", map[string][]byte{"model.safetensors": weights}, []string{"config.json"}},
		{"the only weight file is a folder", map[string][]byte{"config.json": []byte(ternConfig)}, []string{"model.safetensors"}},
		{"the index is a folder", map[string][]byte{"config.json": []byte(ternConfig)}, []string{"model.safetensors.index.json"}},
		{"weights in a folder inside", map[string][]byte{"config.json": []byte(ternConfig)}, []string{"weights"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFolder(t, tt.files)
			for _, name := range tt.dirs {
				if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tt.name == "weights in a folder inside" {
				if err := os.WriteFile(filepath.Join(dir, "weights", "model.safetensors"), weights, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := Read(t.Context(), dir)
			if !errors.Is(err, ErrNotCheckpoint) {
				t.Errorf("Read = %+v, %v, want ErrNotCheckpoint", info, err)
			}
		})
	}

	dir := writeFolder(t, ternFolder())
	if _, err := Read(t.Context(), filepath.Join(dir, "config.json")); !errors.Is(err, ErrNotCheckpoint) {
		t.Errorf("Read(file): error = %v, want ErrNotCheckpoint", err)
	}
	_, err := Read(t.Context(), filepath.Join(dir, "none"))
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotCheckpoint) {
		t.Errorf("Read(missing folder): error = %v, want fs.ErrNotExist", err)
	}
}

func TestReadDamagedFiles(t *testing.T) {
	shard := "model-00001-of-00002.safetensors"
	tests := []struct {
		name string
		file string
		data []byte
		want error
	}{
		{"config.json cut short", "config.json", []byte(ternConfig[:40]), ErrCorrupt},
		{"config.json empty", "config.json", nil, ErrCorrupt},
		{"config.json is a list", "config.json", []byte(`[]`), ErrCorrupt},
		{"tokenizer config is no JSON", "tokenizer_config.json", []byte("model_max_length: 4096\n"), ErrCorrupt},
		{"generation config with a comma too many", "generation_config.json", []byte(`{"temperature": 0.7,}`), ErrCorrupt},
		{"index cut short", "model.safetensors.index.json", []byte(ternIndex[:60]), ErrCorrupt},
		{"index without a weight map", "model.safetensors.index.json", []byte(`{"metadata": {}}`), ErrCorrupt},
		{"index with an empty weight map", "model.safetensors.index.json", []byte(`{"weight_map": {}}`), ErrCorrupt},
		{"index with a path", "model.safetensors.index.json", []byte(`{"weight_map": {"a": "../other/model.safetensors"}}`), ErrCorrupt},
		{"shard that is a text file", shard, []byte("version https://example.invalid/spec/v1\nsize 2816\n"), ErrNotSafetensors},
		{"shard with a wrong shape", shard, rawWeightFile(`{"a":`+entry("F32", "[3]", "[0,4]")+`}`, 4), ErrCorrupt},
		{"shard of zero bytes", shard, make([]byte, 4096), ErrCorrupt},
		{"shard with a header that does not end", shard, rawWeightFile(`{"a":`+entry("F32", "[1]", "[0,4]"), 4), ErrCorrupt},
	}
	kinds := []error{ErrNotCheckpoint, ErrNotSafetensors, ErrTruncated, ErrCorrupt}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := ternFolder()
			files[tt.file] = tt.data
			info, err := Read(t.Context(), writeFolder(t, files))
			if err == nil {
				t.Fatalf("Read returned %+v, want an error", info)
			}
			for _, kind := range kinds {
				if got, want := errors.Is(err, kind), errors.Is(kind, tt.want); got != want {
					t.Errorf("errors.Is(%q, %q) = %v, want %v", err, kind, got, want)
				}
			}
			if !strings.Contains(err.Error(), tt.file) {
				t.Errorf("the error %q does not name the file %s", err, tt.file)
			}
		})
	}
}

// A shard that is cut short is a state of the checkpoint and not an error:
// the model can still be shown, as one that is not complete.
func TestReadTruncatedShard(t *testing.T) {
	shard := "model-00001-of-00002.safetensors"
	valid := ternFolder()[shard]
	// A cut inside the data leaves the header whole, and the header states
	// the size that the file should have.
	cuts := []struct {
		name   string
		data   []byte
		stated int64
	}{
		{"inside the data", valid[:len(valid)-100], int64(len(valid))},
		{"one byte short", valid[:len(valid)-1], int64(len(valid))},
		{"inside the header", valid[:40], 0},
		{"inside the length", valid[:5], 0},
		{"an empty file", nil, 0},
	}
	for _, tt := range cuts {
		name, data := tt.name, tt.data
		t.Run(name, func(t *testing.T) {
			files := ternFolder()
			files[shard] = data
			dir := writeFolder(t, files)
			info, err := Read(t.Context(), dir)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			want := Shard{Path: filepath.Join(dir, shard), Present: true, DiskBytes: int64(len(data)), StatedBytes: tt.stated, Truncated: true}
			if len(info.Shards) != 2 || info.Shards[0] != want {
				t.Fatalf("Shards = %+v, want the first as %+v", info.Shards, want)
			}
			if other := info.Shards[1]; !other.Present || other.Truncated || info.Complete() {
				t.Errorf("Shards[1] = %+v, Complete = %v, want the second whole and the checkpoint not complete", other, info.Complete())
			}
			wantStated := int64(0)
			if tt.stated > 0 {
				wantStated = tt.stated + info.Shards[1].StatedBytes
			}
			if info.StatedBytes != wantStated {
				t.Errorf("StatedBytes = %d, want %d", info.StatedBytes, wantStated)
			}
			// The counts are those of the shard that is whole.
			if info.Tensors != 4 || info.Params != 16*16+16+8+1 || info.DiskBytes != int64(len(data))+info.Shards[1].DiskBytes {
				t.Errorf("Tensors, Params, DiskBytes = %d, %d, %d", info.Tensors, info.Params, info.DiskBytes)
			}
			if info.ModelType != "tern" || info.ContextLength != 65536 {
				t.Errorf("ModelType = %q, ContextLength = %d: the facts of the JSON files are still read", info.ModelType, info.ContextLength)
			}
		})
	}
}

func TestDTypeFromTheHeaders(t *testing.T) {
	tests := []struct {
		name    string
		tensors []testTensor
		want    string
	}{
		{"float16", []testTensor{{"a", "F16", []int64{100}}, {"b", "F32", []int64{10}}}, "float16"},
		{"bfloat16", []testTensor{{"a", "BF16", []int64{100}}, {"b", "I64", []int64{10}}}, "bfloat16"},
		{"float32", []testTensor{{"a", "F32", []int64{11}}, {"b", "F16", []int64{10}}}, "float32"},
		{"float64", []testTensor{{"a", "F64", []int64{3}}}, "float64"},
		{"the whole numbers", []testTensor{{"a", "I8", []int64{9}}, {"b", "I16", []int64{8}}, {"c", "I32", []int64{7}}}, "int8"},
		{"bool", []testTensor{{"a", "BOOL", []int64{9}}}, "bool"},
		{"a tie goes to the name that sorts first", []testTensor{{"a", "F32", []int64{10}}, {"b", "F16", []int64{10}}}, "float16"},
		{"a dtype without a PyTorch name", []testTensor{{"a", "F8_E4M3", []int64{9}}}, "F8_E4M3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFolder(t, map[string][]byte{"config.json": []byte(`{"model_type": "tern"}`), "model.safetensors": weightFile(nil, tt.tensors...)})
			info, err := Read(t.Context(), dir)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if info.DType != tt.want || info.DTypeOrigin != OriginHeader {
				t.Errorf("DType = %q (%s), want %q (header)", info.DType, info.DTypeOrigin, tt.want)
			}
		})
	}

	// Weights without a parameter say nothing.
	dir := writeFolder(t, map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": weightFile(nil)})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if info.DType != "" || info.DTypeOrigin != OriginUnknown || !info.Complete() {
		t.Errorf("DType = %q (%s), Complete = %v, want unknown and complete", info.DType, info.DTypeOrigin, info.Complete())
	}
}

func TestReadFollowsLinks(t *testing.T) {
	store := writeFolder(t, map[string][]byte{
		"blob-config":  []byte(ternConfig),
		"blob-weights": weightFile(nil, ternShardOne()...),
	})
	dir := t.TempDir()
	links := map[string]string{
		"config.json":                      filepath.Join(store, "blob-config"),
		"model-00001-of-00002.safetensors": filepath.Join(store, "blob-weights"),
		"model-00002-of-00002.safetensors": filepath.Join(store, "blob-that-is-not-there"),
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("this system does not let the test make a link: %v", err)
		}
	}
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if info.ModelType != "tern" || len(info.Shards) != 2 || !info.Shards[0].Present || info.Shards[1].Present {
		t.Errorf("ModelType = %q, Shards = %+v, want the first shard present and the second not", info.ModelType, info.Shards)
	}
	if info.Shards[0].DiskBytes != info.DiskBytes || info.DiskBytes == 0 {
		t.Errorf("Shards[0].DiskBytes = %d, DiskBytes = %d, want the size of the file behind the link", info.Shards[0].DiskBytes, info.DiskBytes)
	}
}

func TestReadIndexNames(t *testing.T) {
	read := func(name string) ([]string, error) {
		return readIndex(newLexer(strings.NewReader(`{"weight_map": {"a": ` + mustJSON(name) + `}}`)))
	}
	good := []string{
		"model.safetensors", "model-00001-of-00002.safetensors", "weights of the model.safetensors", "mod\u00e8le.safetensors",
		"model.bin", "..model.safetensors", strings.Repeat("n", maxShardNameBytes),
		"sub/model.safetensors", "tensors/model-00001-of-00004.safetensors", "a/b/model.safetensors",
	}
	for _, name := range good {
		if got, err := read(name); err != nil || len(got) != 1 || got[0] != name {
			t.Errorf("index with the shard %q = %v, %v", name, got, err)
		}
	}
	bad := []string{
		"", ".", "..", "../model.safetensors", "/model.safetensors", `sub\model.safetensors`,
		`..\model.safetensors`, "c:model.safetensors", "model.safetensors:stream", "a\x00b", strings.Repeat("n", maxShardNameBytes+1),
		"sub//model.safetensors", "sub/./model.safetensors", "sub/../model.safetensors", "sub/../../model.safetensors",
		"./model.safetensors", "sub/", "sub/..", "C:/model.safetensors", "//server/share/model.safetensors",
	}
	for _, name := range bad {
		if got, err := read(name); !errors.Is(err, ErrCorrupt) {
			t.Errorf("index with the shard %q = %v, %v, want ErrCorrupt", name, got, err)
		}
	}
	for _, value := range []string{`7`, `null`, `["model.safetensors"]`, `{"file": "model.safetensors"}`} {
		_, err := readIndex(newLexer(strings.NewReader(`{"weight_map": {"a": ` + value + `}}`)))
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("index with the shard %s: error = %v, want ErrCorrupt", value, err)
		}
	}
	for _, text := range []string{`{"weight_map": 7}`, `{"weight_map": null}`, `{"weight_map": ["a"]}`, `{"weight_map": {"a": "x"}, "weight_map": {"b": "y"}}`} {
		if _, err := readIndex(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("index %s: error = %v, want ErrCorrupt", text, err)
		}
	}
}

func TestReadIndexLimits(t *testing.T) {
	index := func(shards int) string {
		var text strings.Builder
		text.WriteString(`{"weight_map": {`)
		for n := range shards {
			if n > 0 {
				text.WriteString(",")
			}
			fmt.Fprintf(&text, `"tensor.%d": "model-%05d.safetensors"`, n, n)
		}
		text.WriteString(`}}`)
		return text.String()
	}
	got, err := readIndex(newLexer(strings.NewReader(index(maxShards))))
	if err != nil || len(got) != maxShards || !slices.IsSorted(got) {
		t.Errorf("index with %d shards: %d names, %v", maxShards, len(got), err)
	}
	if _, err := readIndex(newLexer(strings.NewReader(index(maxShards + 1)))); !errors.Is(err, ErrCorrupt) {
		t.Errorf("index with %d shards: error = %v, want ErrCorrupt", maxShards+1, err)
	}
}

// The index names every tensor. The walk keeps the names of the shards only.
func TestReadIndexDoesNotGrowWithTheTensors(t *testing.T) {
	var text strings.Builder
	text.WriteString(`{"metadata": {"total_size": 1234}, "weight_map": {`)
	for n := range 100_000 {
		if n > 0 {
			text.WriteString(",")
		}
		fmt.Fprintf(&text, `"model.layers.%d.attention.projection.weight": "model-%05d-of-00003.safetensors"`, n, n%3+1)
	}
	text.WriteString(`}}`)
	file := text.String()

	var shards []string
	var err error
	got := allocated(func() { shards, err = readIndex(newLexer(strings.NewReader(file))) })
	if err != nil || len(shards) != 3 || shards[2] != "model-00003-of-00003.safetensors" {
		t.Fatalf("readIndex = %v, %v", shards, err)
	}
	if limit := uint64(256 << 10); got > limit {
		t.Errorf("the read of %d bytes allocated %d, want at most %d", len(file), got, limit)
	}
}

func TestNumberedSet(t *testing.T) {
	tests := []struct {
		name       string
		wantPrefix string
		wantCount  int
	}{
		{"model-00001-of-00004.safetensors", "model", 4},
		{"model-00004-of-00004.safetensors", "model", 4},
		{"tern-9b-00002-of-00012.safetensors", "tern-9b", 12},
		{"-00001-of-00001.safetensors", "", 1},
		{"model-00001-of-04096.safetensors", "model", maxShards},
		{"model-00001-of-04097.safetensors", "", 0},
		{"model-00005-of-00004.safetensors", "", 0},
		{"model-00000-of-00004.safetensors", "", 0},
		{"model-00001-of-00000.safetensors", "", 0},
		{"model-0001-of-0004.safetensors", "", 0},
		{"model-000001-of-000004.safetensors", "", 0},
		{"model_00001-of-00004.safetensors", "", 0},
		{"model-00001_of_00004.safetensors", "", 0},
		{"model-0000a-of-00004.safetensors", "", 0},
		{"model-00001-of-00004.bin", "", 0},
		{"model-00001-of-00004", "", 0},
		{"model.safetensors", "", 0},
		{".safetensors", "", 0},
		{"", "", 0},
	}
	for _, tt := range tests {
		prefix, count, ok := numberedSet(tt.name)
		if prefix != tt.wantPrefix || count != tt.wantCount || ok != (tt.wantCount > 0) {
			t.Errorf("numberedSet(%q) = %q, %d, %v, want %q, %d", tt.name, prefix, count, ok, tt.wantPrefix, tt.wantCount)
		}
	}
	if got := setName("model", 2, 4); got != "model-00002-of-00004.safetensors" {
		t.Errorf("setName = %q", got)
	}
}

func TestReadTheLargestNumberedSet(t *testing.T) {
	weights := weightFile(nil)
	// One file of a large set names every file of the set.
	dir := writeFolder(t, map[string][]byte{"config.json": []byte(`{}`), "a-00001-of-04096.safetensors": weights})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(info.Shards) != maxShards || info.Complete() || !info.Shards[0].Present || info.Shards[1].Present {
		t.Errorf("%d shards, Complete = %v", len(info.Shards), info.Complete())
	}
	// The reader takes one set, so two such sets are not more than it lists.
	dir = writeFolder(t, map[string][]byte{
		"config.json":                  []byte(`{}`),
		"a-00001-of-04096.safetensors": weights,
		"b-00001-of-04096.safetensors": weights,
	})
	info, err = Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	other := []WeightFile{{Path: filepath.Join(dir, "b-00001-of-04096.safetensors"), DiskBytes: int64(len(weights))}}
	if len(info.Shards) != maxShards || info.Shards[0].Path != filepath.Join(dir, "a-00001-of-04096.safetensors") || !slices.Equal(info.OtherWeights, other) {
		t.Errorf("%d shards, the first is %s, OtherWeights = %+v", len(info.Shards), filepath.Base(info.Shards[0].Path), info.OtherWeights)
	}
}

func TestReadFolderWithManyEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("the test makes some thousands of files")
	}
	dir := writeFolder(t, map[string][]byte{"config.json": []byte(ternConfig), "model.safetensors": weightFile(nil, ternShardOne()...)})
	// The two files above and these make one entry more than the limit.
	for n := range maxFolderEntries - 1 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("part-%05d.txt", n)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Read(t.Context(), dir); !errors.Is(err, ErrNotCheckpoint) {
		t.Errorf("a folder of %d entries: error = %v, want ErrNotCheckpoint", maxFolderEntries+1, err)
	}
	if err := os.Remove(filepath.Join(dir, "part-00000.txt")); err != nil {
		t.Fatal(err)
	}
	if info, err := Read(t.Context(), dir); err != nil || !info.Complete() {
		t.Errorf("a folder of %d entries: %+v, %v", maxFolderEntries, info, err)
	}
}

func TestJSONFileSizeLimit(t *testing.T) {
	dir := writeFolder(t, map[string][]byte{"config.json": []byte(ternConfig)})
	var c config
	found, err := walkJSONFile(t.Context(), dir, "config.json", int64(len(ternConfig)), c.read)
	if !found || err != nil || c.modelType != "tern" {
		t.Errorf("a file at the limit: found = %v, error = %v, modelType = %q", found, err, c.modelType)
	}
	found, err = walkJSONFile(t.Context(), dir, "config.json", int64(len(ternConfig))-1, c.read)
	if !found || !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "config.json") {
		t.Errorf("a file over the limit: found = %v, error = %v, want ErrCorrupt", found, err)
	}
	found, err = walkJSONFile(t.Context(), dir, "none.json", 100, c.read)
	if found || err != nil {
		t.Errorf("a file that is not there: found = %v, error = %v", found, err)
	}
}

// Each shard has a limit on its dtypes. The limit also holds for the shards
// together.
func TestReadLimitsTheDTypesOfAllShards(t *testing.T) {
	shard := func(first int) []byte {
		var entries []string
		for n := range maxDTypes/2 + 1 {
			entries = append(entries, fmt.Sprintf(`"t%d":%s`, n, entry(fmt.Sprintf("X%d", first+n), "[0]", "[0,0]")))
		}
		return rawWeightFile("{"+strings.Join(entries, ",")+"}", 0)
	}
	files := map[string][]byte{"config.json": []byte(`{}`), "a.safetensors": shard(0), "b.safetensors": shard(0)}
	info, err := Read(t.Context(), writeFolder(t, files))
	if err != nil || len(info.ParamsByDType) != maxDTypes/2+1 {
		t.Fatalf("two shards with the same dtypes: %d dtypes, %v", len(info.ParamsByDType), err)
	}
	files["b.safetensors"] = shard(1000)
	if _, err := Read(t.Context(), writeFolder(t, files)); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "b.safetensors") {
		t.Errorf("two shards with other dtypes: error = %v, want ErrCorrupt for the second", err)
	}
}

func TestComplete(t *testing.T) {
	whole := Shard{Present: true, DiskBytes: 64, StatedBytes: 64}
	tests := []struct {
		name   string
		shards []Shard
		want   bool
	}{
		{"no shard", nil, false},
		{"one shard", []Shard{whole}, true},
		{"two shards", []Shard{whole, whole}, true},
		{"a shard is missing", []Shard{whole, {}}, false},
		{"a shard is cut inside its data", []Shard{whole, {Present: true, DiskBytes: 32, StatedBytes: 64, Truncated: true}}, false},
		{"a shard is cut inside its header", []Shard{{Present: true, DiskBytes: 4, Truncated: true}, whole}, false},
		// Bytes after the last tensor do not make a shard incomplete.
		{"a shard is longer than it states", []Shard{{Present: true, DiskBytes: 96, StatedBytes: 64}}, true},
	}
	for _, tt := range tests {
		if got := (&Info{Shards: tt.shards}).Complete(); got != tt.want {
			t.Errorf("%s: Complete() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestMostParams(t *testing.T) {
	tests := []struct {
		counts map[string]int64
		want   string
	}{
		{map[string]int64{"F16": 10, "F32": 3}, "F16"},
		{map[string]int64{"F16": 10, "F32": 10, "BF16": 10}, "BF16"},
		{map[string]int64{"I64": 0}, "I64"},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := mostParams(tt.counts); got != tt.want {
			t.Errorf("mostParams(%v) = %q, want %q", tt.counts, got, tt.want)
		}
	}
}

// TestReadShardsInASubfolder: an index can name its shards in a subfolder.
func TestReadShardsInASubfolder(t *testing.T) {
	files := ternFolder()
	one, two := files["model-00001-of-00002.safetensors"], files["model-00002-of-00002.safetensors"]
	delete(files, "model-00001-of-00002.safetensors")
	delete(files, "model-00002-of-00002.safetensors")
	files["model.safetensors.index.json"] = []byte(strings.ReplaceAll(ternIndex, `"model-0000`, `"tensors/model-0000`))
	dir := writeFolder(t, files)
	sub := filepath.Join(dir, "tensors")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"model-00001-of-00002.safetensors": one, "model-00002-of-00002.safetensors": two} {
		if err := os.WriteFile(filepath.Join(sub, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Complete() || len(info.Shards) != 2 {
		t.Fatalf("complete %v, shards %+v, want two whole shards", info.Complete(), info.Shards)
	}
	if want := filepath.Join(sub, "model-00001-of-00002.safetensors"); info.Shards[0].Path != want {
		t.Errorf("first shard %q, want %q", info.Shards[0].Path, want)
	}
	if want := int64(len(one) + len(two)); info.DiskBytes != want {
		t.Errorf("DiskBytes = %d, want %d", info.DiskBytes, want)
	}
	if len(info.OtherWeights) != 0 {
		t.Errorf("OtherWeights = %+v, want none", info.OtherWeights)
	}
}

// TestReadRefusesAShardBelowALinkedFolder: the index names its shards in a
// subfolder, and that subfolder is a link to a folder outside the checkpoint.
// The reader must not read the shards there. It counts them as missing.
func TestReadRefusesAShardBelowALinkedFolder(t *testing.T) {
	files := ternFolder()
	one, two := files["model-00001-of-00002.safetensors"], files["model-00002-of-00002.safetensors"]
	delete(files, "model-00001-of-00002.safetensors")
	delete(files, "model-00002-of-00002.safetensors")
	files["model.safetensors.index.json"] = []byte(strings.ReplaceAll(ternIndex, `"model-0000`, `"tensors/model-0000`))
	dir := writeFolder(t, files)
	outside := t.TempDir()
	for name, data := range map[string][]byte{"model-00001-of-00002.safetensors": one, "model-00002-of-00002.safetensors": two} {
		if err := os.WriteFile(filepath.Join(outside, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "tensors")); err != nil {
		t.Skipf("the system cannot make a symbolic link, so the test cannot run: %v", err)
	}

	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Complete() {
		t.Error("the checkpoint is complete, although its shards lie below a link")
	}
	if info.DiskBytes != 0 {
		t.Errorf("DiskBytes = %d, want 0: no shard is read through the link", info.DiskBytes)
	}
	for _, s := range info.Shards {
		if s.Present {
			t.Errorf("shard %q is present, want missing", s.Path)
		}
		rel, err := filepath.Rel(dir, s.Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Errorf("shard path %q lies outside the checkpoint folder %q", s.Path, dir)
		}
	}
}
