package checkpoint

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func readConfig(t *testing.T, text string) config {
	t.Helper()
	var c config
	if err := c.read(newLexer(strings.NewReader(text))); err != nil {
		t.Fatalf("read the config %s: %v", text, err)
	}
	return c
}

func TestConfig(t *testing.T) {
	c := readConfig(t, `{
		"architectures": ["HeronForConditionalGeneration"],
		"auto_map": {
			"AutoConfig": "configuration_heron.HeronConfig",
			"AutoModelForCausalLM": "modeling_heron.HeronForConditionalGeneration"
		},
		"dtype": "float16",
		"model_type": "heron",
		"quantization_config": {
			"config_groups": {"group_0": {"targets": ["Linear"], "weights": {"num_bits": 4}}},
			"format": "nvfp4-pack-quantized",
			"quant_method": "compressed-tensors"
		},
		"text_config": {"max_position_embeddings": 131072, "model_type": "heron_text", "vocab_size": 64},
		"torch_dtype": "bfloat16",
		"vision_config": {"image_size": 448, "max_position_embeddings": 1024, "model_type": "heron_vision"}
	}`)
	if !slices.Equal(c.architectures, []string{"HeronForConditionalGeneration"}) || c.modelType != "heron" {
		t.Errorf("architectures, modelType = %v, %q", c.architectures, c.modelType)
	}
	if c.dtype != "float16" {
		t.Errorf("dtype = %q, want float16: dtype wins over torch_dtype", c.dtype)
	}
	if c.quant.method != "compressed-tensors" || c.quant.format != "nvfp4-pack-quantized" {
		t.Errorf("quantMethod, quantFormat = %q, %q", c.quant.method, c.quant.format)
	}
	if !c.hasVision {
		t.Error("hasVision = false, want true")
	}
	if c.context != 131072 || c.contextKey != "text_config.max_position_embeddings" {
		t.Errorf("context = %d from %q, want 131072 from text_config.max_position_embeddings", c.context, c.contextKey)
	}
	wantMap := map[string]string{
		"AutoConfig":           "configuration_heron.HeronConfig",
		"AutoModelForCausalLM": "modeling_heron.HeronForConditionalGeneration",
	}
	if !maps.Equal(c.autoMap.entries, wantMap) || c.autoMap.members != 2 {
		t.Errorf("autoMap = %+v, want %v", c.autoMap, wantMap)
	}
}

