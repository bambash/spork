package fleet

import (
	"math"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
)

// testSchema returns a schema that holds the given settings.
func testSchema(settings ...engine.Setting) engine.Schema {
	return engine.Schema{Settings: settings}
}

// intWithDefault returns an integer setting with its default.
func intWithDefault(key string, def int64) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeInt, Default: engine.Int(def)}
}

// intSetting returns an integer setting with no default.
func intSetting(key string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeInt}
}

func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }
func intPtr(v int) *int       { return &v }

// TestFitSettingsBasalt checks each mapped key of Basalt to its field, with the
// unit of the setting.
func TestFitSettingsBasalt(t *testing.T) {
	opts := engine.Options{
		"max-context":         engine.Int(4096),
		"kv":                  engine.String("q8_0"),
		"max-running":         engine.Int(2),
		"resident-budget-gib": engine.Int(3),
		"vram-reserve-mib":    engine.Int(512),
		"ram-reserve-mib":     engine.Int(0),
		"kv-resident":         engine.Int(100),
	}
	got, bad := fitSettings(engine.Basalt, opts, 0, engine.Schema{})
	want := fit.Settings{
		ContextTokens:       4096,
		KType:               "q8_0",
		VType:               "q8_0",
		MaxRunning:          2,
		ResidentBudgetBytes: int64Ptr(3 << 30),
		VRAMReserveBytes:    int64Ptr(512 << 20),
		RAMReserveBytes:     int64Ptr(0),
		KVResidentTokens:    100,
		Unmodeled:           []string{},
	}
	if !reflect.DeepEqual(got, want) || len(bad) != 0 {
		t.Errorf("settings = %+v (bad %v), want %+v", got, bad, want)
	}
}

// TestBasaltSettingsDrafterChanged checks which settings turn the drafter off
// or pick another one. A spec that does not parse is a change, and it adds no
// invalid key, so the verdict keeps its other terms.
func TestBasaltSettingsDrafterChanged(t *testing.T) {
	tests := []struct {
		name string
		opts engine.Options
		want bool
	}{
		{"no key", engine.Options{}, false},
		{"spec 0", engine.Options{"spec": engine.Int(0)}, true},
		{"spec 1", engine.Options{"spec": engine.Int(1)}, true},
		{"spec 2", engine.Options{"spec": engine.Int(2)}, false},
		{"spec 16", engine.Options{"spec": engine.Int(16)}, false},
		{"drafter set", engine.Options{"drafter": engine.String("other")}, true},
		{"spec that does not parse", engine.Options{"spec": engine.String("on")}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, bad := fitSettings(engine.Basalt, tt.opts, 0, engine.Schema{})
			if got.DrafterChanged != tt.want {
				t.Errorf("DrafterChanged = %v, want %v", got.DrafterChanged, tt.want)
			}
			if len(bad) != 0 {
				t.Errorf("invalid keys %v, want none", bad)
			}
		})
	}
}

// TestFitSettingsBasaltWithoutACacheType checks that an unset cache type stays
// unset. The fit model's assumed type is not sent as a fact.
func TestFitSettingsBasaltWithoutACacheType(t *testing.T) {
	got, _ := fitSettings(engine.Basalt, engine.Options{"max-context": engine.Int(2048)}, 0, engine.Schema{})
	if got.KType != "" || got.VType != "" {
		t.Errorf("cache types = %q %q, want none", got.KType, got.VType)
	}
}

