package vllm

import (
	"github.com/bambash/spork/internal/engine"
)

// Setting keys that other files of the package use.
const (
	optKVCacheMemoryBytes = "kv-cache-memory-bytes"
	optServedModelName    = "served-model-name"
	optAPIServerCount     = "api-server-count"
	optShutdownTimeout    = "shutdown-timeout"
	optAttentionBackend   = "attention-backend"
)

// toolParsers are the names that the build of the reference text accepts for
// "tool-call-parser". The engine loads a parser by its registered name only,
// so the list holds no way to load code. A build with fewer parsers refuses
// a name that it lacks, and Spork reads that as a refused setting.
func toolParsers() []string {
	return []string{
		"apertus", "cohere_command3", "cohere_command4", "deepseek_v3", "deepseek_v31", "deepseek_v32",
		"deepseek_v4", "deepseek_v41", "dots", "ernie45", "functiongemma", "gemma4", "gigachat3", "glm45",
		"glm47", "granite", "granite-20b-fc", "granite4", "hermes", "hf", "hunyuan_a13b", "hy_v3",
		"hy_v4", "inkling", "internlm", "jamba", "k2_horizon", "kimi_k2", "kimi_k3", "lfm2", "ling3",
		"llama3_json", "llama4_json", "llama4_pythonic", "longcat", "mimo", "minicpm5", "minimax_m2",
		"minimax_m3", "mistral", "muse_glimmer", "olmo3", "openai", "phi4_mini_json", "plamo3",
		"poolside_v1", "pythonic", "qwen3_coder", "qwen3_json", "qwen3_xml", "seed_oss", "step3",
		"step3p5", "xlam",
	}
}

// reasoningParsers are the names of the reasoning parsers that the package
// registers. The engine loads a parser by its registered name only.
func reasoningParsers() []string {
	return []string{
		"deepseek_r1", "deepseek_v3", "deepseek_v4", "deepseek_v41", "poolside_v1", "cohere_command3",
		"cohere_command4", "ernie45", "gemma4", "glm45", "glm47", "ling3", "openai_gptoss", "granite",
		"granite_thinking_parser", "hf", "holo2", "hunyuan_a13b", "hy_v3", "hy_v4", "kimi_k2", "kimi_k3",
		"k2_horizon", "mimo", "minicpmv", "minimax_m2", "minimax_m2_append_think", "minimax_m3", "mistral",
		"nemotron_v3", "olmo3", "plamo3", "muse_glimmer", "qwen3", "seed_oss", "step3", "step3p5", "inkling",
	}
}