func TestConfigContextLength(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		want    int64
		wantKey string
	}{
		{"max_position_embeddings", `{"max_position_embeddings": 4096}`, 4096, "max_position_embeddings"},
		{"n_positions", `{"n_positions": 1024}`, 1024, "n_positions"},
		{"max_seq_len", `{"max_seq_len": 8192}`, 8192, "max_seq_len"},
		{"all three", `{"max_seq_len": 3, "n_positions": 2, "max_position_embeddings": 1}`, 1, "max_position_embeddings"},
		{"the last two", `{"max_seq_len": 3, "n_positions": 2}`, 2, "n_positions"},
		{"text_config only", `{"text_config": {"n_positions": 2048}}`, 2048, "text_config.n_positions"},
		{"the model wins over its text part", `{"text_config": {"max_position_embeddings": 77}, "max_seq_len": 32768}`, 32768, "max_seq_len"},
		{"a placeholder in the model, a number in the text part", `{"max_position_embeddings": 1e30, "text_config": {"max_position_embeddings": 4096}}`, 4096, "text_config.max_position_embeddings"},
		{"a placeholder first, a number second", `{"max_position_embeddings": 0, "n_positions": 512}`, 512, "n_positions"},
		{"a float that is whole", `{"max_position_embeddings": 131072.0}`, 131072, "max_position_embeddings"},
		{"an exponent", `{"max_position_embeddings": 1e5}`, 100000, "max_position_embeddings"},
		{"the largest length", `{"max_position_embeddings": 1073741824}`, 1 << 30, "max_position_embeddings"},
		{"above the largest length", `{"max_position_embeddings": 1073741825}`, 0, ""},
		{"the placeholder of the tokenizers", `{"max_position_embeddings": 1000000000000000019884624838656}`, 0, ""},
		{"the largest 32-bit number", `{"max_position_embeddings": 2147483647}`, 0, ""},
		{"the largest 64-bit number", `{"max_position_embeddings": 18446744073709551615}`, 0, ""},
		{"out of the range of a float", `{"max_position_embeddings": 1e999}`, 0, ""},
		{"zero", `{"max_position_embeddings": 0}`, 0, ""},
		{"negative", `{"max_position_embeddings": -1}`, 0, ""},
		{"a fraction", `{"max_position_embeddings": 4096.5}`, 0, ""},
		{"a string", `{"max_position_embeddings": "4096"}`, 0, ""},
		{"null", `{"max_position_embeddings": null}`, 0, ""},
		{"a list", `{"max_position_embeddings": [4096]}`, 0, ""},
		{"text_config of null", `{"text_config": null}`, 0, ""},
		{"text_config that is a string", `{"text_config": "max_position_embeddings"}`, 0, ""},
		{"the key twice", `{"max_position_embeddings": 1, "max_position_embeddings": 2}`, 2, "max_position_embeddings"},
		{"text_config twice", `{"text_config": {"n_positions": 1}, "text_config": {"max_seq_len": 2}}`, 2, "text_config.max_seq_len"},
		{"a key of the vision part is not used", `{"vision_config": {"max_position_embeddings": 1024}}`, 0, ""},
		{"none", `{}`, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := readConfig(t, tt.text)
			if c.context != tt.want || c.contextKey != tt.wantKey {
				t.Errorf("context = %d from %q, want %d from %q", c.context, c.contextKey, tt.want, tt.wantKey)
			}
		})
	}
}

func TestConfigValuesOfTheWrongKind(t *testing.T) {
	texts := []string{
		`{"architectures": "TernForCausalLM", "model_type": 7, "torch_dtype": null, "dtype": ["float16"],
		  "quantization_config": "awq", "vision_config": null, "auto_map": ["a"], "text_config": 7}`,
		`{"architectures": null, "model_type": {"name": "tern"}, "torch_dtype": true, "dtype": 16,
		  "quantization_config": null, "auto_map": null, "text_config": [{"max_position_embeddings": 4096}]}`,
		`{"architectures": {"0": "TernForCausalLM"}, "quantization_config": {"quant_method": 4, "format": null}, "auto_map": {}}`,
		`{"model_type": "` + strings.Repeat("m", maxTextBytes+1) + `", "architectures": ["` + strings.Repeat("a", maxTextBytes+1) + `"],
		  "auto_map": "` + strings.Repeat("c", maxTextBytes+1) + `"}`,
		`{}`,
	}
	for _, text := range texts {
		c := readConfig(t, text)
		if len(c.architectures) != 0 || c.autoMap.members != 0 || c.autoMap.entries != nil || c.modelType != "" || c.dtype != "" ||
			c.quant.method != "" || c.quant.format != "" || c.hasVision || c.context != 0 || c.contextKey != "" {
			t.Errorf("config %s gave %+v, want nothing", text, c)
		}
	}
}

func TestConfigDType(t *testing.T) {
	tests := map[string]string{
		`{"torch_dtype": "bfloat16"}`:                    "bfloat16",
		`{"dtype": "float16"}`:                           "float16",
		`{"dtype": "float16", "torch_dtype": "float32"}`: "float16",
		`{"torch_dtype": "float32", "dtype": "float16"}`: "float16",
		`{"dtype": null, "torch_dtype": "float32"}`:      "float32",
		`{"dtype": "", "torch_dtype": "float32"}`:        "float32",
		`{"torch_dtype": "float32", "torch_dtype": 7}`:   "",
		`{"model_type": "tern"}`:                         "",
	}
	for text, want := range tests {
		if got := readConfig(t, text).dtype; got != want {
			t.Errorf("config %s: dtype = %q, want %q", text, got, want)
		}
	}
}