// TestFitSettingsLlamaCpp checks the mapping of llama.cpp: the context, the
// cache types, the layers, the expert cache and the load mode.
func TestFitSettingsLlamaCpp(t *testing.T) {
	tests := []struct {
		name  string
		opts  engine.Options
		share int64
		want  func(s *fit.Settings)
	}{
		{"context and types", engine.Options{"ctx-size": engine.Int(8192), "cache-type-k": engine.String("q8_0"), "cache-type-v": engine.String("f16")},
			0, func(s *fit.Settings) { s.ContextTokens, s.KType, s.VType = 8192, "q8_0", "f16" }},
		{"zero context stays unset", engine.Options{"ctx-size": engine.Int(0)}, 0, func(s *fit.Settings) {}},
		{"zero layers are kept", engine.Options{"n-gpu-layers": engine.Int(0)}, 0, func(s *fit.Settings) { s.GPULayers = intPtr(0) }},
		{"cpu-moe with a cache", engine.Options{"cpu-moe": engine.Bool(true), "moe-cache-mib": engine.Int(512)}, 0,
			func(s *fit.Settings) { s.CPUMoE, s.ExpertCacheBytes = true, int64Ptr(512<<20) }},
		{"n-cpu-moe gives no cache", engine.Options{"cpu-moe": engine.Bool(true), "n-cpu-moe": engine.Int(2), "moe-cache-mib": engine.Int(512)}, 0,
			func(s *fit.Settings) { s.CPUMoE = true }},
		{"n-cpu-moe alone sets cpu-moe", engine.Options{"n-cpu-moe": engine.Int(2)}, 0,
			func(s *fit.Settings) { s.CPUMoE = true }},
		{"reserve from the share", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(1024)}, 16 << 30,
			func(s *fit.Settings) {
				s.ExpertCacheBytes = int64Ptr((16384 - 1024) << 20)
				s.Unmodeled = []string{"spork-moe-cache-reserve-mib"}
			}},
		{"reserve below 1024 MiB gives no cache", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(15800)}, 16 << 30,
			func(s *fit.Settings) { s.Unmodeled = []string{"spork-moe-cache-reserve-mib"} }},
		{"reserve without a share gives no cache", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(1024)}, 0,
			func(s *fit.Settings) { s.Unmodeled = []string{"spork-moe-cache-reserve-mib"} }},
		// A reserve that leaves no room for the cache gives no cache. The subtraction
		// is never made for it, so the largest values cannot overflow.
		{"reserve equal to the share", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(16384)}, 16 << 30,
			func(s *fit.Settings) { s.Unmodeled = []string{"spork-moe-cache-reserve-mib"} }},
		{"reserve one above the share", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(16385)}, 16 << 30,
			func(s *fit.Settings) { s.Unmodeled = []string{"spork-moe-cache-reserve-mib"} }},
		{"reserve near the largest int64", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(math.MaxInt64 - 1)}, 16 << 30,
			func(s *fit.Settings) { s.Unmodeled = []string{"spork-moe-cache-reserve-mib"} }},
		{"share near the largest int64", engine.Options{"spork-moe-cache-reserve-mib": engine.Int(1024)}, math.MaxInt64,
			func(s *fit.Settings) {
				s.ExpertCacheBytes = int64Ptr(satMul(math.MaxInt64/fitMiB-1024, fitMiB))
				s.Unmodeled = []string{"spork-moe-cache-reserve-mib"}
			}},
		{"kv offload off", engine.Options{"kv-offload": engine.Bool(false)}, 0, func(s *fit.Settings) { s.KVOffload = boolPtr(false) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, bad := fitSettings(engine.LlamaCpp, tt.opts, tt.share, engine.Schema{})
			want := fit.Settings{Unmodeled: []string{}}
			tt.want(&want)
			if !reflect.DeepEqual(got, want) || len(bad) != 0 {
				t.Errorf("settings = %+v (bad %v), want %+v", got, bad, want)
			}
		})
	}
}

// TestFitSettingsLoadMode checks each value of load-mode. The default is unset.
func TestFitSettingsLoadMode(t *testing.T) {
	tests := map[string]*bool{"mmap": boolPtr(true), "none": boolPtr(false), "mlock": boolPtr(false),
		"mmap+mlock": boolPtr(false), "dio": boolPtr(false), "auto": nil}
	for mode, want := range tests {
		got, bad := fitSettings(engine.LlamaCpp, engine.Options{"load-mode": engine.String(mode)}, 0, engine.Schema{})
		if !reflect.DeepEqual(got.MMap, want) || len(bad) != 0 {
			t.Errorf("load-mode %s: MMap = %v (bad %v), want %v", mode, got.MMap, bad, want)
		}
	}
	_, bad := fitSettings(engine.LlamaCpp, engine.Options{"load-mode": engine.String("hybrid")}, 0, engine.Schema{})
	if !reflect.DeepEqual(bad, []string{"load-mode"}) {
		t.Errorf("an unknown load-mode is not reported: bad = %v", bad)
	}
}