// settings returns every setting of the adapter, whatever a build prints. A
// switch names the option that turns it off in Off, and Schema keeps that
// name only for a build that prints it.
func settings() []engine.Setting {
	const (
		simple   = engine.GroupSimple
		advanced = engine.GroupAdvanced
	)
	return []engine.Setting{
		{
			Key: "max-model-len", Type: engine.TypeInt, Group: simple, Unit: "tokens",
			Help: "The largest prompt plus reply, in tokens. Without it the engine uses the context length of the model.",
			Min:  engine.Known(1.0), Max: engine.Known(67108864.0),
		},
		{
			Key: "max-num-seqs", Type: engine.TypeInt, Group: simple, Unit: "requests",
			Help: "How many requests the engine batches at once.",
			Min:  engine.Known(1.0), Max: engine.Known(65536.0),
		},
		{
			Key: "max-num-batched-tokens", Type: engine.TypeInt, Group: advanced, Unit: "tokens",
			Help: "How many prompt tokens the engine handles in one step. A lower number keeps other requests responsive during a long prompt.",
			Min:  engine.Known(1.0), Max: engine.Known(16777216.0),
		},
		{
			Key: optKVCacheMemoryBytes, Type: engine.TypeInt, Group: simple, Unit: "bytes",
			Help: "A fixed size of the KV cache. Without it the engine takes the whole GPU, and no other model can run beside it. With it, small models can share the GPU.",
			Min:  engine.Known(1.0), Max: engine.Known(1125899906842624.0),
		},
		{
			Key: "gpu-memory-utilization", Type: engine.TypeFloat, Group: advanced,
			Help:    "The share of GPU memory that the engine may take, from 0.05 to 1. The engine ignores it when the recipe fixes the size of the KV cache.",
			Default: engine.Float(0.92), Min: engine.Known(0.05), Max: engine.Known(1.0),
		},
		{
			Key: "kv-cache-dtype", Type: engine.TypeChoice, Group: simple, Choices: []string{"auto", "fp8", "bfloat16"},
			Help:    "The number format of the KV cache. fp8 fits twice the context in the same memory.",
			Default: engine.String("auto"),
		},
		{
			Key: "dtype", Type: engine.TypeChoice, Group: advanced, Choices: []string{"auto", "bfloat16", "float16"},
			Help:    "The number format that the weights are loaded in.",
			Default: engine.String("auto"),
		},
		{
			Key: "quantization", Type: engine.TypeChoice, Group: advanced, Choices: []string{"fp8"},
			Help: "Quantize the weights while loading. fp8 halves the weight memory of a bf16 checkpoint. A checkpoint that is quantized already needs no setting.",
		},
		{
			Key: "enable-prefix-caching", Type: engine.TypeBool, Group: simple, Off: "no-enable-prefix-caching",
			Help:    "Reuse the KV cache when a prompt starts as an earlier one did.",
			Default: engine.Bool(true),
		},
		{
			Key: "async-scheduling", Type: engine.TypeBool, Group: advanced, Off: "no-async-scheduling",
			Help:    "Schedule the next step while the engine decodes the current one.",
			Default: engine.Bool(true),
		},
		{
			Key: "enforce-eager", Type: engine.TypeBool, Group: advanced, Off: "no-enforce-eager",
			Help: "Run the model without CUDA graphs. It starts faster and uses less memory, and it decodes slower.",
		},
		{
			Key: "language-model-only", Type: engine.TypeBool, Group: simple, Off: "no-language-model-only",
			Help: "Skip the vision and audio parts of a multimodal model. It saves memory and start time.",
		},
		{
			Key: "enable-auto-tool-choice", Type: engine.TypeBool, Group: simple, Off: "no-enable-auto-tool-choice",
			Help: "Accept tool_choice \"auto\". It needs a tool call parser.",
		},
		{
			Key: "tool-call-parser", Type: engine.TypeChoice, Group: simple, Choices: toolParsers(),
			Help: "Turns the tool markup of the model into tool calls. It must match the chat template of the model.",
		},
		{
			Key: "reasoning-parser", Type: engine.TypeChoice, Group: simple, Choices: reasoningParsers(),
			Help: "Moves the thinking of the model into its own field and out of the answer.",
		},
		{
			Key: "enable-prompt-tokens-details", Type: engine.TypeBool, Group: advanced, Off: "no-enable-prompt-tokens-details",
			Help: "Report the prompt tokens that came from the prefix cache in the usage of a reply.",
		},
		{
			Key: optAttentionBackend, Type: engine.TypeChoice, Group: advanced, Choices: []string{"TRITON_ATTN", "FLASHINFER"},
			Help:    "The attention kernel. TRITON_ATTN is the one that works for most models on this port, and Spork sets it when the recipe names none.",
			Default: engine.String("TRITON_ATTN"),
		},
		{
			Key: "gdn-prefill-backend", Type: engine.TypeChoice, Group: advanced, Choices: []string{"triton", "flashinfer"},
			Help: "The prefill kernel of linear attention layers. flashinfer covers only models with 16 key heads and 48 value heads.",
		},
		{
			Key: "mamba-cache-mode", Type: engine.TypeChoice, Group: advanced, Choices: []string{"align", "none"},
			Help: "How the engine caches the state of linear attention layers. align lets prefix caching work for them.",
		},
		{
			Key: "engram-config", Type: engine.TypeJSON, Group: advanced,
			Help: "Where the n-gram embedding table of a model lives, as a JSON object such as {\"cpu_offload\": false}. The table must stay on the GPU for some models.",
			JSON: &engine.JSONSpec{MaxBytes: 256, MaxDepth: 1, MaxKeys: 4, Fields: boolFields(
				"cpu_offload", "embedding_across_dp", "dp_shared_memory", "use_thp")},
		},
		{
			Key: "speculative-config", Type: engine.TypeJSON, Group: advanced,
			Help: "The speculative decoding of the model: the method, the number of draft tokens, and the draft model when the method needs one. It speeds up decoding when the drafts are often right, and it costs memory for the draft model.",
			JSON: &engine.JSONSpec{MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8, Fields: []engine.JSONField{
				{Key: "method", Type: engine.JSONChoice, Choices: []string{"mtp", "ngram", "eagle", "eagle3", "draft_model"}},
				{Key: "num_speculative_tokens", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(16.0)},
				{Key: "model", Type: engine.JSONPath},
				{Key: "draft_tensor_parallel_size", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(1.0)},
				{Key: "prompt_lookup_max", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(64.0)},
				{Key: "prompt_lookup_min", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(64.0)},
				{Key: "max_model_len", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(67108864.0)},
			}},
		},
		{
			Key: "hf-overrides", Type: engine.TypeJSON, Group: advanced,
			Help: "Values of the model config that change before the model loads, as a JSON object. These keys are refused: trust_remote_code, auto_map, _name_or_path, name_or_path, tokenizer_class and processor_class, and every key that starts with two underscores. A text value that holds a path, an address or a module name is refused. A text value is up to 64 characters of letters, digits, dots, dashes and underscores.",
			JSON: &engine.JSONSpec{MaxBytes: 4096, MaxDepth: 3, MaxKeys: 64, Open: &engine.OpenKeys{
				KeyPattern: overrideKeyPattern, Denied: hfOverridesDenied(),
				ValuePattern: overrideValuePattern, ValueNoDoubleDot: true}},
		},
		{
			Key: "hf-config-path", Type: engine.TypePath, Group: advanced,
			Help: "The folder of a model in your library whose config.json the engine reads. Leave it out to read the config of the checkpoint.",
		},
		{
			Key: "kernel-config", Type: engine.TypeJSON, Group: advanced,
			Help: "The kernel backends of the layers and the warm-up of the kernels, as a JSON object. The backend names are lowercase words of up to 32 characters.",
			JSON: &engine.JSONSpec{MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8, Fields: []engine.JSONField{
				{Key: "moe_backend", Type: engine.JSONString, MaxLen: 32, Pattern: backendNamePattern},
				{Key: "linear_backend", Type: engine.JSONString, MaxLen: 32, Pattern: backendNamePattern},
				{Key: "sparse_indexer_topk_backend", Type: engine.JSONString, MaxLen: 32, Pattern: backendNamePattern},
				{Key: "enable_flashinfer_autotune", Type: engine.JSONBool},
				{Key: "enable_cutedsl_warmup", Type: engine.JSONBool},
				{Key: "enable_jit_warmup", Type: engine.JSONBool},
			}},
		},
		{
			Key: "load-format", Type: engine.TypeChoice, Group: advanced, Choices: []string{"auto", "safetensors", "instanttensor"},
			Help: "How the engine reads the weights. auto is the choice of the engine and works for most checkpoints.",
		},
		{
			Key: "block-size", Type: engine.TypeInt, Group: advanced, Unit: "tokens",
			Help: "The number of tokens in one block of the KV cache. The engine takes only the sizes that its kernels support, and it refuses the others when the model starts.",
			Min:  engine.Known(1.0), Max: engine.Known(4096.0),
		},
		{
			Key: "default-chat-template-kwargs", Type: engine.TypeJSON, Group: advanced,
			Help: "Extra values for the chat template of the model, as a flat JSON object of true or false, numbers and text. The template decides what they do.",
			JSON: &engine.JSONSpec{MaxBytes: 2048, MaxDepth: 1, MaxKeys: 32, Open: &engine.OpenKeys{
				KeyPattern: configKeyPattern, Scalars: true}},
		},
		{
			Key: "compilation-config", Type: engine.TypeJSON, Group: advanced,
			Help: "How the engine compiles the model and records the graphs of its batch sizes, as a JSON object. Each recorded size costs start time and memory.",
			JSON: &engine.JSONSpec{MaxBytes: 2048, MaxDepth: 1, MaxKeys: 8, Fields: []engine.JSONField{
				{Key: "mode", Type: engine.JSONInt, Min: engine.Known(0.0), Max: engine.Known(3.0)},
				{Key: "cudagraph_mode", Type: engine.JSONChoice, Choices: []string{"NONE", "PIECEWISE", "FULL", "FULL_DECODE_ONLY", "FULL_AND_PIECEWISE"}},
				{Key: "cudagraph_capture_sizes", Type: engine.JSONIntList, Min: engine.Known(1.0), Max: engine.Known(8192.0), MaxLen: 64},
				{Key: "max_cudagraph_capture_size", Type: engine.JSONInt, Min: engine.Known(1.0), Max: engine.Known(8192.0)},
			}},
		},
		{
			Key: "distributed-executor-backend", Type: engine.TypeChoice, Group: advanced, Choices: []string{"uni", "mp"},
			Help: "How the engine runs its worker. uni runs the worker in the server process. mp runs it in a process of its own on this machine.",
		},
		{
			Key: "tensor-parallel-size", Type: engine.TypeInt, Group: advanced,
			Help: "How many GPUs the model is split across. This machine has one GPU, so the value is 1.",
			Min:  engine.Known(1.0), Max: engine.Known(1.0),
		},
	}
}

