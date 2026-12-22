package fleet

import (
	"math"
	"reflect"
	"slices"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
)

// The sizes of the settings that count in MiB or GiB.
const (
	fitMiB = int64(1) << 20
	fitGiB = int64(1) << 30
	// fitMinExpertCacheBytes is the least expert cache that the reserve of
	// llama.cpp makes. A smaller result is no cache at all.
	fitMinExpertCacheBytes = 1024 * fitMiB
)

// fitEngineOf returns the fit model's name of an engine. The second value is
// false for an engine that the fit model does not model.
func fitEngineOf(id engine.ID) (fit.Engine, bool) {
	switch id {
	case engine.Basalt:
		return fit.EngineBasalt, true
	case engine.LlamaCpp:
		return fit.EngineLlamaCpp, true
	case engine.VLLM:
		return fit.EngineVLLM, true
	}
	return "", false
}

// settingReader reads the launch options for the fit model. A key that is not
// in the options is unset. A key whose value does not parse is unset too, and
// its key goes into bad, so the caller can say that the value is invalid. The
// fit model must never read such a value as a default, so the caller forces
// the verdict to tight.
type settingReader struct {
	opts engine.Options
	bad  []string
}

func (r *settingReader) fail(key string) {
	if !slices.Contains(r.bad, key) {
		r.bad = append(r.bad, key)
	}
}

func (r *settingReader) int(key string) (int64, bool) {
	v, ok := r.opts[key]
	if !ok {
		return 0, false
	}
	n, ok := v.AsInt()
	if !ok {
		r.fail(key)
	}
	return n, ok
}

func (r *settingReader) float(key string) (float64, bool) {
	v, ok := r.opts[key]
	if !ok {
		return 0, false
	}
	f, ok := v.AsFloat()
	if !ok {
		r.fail(key)
	}
	return f, ok
}

func (r *settingReader) bool(key string) (bool, bool) {
	v, ok := r.opts[key]
	if !ok {
		return false, false
	}
	b, ok := v.AsBool()
	if !ok {
		r.fail(key)
	}
	return b, ok
}

func (r *settingReader) str(key string) (string, bool) {
	v, ok := r.opts[key]
	if !ok {
		return "", false
	}
	s, ok := v.AsString()
	if !ok {
		r.fail(key)
	}
	return s, ok
}

// satMul returns n times unit, and the largest int64 when the product would
// not fit. A negative n stays negative, so the fit model reads it as invalid.
func satMul(n, unit int64) int64 {
	if n <= 0 {
		return n
	}
	if n > math.MaxInt64/unit {
		return math.MaxInt64
	}
	return n * unit
}

// fitSettings returns the launch settings of one load for the fit model, and
// the keys whose values did not parse. The options are the ones that a start
// would send. shareBytes is the GPU share of the machine reading, or 0 when
// it is not known. schema gives the defaults of the unmodeled rules.
//
// A key that is not in the options leaves its field unset, so the fit model
// takes the engine's default. For Basalt, a cache type that is not set stays
// unset: the fit model's assumed type is not a fact of the model.
func fitSettings(id engine.ID, opts engine.Options, shareBytes int64, schema engine.Schema) (fit.Settings, []string) {
	r := &settingReader{opts: opts}
	var s fit.Settings
	switch id {
	case engine.Basalt:
		basaltSettings(r, &s, schema)
	case engine.LlamaCpp:
		llamaSettings(r, &s, shareBytes)
	case engine.VLLM:
		vllmSettings(r, &s)
	}
	s.Unmodeled = unmodeledKeys(id, opts, schema)
	return s, r.bad
}

// basaltSettings maps the launch settings of Basalt. Its kv setting sets both
// cache types, as the engine does. The cache grows with the conversations on a
// build whose schema says so, when kv-pool is unset or on, the engine's default.
// Any other kv-pool value holds a floor from the start, so the fit model counts
// the whole cache.
func basaltSettings(r *settingReader, s *fit.Settings, schema engine.Schema) {
	if n, ok := r.int("max-context"); ok {
		s.ContextTokens = n
	}
	if k, ok := r.str("kv"); ok {
		s.KType, s.VType = k, k
	}
	if n, ok := r.int("max-running"); ok {
		s.MaxRunning = n
	}
	if n, ok := r.int("resident-budget-gib"); ok {
		v := satMul(n, fitGiB)
		s.ResidentBudgetBytes = &v
	}
	if n, ok := r.int("vram-reserve-mib"); ok {
		v := satMul(n, fitMiB)
		s.VRAMReserveBytes = &v
	}
	if n, ok := r.int("ram-reserve-mib"); ok {
		v := satMul(n, fitMiB)
		s.RAMReserveBytes = &v
	}
	if n, ok := r.int("kv-resident"); ok {
		s.KVResidentTokens = n
	}
	if schema.ContextGrows {
		if !hasKey(r.opts, "kv-pool") {
			s.KVGrows = true
		} else if pool, ok := r.str("kv-pool"); ok && pool == "on" {
			s.KVGrows = true
		}
	}
	s.DrafterChanged = drafterChanged(r.opts)
}

