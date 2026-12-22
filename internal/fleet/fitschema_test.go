package fleet

import (
	"reflect"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
)

// realSchemaOf returns the schema that the adapter of the engine gives a build
// that prints every option of the engine. The tests read the real schemas, so a
// key that an engine gains is seen here.
func realSchemaOf(t *testing.T, id engine.ID) (engine.Schema, []engine.Setting) {
	t.Helper()
	var all []engine.Setting
	var schema engine.Schema
	var caps []string
	switch id {
	case engine.Basalt:
		all = basalt.AllSettings()
		caps = printedOptions(all)
		schema = (&basalt.Adapter{}).Schema(engine.NewCapabilities(caps, nil, nil))
	case engine.LlamaCpp:
		all = llamacpp.AllSettings()
		caps = printedOptions(all)
		schema = (&llamacpp.Adapter{}).Schema(engine.NewCapabilities(caps, nil, nil))
	case engine.VLLM:
		all = vllm.AllSettings()
		caps = printedOptions(all)
		schema = (&vllm.Adapter{}).Schema(engine.NewCapabilities(caps, nil, nil))
	default:
		t.Fatalf("no real schema for %s", id)
	}
	return schema, all
}

// printedOptions returns the option names of a build that prints every setting,
// and the names that turn a switch off.
func printedOptions(all []engine.Setting) []string {
	var out []string
	for _, st := range all {
		out = append(out, st.Key)
		if st.Off != "" {
			out = append(out, st.Off)
		}
	}
	return out
}

// classifiedEngines are the engines whose keys the fit model classifies.
var classifiedEngines = []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM}

// mappedKeys are the keys that fitSettings maps to a field of the fit model.
var mappedKeys = map[engine.ID][]string{
	engine.Basalt:   {"max-context", "kv", "max-running", "resident-budget-gib", "vram-reserve-mib", "ram-reserve-mib", "kv-resident"},
	engine.LlamaCpp: {"ctx-size", "n-gpu-layers", "cache-type-k", "cache-type-v", "cpu-moe", "n-cpu-moe", "moe-cache-mib", "spork-moe-cache-reserve-mib", "load-mode", "kv-offload"},
	engine.VLLM:     {"max-model-len", "kv-cache-dtype", "gpu-memory-utilization", "kv-cache-memory-bytes"},
}

// expectedUnmodeled are the keys that holds memory the fit model does not count.
// unmodeledRules must hold exactly these keys for each engine.
var expectedUnmodeled = map[engine.ID][]string{
	engine.Basalt: {"checkpoint-pool-mib", "conversation-cache-mib", "conversation-cache-prefault-mib",
		"conversation-cache-disk-queue-mib", "conversation-cache-disk-mib", "prompt-cache", "ple-io", "ple-row-cache",
		"kv-pool", "expert-cache", "drafter", "spec", "suffix-draft", "mtp-window", "vision", "media-cache", "no-pool",
		"pool-workers"},
	engine.LlamaCpp: {"batch-size", "ubatch-size", "flash-attn", "moe-cache-mib", "spork-moe-cache-reserve-mib"},
	engine.VLLM: {"speculative-config", "engram-config", "hf-overrides", "hf-config-path", "max-num-seqs",
		"max-num-batched-tokens", "compilation-config", "quantization", "dtype", "mamba-cache-mode"},
}

