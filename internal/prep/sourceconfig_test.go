package prep

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The configs of these tests are invented. Their sizes and names are not those of
// any published model.

// qwen35Config returns an invented config of the Qwen3.5 family with the given
// number of value heads. The extra text keys and the top-level quantization are
// added as given.
func qwen35Config(valueHeads int, textType, extra, quant string) string {
	cfg := fmt.Sprintf(`{"model_type":"qwen3_5","text_config":{"model_type":%q,"linear_num_key_heads":16,"linear_num_value_heads":%d,"linear_key_head_dim":128,"linear_value_head_dim":128%s}`,
		textType, valueHeads, extra)
	if quant != "" {
		cfg += `,"quantization_config":` + quant
	}
	return cfg + "}"
}

const (
	quantModelOptMixed = `{"quant_method":"modelopt","quant_algo":"MIXED_PRECISION"}`
	quantModelOptNVFP4 = `{"quant_method":"modelopt","quant_algo":"NVFP4"}`
	quantModelOptFP8   = `{"quant_method":"modelopt","quant_algo":"FP8"}`
	quantCompressed    = `{"quant_method":"compressed-tensors","format":"nvfp4-pack-quantized"}`
)

func TestReadCheckpointConfig(t *testing.T) {
	base := `{"model_type":"qwen3_5_text"}`
	tests := []struct {
		name    string
		content string
		// kind is "" for a regular file, or "missing", "link", "dir" or "big".
		kind    string
		want    checkpointConfig
		wantErr bool
	}{
		{name: "modelopt MIXED_PRECISION", content: `{"model_type":"qwen3_5","text_config":{"model_type":"qwen3_5_text"},"quantization_config":` + quantModelOptMixed + `}`,
			want: checkpointConfig{ModelType: "qwen3_5", TextModelType: "qwen3_5_text",
				Quant: quantFacts{Found: true, Method: "modelopt", Algo: "MIXED_PRECISION"}, TopQuant: quantFacts{Found: true, Method: "modelopt", Algo: "MIXED_PRECISION"}}},
		{name: "compressed-tensors format at the top", content: `{"model_type":"qwen3_5_text","quantization_config":` + quantCompressed + `}`,
			want: checkpointConfig{ModelType: "qwen3_5_text", TextModelType: "qwen3_5_text",
				Quant: quantFacts{Found: true, Method: "compressed-tensors", Format: "nvfp4-pack-quantized"}, TopQuant: quantFacts{Found: true, Method: "compressed-tensors", Format: "nvfp4-pack-quantized"}}},
		{name: "format only in a config group", content: `{"model_type":"qwen3_5_text","quantization_config":{"quant_method":"compressed-tensors","config_groups":{"group_1":{"format":"float-quantized"},"group_0":{"format":"nvfp4-pack-quantized"},"group_2":{"targets":["x"]}}}}`,
			want: checkpointConfig{ModelType: "qwen3_5_text", TextModelType: "qwen3_5_text",
				Quant: quantFacts{Found: true, Method: "compressed-tensors", GroupFormats: []string{"nvfp4-pack-quantized", "float-quantized"}}, TopQuant: quantFacts{Found: true, Method: "compressed-tensors", GroupFormats: []string{"nvfp4-pack-quantized", "float-quantized"}}}},
		{name: "compression_config", content: `{"model_type":"qwen3_5_text","compression_config":` + quantCompressed + `}`,
			want: checkpointConfig{ModelType: "qwen3_5_text", TextModelType: "qwen3_5_text",
				Quant: quantFacts{Found: true, Method: "compressed-tensors", Format: "nvfp4-pack-quantized"}}},
		{name: "text_config quantization_config", content: `{"model_type":"qwen3_5","text_config":{"model_type":"qwen3_5_text","quantization_config":` + quantModelOptNVFP4 + `}}`,
			want: checkpointConfig{ModelType: "qwen3_5", TextModelType: "qwen3_5_text",
				Quant: quantFacts{Found: true, Method: "modelopt", Algo: "NVFP4"}}},
		{name: "no quantization", content: base, want: checkpointConfig{ModelType: "qwen3_5_text", TextModelType: "qwen3_5_text"}},
		{name: "duplicate key, the last wins", content: `{"model_type":"qwen3_5_text","model_type":"qwen3_5_moe_text"}`,
			want: checkpointConfig{ModelType: "qwen3_5_moe_text", TextModelType: "qwen3_5_moe_text"}},
		{name: "Model_Type in another case is not read", content: `{"Model_Type":"qwen3_5_text"}`, want: checkpointConfig{}},
		{name: "a value of the wrong kind is absent", content: `{"model_type":5,"text_config":"x","quantization_config":[1]}`, want: checkpointConfig{}},
		{name: "not an object", content: `["qwen3_5_text"]`, wantErr: true},
		{name: "null", content: `null`, wantErr: true},
		{name: "trailing object", content: base + ` {}`, wantErr: true},
		{name: "trailing data", content: base + ` x`, wantErr: true},
		{name: "NaN", content: `{"model_type": NaN}`, wantErr: true},
		{name: "exactly the limit", content: base + strings.Repeat(" ", maxConfigBytes-len(base)),
			want: checkpointConfig{ModelType: "qwen3_5_text", TextModelType: "qwen3_5_text"}},
		{name: "one byte over the limit", kind: "big", wantErr: true},
		{name: "a link", content: base, kind: "link", wantErr: true},
		{name: "a folder named config.json", kind: "dir", wantErr: true},
		{name: "missing file", kind: "missing", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			switch tt.kind {
			case "missing":
			case "dir":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "link":
				target := filepath.Join(dir, "real.json")
				writeFile(t, target, tt.content)
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("the test cannot make a link: %v", err)
				}
			case "big":
				writeFile(t, path, strings.Repeat(" ", maxConfigBytes+1))
			default:
				writeFile(t, path, tt.content)
			}
			got, err := readCheckpointConfig(dir)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("readCheckpointConfig = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ModelType != tt.want.ModelType || got.TextModelType != tt.want.TextModelType {
				t.Errorf("model types = %q, %q; want %q, %q", got.ModelType, got.TextModelType, tt.want.ModelType, tt.want.TextModelType)
			}
			if !reflect.DeepEqual(got.Quant, tt.want.Quant) {
				t.Errorf("Quant = %+v, want %+v", got.Quant, tt.want.Quant)
			}
			if !reflect.DeepEqual(got.TopQuant, tt.want.TopQuant) {
				t.Errorf("TopQuant = %+v, want %+v", got.TopQuant, tt.want.TopQuant)
			}
		})
	}
}