func TestConfigQuant(t *testing.T) {
	tests := []struct {
		text       string
		wantMethod string
		wantFormat string
	}{
		{`{"quantization_config": {"quant_method": "awq", "bits": 4}}`, "awq", ""},
		{`{"quantization_config": {"format": "float-quantized"}}`, "", "float-quantized"},
		{`{"quantization_config": {"bits": 4}}`, "", ""},
		{`{"quantization_config": {}}`, "", ""},
		// The last one counts, also when it holds less.
		{`{"quantization_config": {"quant_method": "awq"}, "quantization_config": {"format": "pack-quantized"}}`, "", "pack-quantized"},
		{`{"quantization_config": {"quant_method": "awq"}, "quantization_config": null}`, "", ""},
		// A key of that name in another object is not the quantisation.
		{`{"vision_config": {"quant_method": "awq"}, "format": "pt", "quant_method": "gptq"}`, "", ""},
	}
	for _, tt := range tests {
		c := readConfig(t, tt.text)
		if c.quant.method != tt.wantMethod || c.quant.format != tt.wantFormat {
			t.Errorf("config %s: quantMethod, quantFormat = %q, %q, want %q, %q", tt.text, c.quant.method, c.quant.format, tt.wantMethod, tt.wantFormat)
		}
	}
}

func TestConfigVision(t *testing.T) {
	long := strings.Repeat("v", maxValueTextBytes+1)
	tests := map[string]bool{
		`{"vision_config": {"image_size": 448}}`: true,
		`{"vision_config": {}}`:                  true,
		`{"vision_config": null}`:                false,
		`{}`:                                     false,
		// A vision part under the config of another part.
		`{"thinker_config": {"vision_config": {"depth": 32}, "audio_config": {}}}`: true,
		`{"thinker_config": {"vision_config": null, "audio_config": {}}}`:          false,
		`{"text_config": {"vision_config": {}}}`:                                   true,
		// Two configs deep is one too deep, and an object of another name is
		// not walked.
		`{"thinker_config": {"text_config": {"vision_config": {}}}}`: false,
		`{"parts": {"vision_config": {}}}`:                           false,
		// Keys of the top level that name a vision tower.
		`{"mm_vision_tower": "tern/vit-large"}`:    true,
		`{"mm_vision_tower": "` + long + `"}`:      true,
		`{"vision_tower": ["tern/vit-large"]}`:     true,
		`{"visual": {"image_size": 448}}`:          true,
		`{"img_processor": {"name": "tern-vit"}}`:  true,
		`{"vision_feature_layer": -2}`:             true,
		`{"vision_feature_layer": 0}`:              true,
		`{"use_vision": true}`:                     true,
		`{"use_vision": false}`:                    false,
		`{"mm_vision_tower": null}`:                false,
		`{"img_processor": null}`:                  false,
		`{"llm_config": {"mm_vision_tower": "a"}}`: true,
		`{"llm_config": {"use_vision": false}}`:    false,
		// The word must be a whole word of the key.
		`{"revision": "main", "supervision": 1, "visualize": true, "television_config": {}, "image_token_id": 7}`: false,
		// The last value of a key counts.
		`{"vision_config": {}, "vision_config": null}`:                             false,
		`{"vision_config": null, "vision_config": {}}`:                             true,
		`{"use_vision": true, "use_vision": false}`:                                false,
		`{"mm_vision_tower": "a", "mm_vision_tower": 0, "mm_vision_tower": false}`: false,
		`{"thinker_config": {"vision_config": {}}, "thinker_config": {}}`:          false,
		`{"thinker_config": {"vision_config": {}}, "thinker_config": null}`:        false,
		`{"thinker_config": {}, "thinker_config": {"vision_config": {}}}`:          true,
	}
	for text, want := range tests {
		if got := readConfig(t, text).hasVision; got != want {
			t.Errorf("config %s: hasVision = %v, want %v", text, got, want)
		}
	}
}