// drafterChanged reports whether a setting turns Basalt's drafter off or picks
// another one. A spec of 2 or more keeps the drafter of the pack. A spec that
// does not parse counts as a change, because the drafter is then not known.
// The value is read here and not through the reader, so a spec that does not
// parse adds no invalid key.
func drafterChanged(opts engine.Options) bool {
	if hasKey(opts, "drafter") {
		return true
	}
	if !hasKey(opts, "spec") {
		return false
	}
	n, ok := opts["spec"].AsInt()
	return !ok || n < 2
}

// llamaSettings maps the launch settings of llama.cpp. The expert cache follows
// the rules of the fit model: a cache size applies only with cpu-moe and no
// n-cpu-moe. The reserve sets a cache from the GPU share, and n-cpu-moe above 0
// leaves the share of the experts unknown, so no cache is set then.
func llamaSettings(r *settingReader, s *fit.Settings, shareBytes int64) {
	if n, ok := r.int("ctx-size"); ok && n > 0 {
		s.ContextTokens = n
	}
	if k, ok := r.str("cache-type-k"); ok {
		s.KType = k
	}
	if v, ok := r.str("cache-type-v"); ok {
		s.VType = v
	}
	if n, ok := r.int("n-gpu-layers"); ok {
		layers := int(n)
		s.GPULayers = &layers
	}
	cpuMoE, _ := r.bool("cpu-moe")
	nCPU, _ := r.int("n-cpu-moe")
	s.CPUMoE = cpuMoE || nCPU > 0
	switch {
	case nCPU > 0:
		// The share of the expert weights is not known, so no cache is set.
	case cpuMoE && hasKey(r.opts, "moe-cache-mib"):
		if n, ok := r.int("moe-cache-mib"); ok {
			v := satMul(n, fitMiB)
			s.ExpertCacheBytes = &v
		}
	case hasKey(r.opts, "spork-moe-cache-reserve-mib") && shareBytes > 0:
		if reserve, ok := r.int("spork-moe-cache-reserve-mib"); ok {
			shareMiB := shareBytes / fitMiB
			switch {
			case reserve < 0:
				// The engine refuses a negative reserve, so it is an invalid
				// input, and it leaves no cache.
				r.fail("spork-moe-cache-reserve-mib")
			case reserve >= shareMiB:
				// A reserve of the whole share, or more, leaves no room for a
				// cache. The subtraction below is never taken then.
			default:
				cache := satMul(shareMiB-reserve, fitMiB)
				if cache >= fitMinExpertCacheBytes {
					s.ExpertCacheBytes = &cache
				}
			}
		}
	}
	if mode, ok := r.str("load-mode"); ok {
		switch mode {
		case "mmap":
			t := true
			s.MMap = &t
		case "none", "mlock", "mmap+mlock", "dio":
			f := false
			s.MMap = &f
		case "auto":
			// The engine's default applies.
		default:
			r.fail("load-mode")
		}
	}
	if on, ok := r.bool("kv-offload"); ok {
		s.KVOffload = &on
	}
}

// vllmSettings maps the launch settings of vLLM. The fixed cache size is the
// kv-cache-memory-bytes setting, and the utilization is the share of the GPU.
func vllmSettings(r *settingReader, s *fit.Settings) {
	if n, ok := r.int("max-model-len"); ok {
		s.ContextTokens = n
	}
	if k, ok := r.str("kv-cache-dtype"); ok {
		s.KType, s.VType = k, k
	}
	if u, ok := r.float("gpu-memory-utilization"); ok {
		s.GPUMemoryUtilization = u
	}
	if n, ok := r.int("kv-cache-memory-bytes"); ok {
		s.KVCacheBytes = &n
	}
}

// hasKey reports whether the options hold the key.
func hasKey(opts engine.Options, key string) bool {
	_, ok := opts[key]
	return ok
}