func TestCheckConfigQwen35(t *testing.T) {
	rule := mustRecipe(t, "checkpoint-qwen35").Config
	tests := []struct {
		name       string
		config     string
		wantCode   string
		wantDetail map[string]any
	}{
		{"48 value heads pass", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed), "", nil},
		{"32 value heads are a size the converter does not take", qwen35Config(32, "qwen3_5_text", "", quantModelOptMixed),
			apitypes.CodePrepSourceShapeUnsupported, map[string]any{"key": "linear_num_value_heads"}},
		{"num_experts present", qwen35Config(48, "qwen3_5_text", `,"num_experts":0`, quantModelOptMixed),
			apitypes.CodePrepSourceShapeUnsupported, map[string]any{"key": "num_experts"}},
		{"hc_count present", qwen35Config(48, "qwen3_5_text", `,"hc_count":4`, quantModelOptMixed),
			apitypes.CodePrepSourceShapeUnsupported, map[string]any{"key": "hc_count"}},
		{"the MoE text type", qwen35Config(48, "qwen3_5_moe_text", "", quantModelOptMixed), apitypes.CodePrepRecipeNotForSource, nil},
		{"no quantization", qwen35Config(48, "qwen3_5_text", "", ""), apitypes.CodePrepSourceNotNVFP4,
			map[string]any{"need": apitypes.PrepNeedNVFP4, "found": apitypes.PrepFoundNone}},
		{"FP8 modelopt", qwen35Config(48, "qwen3_5_text", "", quantModelOptFP8), apitypes.CodePrepSourceNotNVFP4,
			map[string]any{"need": apitypes.PrepNeedNVFP4, "found": apitypes.PrepFoundOther}},
		{"NVFP4 modelopt passes", qwen35Config(48, "qwen3_5_text", "", quantModelOptNVFP4), "", nil},
		{"compressed-tensors NVFP4 passes", qwen35Config(48, "qwen3_5_text", "", quantCompressed), "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := parseCheckpointConfig([]byte(tt.config))
			if err != nil {
				t.Fatal(err)
			}
			code, detail := checkConfig(rule, cfg)
			if code != tt.wantCode {
				t.Fatalf("code = %q, want %q", code, tt.wantCode)
			}
			if !reflect.DeepEqual(detail, tt.wantDetail) {
				t.Errorf("detail = %v, want %v", detail, tt.wantDetail)
			}
		})
	}
}

func TestCheckConfigZeroRuleChecksNothing(t *testing.T) {
	cfg, err := parseCheckpointConfig([]byte(`{"model_type":"llama"}`))
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := checkConfig(ConfigRule{}, cfg); code != "" {
		t.Errorf("the zero rule gave %q", code)
	}
}

// mustRecipe returns the recipe with the ID, and fails the test when there is none.
func mustRecipe(t *testing.T, id string) Recipe {
	t.Helper()
	r, ok := RecipeByID(id)
	if !ok {
		t.Fatalf("no recipe %s", id)
	}
	return r
}