// A sign of a vision part is kept with the values. When the values are full,
// the reader cannot follow a sign any more, and it reports the vision part.
func TestConfigVisionWhenTheValuesAreFull(t *testing.T) {
	var text strings.Builder
	text.WriteString(`{`)
	for n := range maxValues {
		fmt.Fprintf(&text, `"key_%d": %d, `, n, n)
	}
	full := text.String()
	tests := map[string]bool{
		full + `"model_type": "tern"}`:                           false,
		full + `"vision_config": {"image_size": 448}}`:           true,
		full + `"mm_vision_tower": "tern/vit-large"}`:            true,
		full + `"use_vision": false, "vision_config": null}`:     false,
		full + `"key_0": [], "vision_config": {}}`:               true,
		full + `"key_0": [], "vision_config": {}, "key_0": 1.5}`: true,
	}
	for text, want := range tests {
		c := readConfig(t, text)
		if c.hasVision != want {
			t.Errorf("config ...%s: hasVision = %v, want %v", text[len(full):], c.hasVision, want)
		}
		if len(c.values) > maxValues || c.modelType != strings.Repeat("tern", len(c.modelType)/4) {
			t.Errorf("config ...%s: %d values, modelType = %q", text[len(full):], len(c.values), c.modelType)
		}
	}
}

func TestConfigLists(t *testing.T) {
	var many []string
	for n := range maxListLen + 5 {
		many = append(many, fmt.Sprintf("Arch%d", n))
	}
	c := readConfig(t, `{"architectures": `+mustJSON(many)+`}`)
	if !slices.Equal(c.architectures, many[:maxListLen]) {
		t.Errorf("architectures = %v, want the first %d", c.architectures, maxListLen)
	}
	if list, ok := c.values.List("architectures"); !ok || len(list) != len(many) || c.cut != 0 {
		t.Errorf("the values hold %d of the %d architectures, %d values cut", len(list), len(many), c.cut)
	}
	c = readConfig(t, `{"architectures": ["TernModel", 7, null, ["x"], "TernForCausalLM"]}`)
	if !slices.Equal(c.architectures, []string{"TernModel", "TernForCausalLM"}) {
		t.Errorf("architectures = %v, want the two strings", c.architectures)
	}
	if len(c.values) != 0 || c.cut != 0 {
		t.Errorf("values = %v, %d cut: a list with a null and a list is no value", c.values, c.cut)
	}
	// The architectures are read also from a list that the values do not
	// hold: one that is too long, and one with a string that is too long.
	long := strings.Repeat("a", maxTextBytes+1)
	for text, want := range map[string][]string{
		`{"architectures": ["A", "` + long + `", "B"]}`:                                               {"A", "B"},
		`{"architectures": ["` + long + `", "A", 7, "B"]}`:                                            {"A", "B"},
		`{"architectures": [` + strings.Repeat(`7, `, maxValueListLen) + `"A", {}, "B"]}`:             {"A", "B"},
		`{"architectures": ["A"], "architectures": ["B", "C"]}`:                                       {"B", "C"},
		`{"architectures": ["A"], "architectures": 7}`:                                                nil,
		`{"architectures": [` + strings.Repeat(`"X", `, maxListLen) + `"` + long + `", "Y"]}`:         slices.Repeat([]string{"X"}, maxListLen),
		`{"text_config": {"architectures": ["Inner"]}, "architectures": ["A"], "x_config": {"a": 1}}`: {"A"},
	} {
		c := readConfig(t, text)
		if !slices.Equal(c.architectures, want) {
			t.Errorf("config ...%s: architectures = %v, want %v", text[max(0, len(text)-40):], c.architectures, want)
		}
	}

	autoMap := map[string]any{}
	for n := range maxAutoMapEntries + 5 {
		autoMap[fmt.Sprintf("Auto%03d", n)] = "tern.Class"
	}
	c = readConfig(t, `{"auto_map": `+mustJSON(autoMap)+`}`)
	if len(c.autoMap.entries) != maxAutoMapEntries || c.autoMap.members != maxAutoMapEntries+5 {
		t.Errorf("autoMap has %d entries of %d members, want %d of %d", len(c.autoMap.entries), c.autoMap.members, maxAutoMapEntries, maxAutoMapEntries+5)
	}

	// A tokenizer names a class for its slow and for its fast form.
	c = readConfig(t, `{"auto_map": {"AutoTokenizer": ["tokenization_tern.TernTokenizer", null], "AutoProcessor": ["a.Slow", "a.Fast"], "AutoConfig": [null, null]}}`)
	want := map[string]string{"AutoTokenizer": "tokenization_tern.TernTokenizer", "AutoProcessor": "a.Slow, a.Fast", "AutoConfig": Unreadable}
	if !maps.Equal(c.autoMap.entries, want) {
		t.Errorf("autoMap = %v, want %v", c.autoMap.entries, want)
	}
}