// unmodeledRule says when one launch setting holds memory that the fit model
// does not count. A key with no rule is counted by the fit model.
type unmodeledRule struct {
	engine engine.ID
	key    string
	// counts reports whether the value of a present key is chosen. st is the
	// schema setting, with the default that the engine uses.
	counts func(v engine.Value, opts engine.Options, st engine.Setting) bool
}

// unmodeledRules lists the settings of the field notes that hold memory the
// fit model does not count. A value at the schema default is not chosen. A
// key with no schema default counts when it is present.
var unmodeledRules = []unmodeledRule{
	{engine.Basalt, "checkpoint-pool-mib", aboveDefault},
	{engine.Basalt, "conversation-cache-mib", aboveDefault},
	{engine.Basalt, "conversation-cache-prefault-mib", aboveDefault},
	{engine.Basalt, "conversation-cache-disk-queue-mib", aboveDefault},
	{engine.Basalt, "conversation-cache-disk-mib", aboveDefault},
	{engine.Basalt, "prompt-cache", aboveDefault},
	{engine.Basalt, "ple-io", isValue("ram")},
	{engine.Basalt, "expert-cache", present},
	{engine.Basalt, "drafter", present},
	{engine.Basalt, "spec", present},
	{engine.Basalt, "suffix-draft", notDefault},
	{engine.Basalt, "mtp-window", notDefault},
	{engine.Basalt, "vision", notDefault},
	{engine.Basalt, "media-cache", isOn},
	{engine.Basalt, "no-pool", isOn},
	{engine.Basalt, "pool-workers", present},
	{engine.Basalt, "ple-row-cache", aboveDefault},
	{engine.Basalt, "kv-pool", notDefault},
	{engine.LlamaCpp, "batch-size", aboveDefault},
	{engine.LlamaCpp, "ubatch-size", present},
	{engine.LlamaCpp, "flash-attn", isValue("off")},
	{engine.LlamaCpp, "moe-cache-mib", moeCacheUnused},
	{engine.LlamaCpp, "spork-moe-cache-reserve-mib", moeCacheUnused},
	{engine.VLLM, "speculative-config", present},
	{engine.VLLM, "engram-config", present},
	{engine.VLLM, "hf-overrides", notDefault},
	{engine.VLLM, "hf-config-path", notDefault},
	{engine.VLLM, "max-num-seqs", notDefault},
	{engine.VLLM, "max-num-batched-tokens", notDefault},
	{engine.VLLM, "compilation-config", notDefault},
	{engine.VLLM, "quantization", notDefault},
	{engine.VLLM, "dtype", notDefault},
	{engine.VLLM, "mamba-cache-mode", notDefault},
}

// unmodeledKeys returns the chosen settings of the options that the fit model
// does not count, sorted. The result is never nil.
func unmodeledKeys(id engine.ID, opts engine.Options, schema engine.Schema) []string {
	out := []string{}
	for _, rule := range unmodeledRules {
		if rule.engine != id {
			continue
		}
		v, ok := opts[rule.key]
		if !ok {
			continue
		}
		st, _ := schema.Lookup(rule.key)
		if rule.counts(v, opts, st) {
			out = append(out, rule.key)
		}
	}
	slices.Sort(out)
	return out
}

func present(engine.Value, engine.Options, engine.Setting) bool { return true }

func isOn(v engine.Value, _ engine.Options, _ engine.Setting) bool {
	b, ok := v.AsBool()
	return ok && b
}

func isValue(want string) func(engine.Value, engine.Options, engine.Setting) bool {
	return func(v engine.Value, _ engine.Options, _ engine.Setting) bool {
		s, ok := v.AsString()
		return ok && s == want
	}
}

// aboveDefault counts an integer above the schema default. Without a default
// the threshold is 0.
func aboveDefault(v engine.Value, _ engine.Options, st engine.Setting) bool {
	n, ok := v.AsInt()
	if !ok {
		return false
	}
	d, _ := st.Default.AsInt()
	return n > d
}

// notDefault counts a value that is not the schema default. Without a default
// every value counts.
func notDefault(v engine.Value, _ engine.Options, st engine.Setting) bool {
	if st.Default.IsZero() {
		return true
	}
	return !reflect.DeepEqual(v.Any(), st.Default.Any())
}

// moeCacheUnused reports the case of llama.cpp where an expert cache size has
// no effect on the model: cpu-moe is not true, and n-cpu-moe is unset or 0.
func moeCacheUnused(_ engine.Value, opts engine.Options, _ engine.Setting) bool {
	cpuMoE, _ := opts["cpu-moe"].AsBool()
	nCPU, _ := opts["n-cpu-moe"].AsInt()
	return !cpuMoE && nCPU == 0
}
