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
			Key: "engram-config", Type: engine.TypeString, Group: advanced,
			Help: "Where the n-gram embedding table of a model lives, as a JSON object such as {\"cpu_offload\": false}. The table must stay on the GPU for some models.",
		},
	}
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