func TestConfigErrors(t *testing.T) {
	texts := []string{
		``, ` `, `[]`, `null`, `"config"`, `7`, `{`, `{"model_type": "tern"`, `{"model_type": "tern",}`, `{"model_type": tern}`,
		`{"model_type": "tern"} {}`, `{"architectures": ["TernForCausalLM"}`, `{"auto_map": {"AutoConfig": }}`,
		`{"text_config": {"max_position_embeddings": 4096,}}`, `{"quantization_config": {"quant_method"}}`,
		`{"max_position_embeddings": 4096.}`, `{"vision_config": nul}`, "\ufeff{}",
		`{"model_type": xyz}`, `{"a.b": }`, `{"a.b": [1,}`, `{"text_config": {"a.b": tru}}`, `{"architectures": [}`, `{"auto_map": {"A": [}}`,
		`{"note": ` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `}`,
	}
	for _, text := range texts {
		var c config
		if err := c.read(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("config %q: error = %v, want ErrCorrupt", text, err)
		}
		var tok tokenizerConfig
		if err := tok.read(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("tokenizer config %q: error = %v, want ErrCorrupt", text, err)
		}
		var s Sampling
		if err := s.read(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("generation config %q: error = %v, want ErrCorrupt", text, err)
		}
		var pre processorConfig
		if err := pre.read(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("processor config %q: error = %v, want ErrCorrupt", text, err)
		}
		var quantize quantizeConfig
		if err := quantize.read(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("quantize config %q: error = %v, want ErrCorrupt", text, err)
		}
		if _, err := readIndex(newLexer(strings.NewReader(text))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("index %q: error = %v, want ErrCorrupt", text, err)
		}
	}
}

func TestTokenizerConfig(t *testing.T) {
	tests := []struct {
		name         string
		text         string
		wantLength   int64
		wantTemplate bool
	}{
		{"a length and a template", `{"model_max_length": 131072, "chat_template": "{{ messages }}"}`, 131072, true},
		{"the placeholder as a whole number", `{"model_max_length": 1000000000000000019884624838656}`, 0, false},
		{"the placeholder as a float", `{"model_max_length": 1e+30}`, 0, false},
		{"a length as a float", `{"model_max_length": 8192.0}`, 8192, false},
		{"a length as a string", `{"model_max_length": "8192"}`, 0, false},
		{"an empty template", `{"chat_template": ""}`, 0, false},
		{"a template of one character", `{"chat_template": "x"}`, 0, true},
		{"a template that is one escape", `{"chat_template": "\n"}`, 0, true},
		{"a template of null", `{"chat_template": null}`, 0, false},
		{"named templates", `{"chat_template": [{"name": "default", "template": "{{ messages }}"}]}`, 0, true},
		{"a template that is a number", `{"chat_template": 7}`, 0, false},
		{"a template in another object", `{"extra": {"chat_template": "{{ messages }}"}}`, 0, false},
		{"none", `{"tokenizer_class": "PreTrainedTokenizerFast"}`, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tok tokenizerConfig
			if err := tok.read(newLexer(strings.NewReader(tt.text))); err != nil {
				t.Fatalf("read: %v", err)
			}
			if tok.maxLength != tt.wantLength || tok.hasTemplate != tt.wantTemplate {
				t.Errorf("maxLength, hasTemplate = %d, %v, want %d, %v", tok.maxLength, tok.hasTemplate, tt.wantLength, tt.wantTemplate)
			}
		})
	}

	var tok tokenizerConfig
	text := `{"auto_map": {"AutoTokenizer": ["tokenization_tern.TernTokenizer", null]}}`
	if err := tok.read(newLexer(strings.NewReader(text))); err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := map[string]string{"AutoTokenizer": "tokenization_tern.TernTokenizer"}; !maps.Equal(tok.autoMap.entries, want) {
		t.Errorf("autoMap = %v, want %v", tok.autoMap.entries, want)
	}
}