// configKeyPattern is the form of a key of the model config and of the chat
// template values: a letter or an underscore, then letters, digits and
// underscores, up to 64 characters.
const configKeyPattern = `^[A-Za-z_][A-Za-z0-9_]{0,63}$`

// backendNamePattern is the form of a kernel backend name.
const backendNamePattern = `^[a-z0-9_]{1,32}$`

// overrideKeyPattern is the form of a key of hf-overrides. A key may start with
// one underscore, but not with two, so the names that Python reads as private
// or dunder names are refused at any depth.
const overrideKeyPattern = `^(?:[A-Za-z]|_[A-Za-z0-9])[A-Za-z0-9_]{0,63}$`

// overrideValuePattern is the form of a text value of hf-overrides: up to 64
// letters, digits, dots, dashes and underscores. A slash, a backslash, a
// colon, a tilde or a space cannot be in it, so a path, an address and a
// module name with its class are refused.
const overrideValuePattern = `^[A-Za-z0-9_.-]{1,64}$`

// hfOverridesDenied are the keys of the model config that name code, a
// tokenizer or processor class, or a remote or local name for the config. The
// engine would load code or read a file for them, so no value may hold them
// at any depth.
func hfOverridesDenied() []string {
	return []string{
		"auto_map", "trust_remote_code", "_name_or_path", "name_or_path", "tokenizer_class", "processor_class",
	}
}