// TestFitSettingsVLLM checks the mapping of vLLM.
func TestFitSettingsVLLM(t *testing.T) {
	opts := engine.Options{
		"max-model-len":          engine.Int(8192),
		"kv-cache-dtype":         engine.String("fp8"),
		"gpu-memory-utilization": engine.Float(0.9),
		"kv-cache-memory-bytes":  engine.Int(1 << 30),
	}
	got, bad := fitSettings(engine.VLLM, opts, 0, engine.Schema{})
	want := fit.Settings{ContextTokens: 8192, KType: "fp8", VType: "fp8", GPUMemoryUtilization: 0.9,
		KVCacheBytes: int64Ptr(1 << 30), Unmodeled: []string{}}
	if !reflect.DeepEqual(got, want) || len(bad) != 0 {
		t.Errorf("settings = %+v (bad %v), want %+v", got, bad, want)
	}
}

// TestFitSettingsUnsetIsUnknown checks that empty options give a zero setting,
// so the fit model takes every default.
func TestFitSettingsUnsetIsUnknown(t *testing.T) {
	for _, id := range []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM} {
		got, bad := fitSettings(id, engine.Options{}, 0, engine.Schema{})
		want := fit.Settings{Unmodeled: []string{}}
		if !reflect.DeepEqual(got, want) || len(bad) != 0 {
			t.Errorf("%s: settings = %+v (bad %v), want zero", id, got, bad)
		}
	}
}

// TestFitSettingsValueThatDoesNotParse checks that a value of the wrong type is
// unset and its key is reported. The fit model must never read it as a default.
func TestFitSettingsValueThatDoesNotParse(t *testing.T) {
	got, bad := fitSettings(engine.Basalt, engine.Options{"max-context": engine.String("many")}, 0, engine.Schema{})
	if got.ContextTokens != 0 {
		t.Errorf("ContextTokens = %d, want unset", got.ContextTokens)
	}
	if !reflect.DeepEqual(bad, []string{"max-context"}) {
		t.Errorf("bad = %v, want max-context", bad)
	}
}

