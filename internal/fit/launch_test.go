package fit

import "testing"

// TestLaunchContext checks the context that a launch uses: the setting, then
// the engine's default, then the model's stated context.
func TestLaunchContext(t *testing.T) {
	c := testCoefficients()
	model := fp8Pack()
	for _, tc := range []struct {
		name   string
		in     Input
		want   int64
		wantOK bool
	}{
		{"setting", Input{Engine: EngineBasalt, Model: model, Settings: Settings{ContextTokens: 4096}}, 4096, true},
		// The slots of Basalt do not multiply the launch context.
		{"setting with slots", Input{Engine: EngineBasalt, Model: model, Settings: Settings{ContextTokens: 4096, MaxRunning: 4}}, 4096, true},
		{"engine default", Input{Engine: EngineBasalt, Model: model}, 8192, true},
		{"model context", Input{Engine: EngineLlamaCpp, Model: withContext(model, 32768)}, 32768, true},
		{"none", Input{Engine: EngineLlamaCpp, Model: withContext(model, 0)}, 0, false},
		{"engine without coefficients", Input{Engine: "fake", Model: model, Settings: Settings{ContextTokens: 4096}}, 0, false},
		// Evaluate answers a negative context with input_invalid, so no context is launched.
		{"negative setting", Input{Engine: EngineBasalt, Model: model, Settings: Settings{ContextTokens: -4096}}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := LaunchContext(tc.in, c)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("LaunchContext = %d, %t; want %d, %t", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestLaunchCacheTypes checks the names of the cache types that a launch uses.
// A setting wins, and an empty setting takes the engine's default.
func TestLaunchCacheTypes(t *testing.T) {
	c := testCoefficients()
	model := fp8Pack()
	t.Run("settings win", func(t *testing.T) {
		k, v := LaunchCacheTypes(Input{Engine: EngineBasalt, Model: model, Settings: Settings{KType: "int8", VType: "fp8"}}, c)
		if k != "int8" || v != "fp8" {
			t.Errorf("types %q, %q; want int8, fp8", k, v)
		}
	})
	t.Run("empty takes the default", func(t *testing.T) {
		k, v := LaunchCacheTypes(Input{Engine: EngineBasalt, Model: model}, c)
		if k != "fp16" || v != "fp16" {
			t.Errorf("types %q, %q; want the default fp16, fp16", k, v)
		}
	})
	t.Run("one setting and one default", func(t *testing.T) {
		k, v := LaunchCacheTypes(Input{Engine: EngineLlamaCpp, Model: model, Settings: Settings{KType: "q8_0"}}, c)
		if k != "q8_0" || v != "f16" {
			t.Errorf("types %q, %q; want q8_0, f16", k, v)
		}
	})
	t.Run("no name and no default", func(t *testing.T) {
		cc := testCoefficients()
		for i := range cc.Engines {
			if cc.Engines[i].Engine == EngineVLLM {
				cc.Engines[i].DefaultKVType = ""
			}
		}
		k, v := LaunchCacheTypes(Input{Engine: EngineVLLM, Model: model}, cc)
		if k != "" || v != "" {
			t.Errorf("types %q, %q; want none", k, v)
		}
	})
	t.Run("engine without coefficients", func(t *testing.T) {
		k, v := LaunchCacheTypes(Input{Engine: "fake", Model: model, Settings: Settings{KType: "int8"}}, c)
		if k != "" || v != "" {
			t.Errorf("types %q, %q; want none", k, v)
		}
	})
}