// noMemoryKeys are the keys that the fit model does not count and that hold no
// memory the model misses: they change speed, sampling, logging, limits or
// rounding, or they act only with a key of expectedUnmodeled, or the fit model's
// stated limit covers them. A new key of an engine must be classified: mapped in
// fitSettings, unmodeled in unmodeledRules, or listed here with the reason.
var noMemoryKeys = map[engine.ID][]string{
	engine.Basalt: {
		"reasoning-effort", "mmap-experts", "pool-affinity", "prefill", "prefill-cpu-share", "ple-inflight",
		"rope-scaling", "rope-scale", "yarn-orig-ctx", "stall-seconds",
		// Parking and checkpoint settings act only with a parked conversation or a
		// checkpoint, whose keys are unmodeled above.
		"prompt-cache-every", "prompt-cache-root", "conversation-cache-slots", "conversation-cache-min-free-mib",
		"conversation-cache-min-tokens", "conversation-cache-disk-min-tokens", "conversation-cache-eviction",
		"fit-max-tokens", "grammar", "more-samplers", "gbnf-grammar", "script-filter",
		"reasoning-budget-tokens", "thinking-loop-tokens", "thinking-max-codeblocks", "force-call-on-reopen",
		"answer-room", "video-max-tokens", "max-queue", "queue-timeout", "min-free-vram-mib", "max-payload-mib",
		"temperature", "top-p", "top-k", "min-p", "presence-penalty", "frequency-penalty", "repetition-penalty",
		"penalty-last-n", "seed", "thinking-temperature",
		// Idle sleep acts after the load. The engine itself leaves 8 GiB of RAM free.
		"idle-sleep",
	},
	engine.LlamaCpp: {
		// --parallel shares one context in recent builds, and the total cache does not change (plan risk 7).
		"parallel", "jinja", "reasoning", "temp", "top-p", "top-k", "min-p", "repeat-penalty", "reasoning-budget",
		"threads", "lazy-mode", "cache-ram", "cache-prompt", "cache-reuse",
	},
	engine.VLLM: {
		"enable-prefix-caching", "async-scheduling", "enforce-eager", "language-model-only",
		"enable-auto-tool-choice", "tool-call-parser", "reasoning-parser", "enable-prompt-tokens-details",
		"attention-backend", "gdn-prefill-backend", "kernel-config", "default-chat-template-kwargs",
		"load-format", "block-size", "distributed-executor-backend", "tensor-parallel-size",
	},
}

// TestEveryRealKeyIsClassified fails when an engine has a key that is in none of
// the three sets, and when a set names a key that the engine does not have.
func TestEveryRealKeyIsClassified(t *testing.T) {
	for _, id := range classifiedEngines {
		_, all := realSchemaOf(t, id)
		known := map[string]bool{}
		for _, st := range all {
			known[st.Key] = true
			inSet := 0
			for _, set := range [][]string{mappedKeys[id], expectedUnmodeled[id], noMemoryKeys[id]} {
				if slices.Contains(set, st.Key) {
					inSet++
				}
			}
			if inSet == 0 {
				t.Errorf("%s: key %q is in none of the mapped, unmodeled and no-memory sets: classify it", id, st.Key)
			}
		}
		for _, set := range []struct {
			name string
			keys []string
		}{{"mapped", mappedKeys[id]}, {"unmodeled", expectedUnmodeled[id]}, {"no-memory", noMemoryKeys[id]}} {
			for _, key := range set.keys {
				if !known[key] {
					t.Errorf("%s: the %s set names %q, which the engine does not have", id, set.name, key)
				}
			}
		}
	}
}

// TestUnmodeledRulesAreTheExpectedKeys checks that the rules of fitsettings.go
// hold exactly the expected keys of each engine.
func TestUnmodeledRulesAreTheExpectedKeys(t *testing.T) {
	for _, id := range classifiedEngines {
		var got []string
		for _, rule := range unmodeledRules {
			if rule.engine == id {
				got = append(got, rule.key)
			}
		}
		want := append([]string(nil), expectedUnmodeled[id]...)
		slices.Sort(got)
		slices.Sort(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the rules hold %v, want %v", id, got, want)
		}
	}
}

// TestUnmodeledDefaultIsNotCounted checks that a value at the schema default of an
// unmodeled key is not counted.
func TestUnmodeledDefaultIsNotCounted(t *testing.T) {
	for _, id := range classifiedEngines {
		schema, _ := realSchemaOf(t, id)
		for _, key := range expectedUnmodeled[id] {
			st, ok := schema.Lookup(key)
			if !ok {
				t.Errorf("%s: the schema lacks %q", id, key)
				continue
			}
			if st.Default.IsZero() {
				continue
			}
			got := unmodeledKeys(id, engine.Options{key: st.Default}, schema)
			if slices.Contains(got, key) {
				t.Errorf("%s: the default %v of %q is counted", id, st.Default.Any(), key)
			}
		}
	}
}