// boolFields returns one switch field for each key.
func boolFields(keys ...string) []engine.JSONField {
	out := make([]engine.JSONField, len(keys))
	for i, key := range keys {
		out[i] = engine.JSONField{Key: key, Type: engine.JSONBool}
	}
	return out
}

// schemaKeys returns the keys of settings.
func schemaKeys() []string {
	all := settings()
	keys := make([]string, len(all))
	for i, st := range all {
		keys[i] = st.Key
	}
	return keys
}

// Schema returns the settings that a build with these capabilities accepts.
// A setting whose option the build does not print is not in the schema. A
// switch keeps the name of its "off" option only when the build prints it.
// The schema holds no managed key and no refused key.
func (a *Adapter) Schema(caps engine.Capabilities) engine.Schema {
	var out engine.Schema
	for _, st := range settings() {
		if !caps.HasOption(st.Key) {
			continue
		}
		if st.Off != "" && !caps.HasOption(st.Off) {
			st.Off = ""
		}
		out.Settings = append(out.Settings, st)
	}
	if out.Settings == nil {
		out.Settings = []engine.Setting{}
	}
	// Without the option the engine uses the context length of the model,
	// and it sizes its cache to the GPU (FN-67). ContextGrows stays false.
	if _, ok := out.Lookup("max-model-len"); ok {
		out.ContextKey = "max-model-len"
	}
	return out
}

// AllSettings returns every setting that the engine can print, whatever the
// build prints. Schema keeps only the settings of the build's options. A test
// uses AllSettings to check that every key has a fit classification.
func AllSettings() []engine.Setting { return settings() }