// A tokenizer config can hold a table of many added tokens. The walk passes
// it without storing it.
func TestTokenizerConfigDoesNotGrowWithTheFile(t *testing.T) {
	var text strings.Builder
	text.WriteString(`{"added_tokens_decoder": {`)
	for n := range 50_000 {
		if n > 0 {
			text.WriteString(",")
		}
		fmt.Fprintf(&text, `"%d": {"content": "<|reserved_%d|>", "lstrip": false, "normalized": false, "special": true}`, n, n)
	}
	text.WriteString(`}, "chat_template": "`)
	text.WriteString(strings.Repeat("{{ messages }} ", 20_000))
	text.WriteString(`", "model_max_length": 65536}`)
	file := text.String()

	var tok tokenizerConfig
	var err error
	got := allocated(func() { err = tok.read(newLexer(strings.NewReader(file))) })
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if tok.maxLength != 65536 || !tok.hasTemplate {
		t.Errorf("maxLength, hasTemplate = %d, %v, want 65536, true", tok.maxLength, tok.hasTemplate)
	}
	if limit := uint64(256 << 10); got > limit {
		t.Errorf("the read of %d bytes allocated %d, want at most %d", len(file), got, limit)
	}
}

func TestGenerationConfig(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	k := func(v int64) *int64 { return &v }
	tests := []struct {
		name string
		text string
		want Sampling
	}{
		{"every default", ternGenerationConfig, Sampling{f(0.7), f(0.9), k(40), f(0.05), f(1.1)}},
		{"some defaults", `{"temperature": 1, "top_k": 0}`, Sampling{Temperature: f(1), TopK: k(0)}},
		{"a whole float for top_k", `{"top_k": 50.0}`, Sampling{TopK: k(50)}},
		{"a fraction for top_k", `{"top_k": 0.5}`, Sampling{}},
		{"a huge top_k", `{"top_k": 1e300}`, Sampling{}},
		{"null and strings", `{"temperature": null, "top_p": "0.9", "top_k": "40", "min_p": [0.1], "repetition_penalty": {}}`, Sampling{}},
		{"out of the range of a float", `{"temperature": 1e999, "top_p": -1e999}`, Sampling{}},
		{"the key twice", `{"temperature": 0.2, "temperature": 0.6}`, Sampling{Temperature: f(0.6)}},
		{"keys in another object", `{"extra": {"temperature": 0.2}}`, Sampling{}},
		{"none", `{"bos_token_id": 1, "eos_token_id": [2, 3]}`, Sampling{}},
	}
	same := func(a, b *float64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s Sampling
			if err := s.read(newLexer(strings.NewReader(tt.text))); err != nil {
				t.Fatalf("read: %v", err)
			}
			if !same(s.Temperature, tt.want.Temperature) || !same(s.TopP, tt.want.TopP) || !same(s.MinP, tt.want.MinP) ||
				!same(s.RepetitionPenalty, tt.want.RepetitionPenalty) ||
				(s.TopK == nil) != (tt.want.TopK == nil) || (s.TopK != nil && *s.TopK != *tt.want.TopK) {
				t.Errorf("Sampling = %s, want %s", mustJSON(s), mustJSON(tt.want))
			}
		})
	}
}