// TestFitSettingsUnmodeled checks each key of the field notes: a value above or
// off its default adds the key, and a value at its default does not.
func TestFitSettingsUnmodeled(t *testing.T) {
	basalt := testSchema(
		intWithDefault("checkpoint-pool-mib", 4096),
		intWithDefault("prompt-cache", 6),
		intWithDefault("suffix-draft", 3),
		engine.Setting{Key: "ple-io", Type: engine.TypeChoice, Default: engine.String("direct")},
		engine.Setting{Key: "media-cache", Type: engine.TypeBool},
		engine.Setting{Key: "expert-cache", Type: engine.TypeString},
	)
	llama := testSchema(
		intWithDefault("batch-size", 2048),
		engine.Setting{Key: "flash-attn", Type: engine.TypeChoice, Default: engine.String("auto")},
		intSetting("moe-cache-mib"),
	)
	vllm := testSchema(engine.Setting{Key: "speculative-config", Type: engine.TypeJSON})
	tests := []struct {
		name   string
		id     engine.ID
		schema engine.Schema
		opts   engine.Options
		want   []string
	}{
		{"basalt pool at default", engine.Basalt, basalt, engine.Options{"checkpoint-pool-mib": engine.Int(4096)}, []string{}},
		{"basalt pool above default", engine.Basalt, basalt, engine.Options{"checkpoint-pool-mib": engine.Int(4097)}, []string{"checkpoint-pool-mib"}},
		{"basalt prompt cache above 6", engine.Basalt, basalt, engine.Options{"prompt-cache": engine.Int(7)}, []string{"prompt-cache"}},
		{"basalt prompt cache at 6", engine.Basalt, basalt, engine.Options{"prompt-cache": engine.Int(6)}, []string{}},
		{"basalt draft at default", engine.Basalt, basalt, engine.Options{"suffix-draft": engine.Int(3)}, []string{}},
		{"basalt draft off default", engine.Basalt, basalt, engine.Options{"suffix-draft": engine.Int(2)}, []string{"suffix-draft"}},
		{"basalt ple-io ram", engine.Basalt, basalt, engine.Options{"ple-io": engine.String("ram")}, []string{"ple-io"}},
		{"basalt ple-io direct", engine.Basalt, basalt, engine.Options{"ple-io": engine.String("direct")}, []string{}},
		{"basalt media cache off", engine.Basalt, basalt, engine.Options{"media-cache": engine.Bool(false)}, []string{}},
		{"basalt media cache on", engine.Basalt, basalt, engine.Options{"media-cache": engine.Bool(true)}, []string{"media-cache"}},
		{"basalt expert cache set", engine.Basalt, basalt, engine.Options{"expert-cache": engine.String("auto")}, []string{"expert-cache"}},
		{"llama batch at default", engine.LlamaCpp, llama, engine.Options{"batch-size": engine.Int(2048)}, []string{}},
		{"llama batch above default", engine.LlamaCpp, llama, engine.Options{"batch-size": engine.Int(4096)}, []string{"batch-size"}},
		{"llama flash attention off", engine.LlamaCpp, llama, engine.Options{"flash-attn": engine.String("off")}, []string{"flash-attn"}},
		{"llama flash attention auto", engine.LlamaCpp, llama, engine.Options{"flash-attn": engine.String("auto")}, []string{}},
		{"llama moe cache with no cpu-moe", engine.LlamaCpp, llama, engine.Options{"moe-cache-mib": engine.Int(512)}, []string{"moe-cache-mib"}},
		{"llama moe cache with cpu-moe", engine.LlamaCpp, llama, engine.Options{"moe-cache-mib": engine.Int(512), "cpu-moe": engine.Bool(true)}, []string{}},
		{"vllm speculative set", engine.VLLM, vllm, engine.Options{"speculative-config": engine.String("{}")}, []string{"speculative-config"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := fitSettings(tt.id, tt.opts, 0, tt.schema)
			if !reflect.DeepEqual(got.Unmodeled, tt.want) {
				t.Errorf("unmodeled = %v, want %v", got.Unmodeled, tt.want)
			}
		})
	}
}

// TestFitSettingsNegativeReserveIsInvalid checks that a negative expert-cache
// reserve gives no cache and that its key is reported as an invalid value.
func TestFitSettingsNegativeReserveIsInvalid(t *testing.T) {
	got, bad := fitSettings(engine.LlamaCpp, engine.Options{"spork-moe-cache-reserve-mib": engine.Int(-5)}, 16<<30, engine.Schema{})
	if got.ExpertCacheBytes != nil {
		t.Errorf("ExpertCacheBytes = %d, want none", *got.ExpertCacheBytes)
	}
	if !reflect.DeepEqual(bad, []string{"spork-moe-cache-reserve-mib"}) {
		t.Errorf("bad = %v, want the reserve key", bad)
	}
}

// TestFitSettingsBasaltCacheGrows checks that the cache counts as growing only
// when the build says so and kv-pool is unset or on.
func TestFitSettingsBasaltCacheGrows(t *testing.T) {
	grows := engine.Schema{ContextKey: "max-context", ContextGrows: true}
	tests := []struct {
		name   string
		schema engine.Schema
		opts   engine.Options
		want   bool
	}{
		{"kv-pool unset", grows, engine.Options{}, true},
		{"kv-pool on", grows, engine.Options{"kv-pool": engine.String("on")}, true},
		{"kv-pool full", grows, engine.Options{"kv-pool": engine.String("full")}, false},
		{"kv-pool count", grows, engine.Options{"kv-pool": engine.String("300k")}, false},
		{"a build whose cache does not grow", engine.Schema{}, engine.Options{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, bad := fitSettings(engine.Basalt, tt.opts, 0, tt.schema)
			if got.KVGrows != tt.want {
				t.Errorf("KVGrows = %v, want %v", got.KVGrows, tt.want)
			}
			if len(bad) != 0 {
				t.Errorf("bad = %v, want none", bad)
			}
		})
	}
}