// chosenCandidates returns raw values to try for a setting, in order, so that a
// value that the schema accepts and that is not the default is found.
func chosenCandidates(st engine.Setting) []any {
	switch st.Type {
	case engine.TypeBool:
		return []any{true, false}
	case engine.TypeInt:
		if d, ok := st.Default.AsInt(); ok {
			return []any{d + 1, d - 1, int64(1), int64(0)}
		}
		return []any{int64(1), int64(2), int64(0)}
	case engine.TypeFloat:
		return []any{0.25, 0.5, 1.5}
	case engine.TypeChoice:
		var out []any
		for _, c := range st.Choices {
			out = append(out, c)
		}
		return out
	case engine.TypeJSON:
		return []any{"{}", `{"method":"ngram"}`, `{"cpu_offload":false}`, `{"mode":1}`, `{"num_speculative_tokens":2}`, `{"max_position_embeddings":4096}`, `{"cudagraph_mode":"FULL"}`}
	case engine.TypePath:
		return []any{"/models/demo-folder"}
	}
	return []any{"auto", "1", "x"}
}

// chosenValue returns a value of the setting that the schema accepts and that is
// not the default. A key in overrides takes its own value, which the test names
// because the rule needs it.
func chosenValue(st engine.Setting, overrides map[string]any) (engine.Value, bool) {
	candidates := chosenCandidates(st)
	if raw, ok := overrides[st.Key]; ok {
		candidates = []any{raw}
	}
	for _, raw := range candidates {
		opts, err := engine.OptionsFrom(map[string]any{st.Key: raw})
		if err != nil {
			continue
		}
		v := opts[st.Key]
		if st.Check(v) != nil {
			continue
		}
		if !st.Default.IsZero() && reflect.DeepEqual(v.Any(), st.Default.Any()) {
			continue
		}
		return v, true
	}
	return engine.Value{}, false
}

// chosenOverrides names the one value that a rule of unmodeledRules needs.
var chosenOverrides = map[string]any{
	"flash-attn": "off",
	"ple-io":     "ram",
}

// TestUnmodeledChosenValueCountsAndCapsTheLabel checks, for each unmodeled key,
// that a chosen value is counted, and that the label of a model that otherwise
// fits becomes tight through Fit with the reason setting_not_modeled.
func TestUnmodeledChosenValueCountsAndCapsTheLabel(t *testing.T) {
	for _, id := range classifiedEngines {
		schema, _ := realSchemaOf(t, id)
		for _, key := range expectedUnmodeled[id] {
			t.Run(string(id)+"/"+key, func(t *testing.T) {
				st, ok := schema.Lookup(key)
				if !ok {
					t.Fatalf("the schema lacks %q", key)
				}
				value, ok := chosenValue(st, chosenOverrides)
				if !ok {
					t.Fatalf("no value of %q is accepted and differs from the default", key)
				}
				opts := engine.Options{key: value}
				if got := unmodeledKeys(id, opts, schema); !slices.Contains(got, key) {
					t.Fatalf("the chosen value %v of %q is not counted", value.Any(), key)
				}
				h, samples := fitHarness(t, []engine.ID{id}, []ModelEntry{fitEntry(id, fitModelName)}, keptCopy(t, id))
				*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
				answer, err := h.m.Fit(t.Context(), fitModelName, withBudget(id, map[string]any{key: value.Any()}))
				if err != nil || answer.Verdict == nil {
					t.Fatalf("Fit: %v, %+v", err, answer)
				}
				if label := answer.Verdict.Label; label == apitypes.FitLabelFits || label == apitypes.FitLabelStreams {
					t.Errorf("label = %q with a chosen %q, want a label that is not fits", label, key)
				}
				if !slices.Contains(answer.Verdict.Reasons, apitypes.FitReasonSettingNotModeled) {
					t.Errorf("reasons = %v, want setting_not_modeled", answer.Verdict.Reasons)
				}
			})
		}
	}
}

// withBudget adds the Basalt resident budget, which gives Basalt a RAM tier, so
// that a verdict of Basalt can be fits at all. The budget is a mapped key.
func withBudget(id engine.ID, options map[string]any) map[string]any {
	if id == engine.Basalt {
		options["resident-budget-gib"] = 1
	}
	return options
}
