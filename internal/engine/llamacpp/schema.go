package llamacpp

import "github.com/bambash/spork/internal/engine"

// Schema returns the settings that a recipe may set on a build. A setting is
// there only when the build prints its option. It holds no managed key and no
// refused key.
func (a *Adapter) Schema(caps engine.Capabilities) engine.Schema {
	var out engine.Schema
	for _, st := range settings() {
		if !caps.HasOption(st.Key) {
			continue
		}
		// A switch that is on by default needs the option that turns it off.
		if st.Off != "" && !caps.HasOption(st.Off) {
			continue
		}
		out.Settings = append(out.Settings, st)
	}
	// Without the option the server sizes the context from the model. The
	// memory that it holds at the start for that is not recorded, so
	// ContextGrows stays false.
	if _, ok := out.Lookup("ctx-size"); ok {
		out.ContextKey = "ctx-size"
	}
	return out
}

// reserveFloor is the smallest expert cache that a plan accepts, in MiB. A
// smaller cache holds too few experts to help.
const reserveFloor = 1024

func settings() []engine.Setting {
	mib := func(key string, group engine.Group, help string, min float64) engine.Setting {
		return engine.Setting{Key: key, Type: engine.TypeInt, Group: group, Unit: "MiB", Help: help, Min: engine.Known(min)}
	}
	cacheTypes := []string{"f32", "f16", "bf16", "q8_0", "q5_1", "q5_0", "q4_1", "q4_0", "iq4_nl"}
	autoOnOff := []string{"auto", "on", "off"}
	return []engine.Setting{
		{
			Key: "ctx-size", Type: engine.TypeInt, Group: engine.GroupSimple, Unit: "tokens",
			Help:    "The largest prompt and reply together. 0 uses the context length of the model.",
			Default: engine.Int(0), Min: engine.Known(0.0),
		},
		{
			Key: "parallel", Type: engine.TypeInt, Group: engine.GroupSimple,
			Help:    "How many requests the server works on at once. They share the context. -1 lets the server choose.",
			Default: engine.Int(-1), Min: engine.Known(-1.0),
		},
		{
			Key: "n-gpu-layers", Type: engine.TypeInt, Group: engine.GroupSimple,
			Help: "How many layers go to the GPU. Leave it out to let the server fit the model. Use 999 for all layers.",
			Min:  engine.Known(0.0),
		},
		{
			Key: "flash-attn", Type: engine.TypeChoice, Group: engine.GroupSimple, Choices: autoOnOff,
			Help: "Whether to use flash attention: auto, on or off.", Default: engine.String("auto"),
		},
		{
			Key: "jinja", Type: engine.TypeBool, Group: engine.GroupSimple, Off: "no-jinja",
			Help:    "Use the chat template stored in the model file.",
			Default: engine.Bool(true),
		},
		{
			Key: "reasoning", Type: engine.TypeChoice, Group: engine.GroupSimple, Choices: autoOnOff,
			Help: "Whether the model thinks before it answers: auto, on or off.", Default: engine.String("auto"),
		},
		{
			Key: "temp", Type: engine.TypeFloat, Group: engine.GroupSimple,
			Help:    "The default temperature, used when a request sets none.",
			Default: engine.Float(0.8), Min: engine.Known(0.0),
		},
		{
			Key: "top-p", Type: engine.TypeFloat, Group: engine.GroupSimple,
			Help:    "The default top-p, used when a request sets none. 1 turns it off.",
			Default: engine.Float(0.95), Min: engine.Known(0.0), Max: engine.Known(1.0),
		},
		{
			Key: "top-k", Type: engine.TypeInt, Group: engine.GroupSimple,
			Help:    "The default top-k, used when a request sets none. 0 turns it off.",
			Default: engine.Int(40), Min: engine.Known(0.0),
		},
		{
			Key: "min-p", Type: engine.TypeFloat, Group: engine.GroupSimple,
			Help:    "The default min-p, used when a request sets none. 0 turns it off.",
			Default: engine.Float(0.05), Min: engine.Known(0.0), Max: engine.Known(1.0),
		},
		{
			Key: "cpu-moe", Type: engine.TypeBool, Group: engine.GroupSimple,
			Help: "Keep all expert weights of a mixture-of-experts model in system memory.",
		},
		{
			Key: "n-cpu-moe", Type: engine.TypeInt, Group: engine.GroupAdvanced,
			Help: "Keep the expert weights of the first N layers in system memory.", Min: engine.Known(0.0),
		},
		mib("moe-cache-mib", engine.GroupAdvanced,
			"The size of the GPU cache for experts that stay in system memory. A recipe sets this or the reserve, not both.", 0),
		mib(SettingExpertCacheReserve, engine.GroupSimple,
			"The expert cache gets the GPU memory share minus this much. It follows a change of the share. A recipe sets this or a fixed size, not both.", 0),
		{
			Key: "load-mode", Type: engine.TypeChoice, Group: engine.GroupAdvanced,
			Choices: []string{"auto", "none", "mmap", "mlock", "mmap+mlock", "dio"}, Default: engine.String("auto"),
			Help: "How the model file is read: auto, none, mmap, mlock, mmap+mlock or dio. Use mmap for a model larger than memory.",
		},
		{
			Key: "lazy-mode", Type: engine.TypeChoice, Group: engine.GroupAdvanced, Choices: autoOnOff,
			Default: engine.String("auto"),
			Help:    "Read some large tensors from disk when they are needed, and keep them out of memory: auto, on or off.",
		},
		mib("cache-ram", engine.GroupAdvanced,
			"System memory for earlier prompts. -1 sets no limit and 0 turns the cache off.", -1),
		{
			Key: "batch-size", Type: engine.TypeInt, Group: engine.GroupAdvanced,
			Help: "The largest batch of prompt tokens in one step.", Default: engine.Int(2048), Min: engine.Known(1.0),
		},
		{
			Key: "ubatch-size", Type: engine.TypeInt, Group: engine.GroupAdvanced,
			Help: "The largest batch that one step of the GPU takes.", Min: engine.Known(1.0),
		},
		{
			Key: "threads", Type: engine.TypeInt, Group: engine.GroupAdvanced,
			Help: "CPU threads for generation. -1 lets the server choose.", Default: engine.Int(-1), Min: engine.Known(-1.0),
		},
		{
			Key: "cache-type-k", Type: engine.TypeChoice, Group: engine.GroupAdvanced, Choices: cacheTypes,
			Help: "The data type of the K part of the context cache.", Default: engine.String("f16"),
		},
		{
			Key: "cache-type-v", Type: engine.TypeChoice, Group: engine.GroupAdvanced, Choices: cacheTypes,
			Help: "The data type of the V part of the context cache.", Default: engine.String("f16"),
		},
		{
			Key: "kv-offload", Type: engine.TypeBool, Group: engine.GroupAdvanced, Off: "no-kv-offload",
			Help: "Keep the context cache on the GPU.", Default: engine.Bool(true),
		},
		{
			Key: "cache-prompt", Type: engine.TypeBool, Group: engine.GroupAdvanced, Off: "no-cache-prompt",
			Help: "Reuse the cache of an earlier prompt that starts the same way.", Default: engine.Bool(true),
		},
		{
			Key: "cache-reuse", Type: engine.TypeInt, Group: engine.GroupAdvanced, Unit: "tokens",
			Help:    "The smallest chunk that the server tries to reuse from the cache by shifting it. 0 turns it off.",
			Default: engine.Int(0), Min: engine.Known(0.0),
		},
		{
			Key: "repeat-penalty", Type: engine.TypeFloat, Group: engine.GroupAdvanced,
			Help:    "The default penalty for repeated tokens, used when a request sets none. 1 turns it off.",
			Default: engine.Float(1.0), Min: engine.Known(0.0),
		},
		{
			Key: "reasoning-budget", Type: engine.TypeInt, Group: engine.GroupAdvanced, Unit: "tokens",
			Help:    "How many tokens the model may think. -1 sets no limit and 0 ends the thinking at once.",
			Default: engine.Int(-1), Min: engine.Known(-1.0),
		},
	}
}

// AllSettings returns every setting that the engine can print, whatever the
// build prints. Schema keeps only the settings of the build's options. A test
// uses AllSettings to check that every key has a fit classification.
func AllSettings() []engine.Setting { return settings() }