// A JSON file that is cut at any byte must be reported as corrupt, by every
// reader and from inside every kind of value.
func TestEveryCutOfAJSONFileIsCorrupt(t *testing.T) {
	model := `{"architectures": ["HeronModel", "HeronForCausalLM"], "auto_map": {"AutoConfig": "a.B", "AutoTokenizer": ["a.Slow", null]},
		"dtype": "float16", "model_type": "heron", "note": {"deep": [1, -2.5e3, true, false, null, "t\u00e9xt \"quoted\""]},
		"quantization_config": {"bits": 4, "format": "pack-quantized", "quant_method": "compressed-tensors"},
		"text_config": {"hidden": 8, "max_position_embeddings": 131072}, "max_seq_len": 4096, "vision_config": {"image_size": 448}}`
	tokenizer := `{"added_tokens_decoder": {"0": {"content": "<s>", "special": true}}, "auto_map": {"AutoTokenizer": ["a.Slow", "a.Fast"]},
		"chat_template": [{"name": "default", "template": "{{ messages }}"}], "model_max_length": 1e+30}`
	index := `{"metadata": {"total_size": 3268}, "weight_map": {"a": "model-00001-of-00002.safetensors", "b": "model-00002-of-00002.safetensors"}}`
	nested := `{"thinker_config": {"text_config": {"hidden_size": 2048, "deep_config": {"a": [1, {"b": null}]}}, "vision_config": {"depth": 32}},
		"a.b": {"c": [true, "d"]}, "mm_vision_tower": "tern/vit", "compression_config": {"format": "int-quantized", "quant_method": 4},
		"auto_map": {"AutoModel": ["a.A", null, "a.B"], "` + strings.Repeat("k", maxTextBytes+1) + `": {"x": 1}}, "vocab_size": 64, "tie": false}`
	processor := `{"auto_map": {"AutoProcessor": "processing_heron.HeronProcessor"}, "do_resize": true, "feature_extractor_type": null,
		"image_mean": [0.5, 0.5, 0.5], "image_processor_type": "HeronImageProcessor", "image_std": [0.5], "sampling_rate": 16000, "size": {"height": 448}}`
	quantize := `{"bits": 4, "group_size": 128, "quant_method": "gptq", "meta": {"quantizer": ["tern:1.0"]}}`
	readers := []struct {
		name string
		text string
		read func(*lexer) error
	}{
		{"config", model, func(l *lexer) error { return new(config).read(l) }},
		{"tokenizer config", tokenizer, func(l *lexer) error { return new(tokenizerConfig).read(l) }},
		{"tokenizer config with a string template", ternTokenizerConfig, func(l *lexer) error { return new(tokenizerConfig).read(l) }},
		{"generation config", ternGenerationConfig, func(l *lexer) error { return new(Sampling).read(l) }},
		{"index", index, func(l *lexer) error { _, err := readIndex(l); return err }},
		{"config with configs inside", nested, func(l *lexer) error { return new(config).read(l) }},
		{"tokenizer config with a list for auto_map", `{"auto_map": ["a.Slow", null, "a.Fast"], "model_max_length": 4096}`, func(l *lexer) error { return new(tokenizerConfig).read(l) }},
		{"processor config", processor, func(l *lexer) error { return new(processorConfig).read(l) }},
		{"quantize config", quantize, func(l *lexer) error { return new(quantizeConfig).read(l) }},
	}
	for _, r := range readers {
		if err := r.read(newLexer(strings.NewReader(r.text))); err != nil {
			t.Errorf("%s: the whole text: %v", r.name, err)
			continue
		}
		for n := range len(r.text) {
			if err := r.read(newLexer(strings.NewReader(r.text[:n]))); !errors.Is(err, ErrCorrupt) {
				t.Errorf("%s cut at %d (%q): error = %v, want ErrCorrupt", r.name, n, r.text[max(0, n-12):n], err)
				break
			}
		}
	}
}
