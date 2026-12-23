package fleet

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/recipe"
)

// The schemas of the table stand for the engines: their context key and
// whether their cache grows with the conversation. The adapters' own tests
// prove that each adapter sets these two fields so.
func ruleSchemas() map[string]engine.Schema {
	return map[string]engine.Schema{
		"basalt": {
			Settings: []engine.Setting{
				{Key: "max-context", Type: engine.TypeInt, Min: engine.Known(256.0), Max: engine.Known(4194304.0), Default: engine.Int(8192)},
				{Key: "kv", Type: engine.TypeChoice, Choices: []string{"fp16", "int8"}},
			},
			ContextKey: "max-context", ContextGrows: true,
		},
		"llamacpp": {
			Settings: []engine.Setting{
				{Key: "ctx-size", Type: engine.TypeInt, Min: engine.Known(0.0), Default: engine.Int(0)},
				{Key: "parallel", Type: engine.TypeInt, Min: engine.Known(-1.0), Default: engine.Int(-1)},
			},
			ContextKey: "ctx-size",
		},
		"vllm": {
			Settings:   []engine.Setting{{Key: "max-model-len", Type: engine.TypeInt, Min: engine.Known(1.0), Max: engine.Known(67108864.0)}},
			ContextKey: "max-model-len",
		},
		"fake": {
			Settings:   []engine.Setting{{Key: "context", Type: engine.TypeInt, Min: engine.Known(256.0), Max: engine.Known(1048576.0)}},
			ContextKey: "context",
		},
	}
}

func TestLaunchOptions(t *testing.T) {
	const (
		million = 1048576
		req     = apitypes.SettingSourceRequest
		saved   = apitypes.SettingSourceSaved
		full    = apitypes.SettingSourceDefaultContext
	)
	tests := []struct {
		name             string
		engine           string
		requested, saved engine.Options
		contextLength    int
		want             engine.Options
		sources          map[string]string
		leftOut          []string
	}{
		{"options given: the saved ones are not merged, the full context is added", "basalt",
			engine.Options{"kv": engine.String("int8")}, engine.Options{"kv": engine.String("fp16")}, million,
			engine.Options{"kv": engine.String("int8"), "max-context": engine.Int(million)},
			map[string]string{"kv": req, "max-context": full}, nil},
		{"options given with the context", "basalt",
			engine.Options{"max-context": engine.Int(65536)}, nil, million,
			engine.Options{"max-context": engine.Int(65536)}, map[string]string{"max-context": req}, nil},
		{"no options: the saved ones, and the full context", "basalt",
			nil, engine.Options{"kv": engine.String("int8")}, million,
			engine.Options{"kv": engine.String("int8"), "max-context": engine.Int(million)},
			map[string]string{"kv": saved, "max-context": full}, nil},
		{"no options: a saved context stays", "basalt",
			nil, engine.Options{"max-context": engine.Int(32768)}, million,
			engine.Options{"max-context": engine.Int(32768)}, map[string]string{"max-context": saved}, nil},
		{"nothing saved: the full context", "basalt",
			nil, nil, million,
			engine.Options{"max-context": engine.Int(million)}, map[string]string{"max-context": full}, nil},
		{"a model with no context length", "basalt",
			nil, nil, 0, engine.Options{}, map[string]string{}, nil},
		{"a model whose context is under the minimum of the setting gets no context", "basalt",
			nil, nil, 100, engine.Options{}, map[string]string{}, nil},
		{"no options: saved values without a context key, the saved map stays as it was", "basalt",
			nil, engine.Options{"kv": engine.String("int8")}, million,
			engine.Options{"kv": engine.String("int8"), "max-context": engine.Int(million)},
			map[string]string{"kv": saved, "max-context": full}, nil},
		{"a model longer than the setting takes", "basalt",
			nil, nil, 8388608,
			engine.Options{"max-context": engine.Int(4194304)}, map[string]string{"max-context": full}, nil},
		{"an empty set of options names none", "basalt",
			engine.Options{}, engine.Options{"kv": engine.String("int8")}, 0,
			engine.Options{"kv": engine.String("int8")}, map[string]string{"kv": saved}, nil},
		{"saved values that the engine no longer takes are left out", "basalt",
			nil, engine.Options{"kv": engine.String("nvfp9"), "warp-drive": engine.Bool(true), "max-context": engine.Int(65536)}, million,
			engine.Options{"max-context": engine.Int(65536)}, map[string]string{"max-context": saved}, []string{"kv", "warp-drive"}},
		{"options given: no saved value is reported", "basalt",
			engine.Options{"kv": engine.String("int8")}, engine.Options{"warp-drive": engine.Bool(true)}, 0,
			engine.Options{"kv": engine.String("int8")}, map[string]string{"kv": req}, nil},
		{"llama.cpp keeps its own default", "llamacpp",
			nil, nil, 131072, engine.Options{}, map[string]string{}, nil},
		{"llama.cpp with saved settings", "llamacpp",
			nil, engine.Options{"parallel": engine.Int(2)}, 131072,
			engine.Options{"parallel": engine.Int(2)}, map[string]string{"parallel": saved}, nil},
		{"vLLM keeps its own default", "vllm",
			nil, nil, 131072, engine.Options{}, map[string]string{}, nil},
		{"the fake engine keeps its own default", "fake",
			nil, nil, 32768, engine.Options{}, map[string]string{}, nil},
		{"the fake engine with options", "fake",
			engine.Options{"context": engine.Int(4096)}, nil, 32768,
			engine.Options{"context": engine.Int(4096)}, map[string]string{"context": req}, nil},
	}
	schemas := ruleSchemas()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requested := maps.Clone(tt.requested)
			savedBefore := maps.Clone(tt.saved)
			got := launchOptions(tt.requested, tt.saved, nil, schemas[tt.engine], tt.contextLength)
			if !reflect.DeepEqual(tt.saved, savedBefore) {
				t.Errorf("the saved map changed: %v, want %v", tt.saved, savedBefore)
			}
			if got.Options == nil || got.Sources == nil || got.LeftOut == nil {
				t.Fatalf("result = %+v, want no nil map and no nil list", got)
			}
			if !reflect.DeepEqual(got.Options, tt.want) {
				t.Errorf("options = %v, want %v", got.Options, tt.want)
			}
			if !reflect.DeepEqual(got.Sources, tt.sources) {
				t.Errorf("sources = %v, want %v", got.Sources, tt.sources)
			}
			if keys := problemKeys(got.LeftOut); !slices.Equal(keys, tt.leftOut) {
				t.Errorf("left out = %v, want %v", keys, tt.leftOut)
			}
			got.Options["changed-by-the-test"] = engine.Bool(true)
			if !reflect.DeepEqual(tt.requested, requested) {
				t.Error("the result shares its map with the request")
			}
		})
	}
}

// A saved value that the schema refuses can be long, and the engine message
// can hold it. The message of a left-out value is bounded and keeps the key.
func TestALeftOutMessageIsBoundedAndKeepsTheKey(t *testing.T) {
	long := strings.Repeat("y", 4000)
	schema := engine.Schema{Settings: []engine.Setting{
		{Key: "kv", Type: engine.TypeChoice, Choices: []string{"fp16", strings.Repeat("z", 300)}},
	}}
	got := launchOptions(nil, engine.Options{"kv": engine.String(long)}, nil, schema, 0)
	if len(got.LeftOut) != 1 {
		t.Fatalf("left out = %+v, want one problem", got.LeftOut)
	}
	p := got.LeftOut[0]
	if p.Key != "kv" {
		t.Errorf("key = %q, want kv", p.Key)
	}
	if len(p.Message) > leftOutMessageMax+len("…") || !strings.HasSuffix(p.Message, "…") {
		t.Errorf("message = %d bytes, want at most %d bytes and an ellipsis", len(p.Message), leftOutMessageMax)
	}
	if !utf8.ValidString(p.Message) {
		t.Error("message is not valid UTF-8")
	}
	if !strings.Contains(p.Message, `"kv"`) {
		t.Errorf("message = %q, want the key named", p.Message)
	}
}

func TestBoundedMessageCutsOnARuneStart(t *testing.T) {
	// The euro sign takes three bytes, so byte 256 falls inside one.
	text := strings.Repeat("a", leftOutMessageMax-1) + strings.Repeat("€", 10)
	got := boundedMessage(text)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Errorf("bounded = %q, want valid UTF-8 and an ellipsis", got)
	}
	if got := boundedMessage("short"); got != "short" {
		t.Errorf("short text = %q, want it unchanged", got)
	}
}

func TestALeftOutValueSaysWhy(t *testing.T) {
	saved := engine.Options{"kv": engine.String("nvfp9"), "warp-drive": engine.Bool(true)}
	got := launchOptions(nil, saved, nil, ruleSchemas()["basalt"], 0)
	want := map[string]string{"kv": string(engine.CodeOptionValueInvalid), "warp-drive": string(engine.CodeOptionUnknown)}
	if len(got.LeftOut) != len(want) {
		t.Fatalf("left out = %+v, want two problems", got.LeftOut)
	}
	for _, p := range got.LeftOut {
		if p.Code != want[p.Key] || p.Message == "" {
			t.Errorf("problem %+v, want the code %q and a message", p, want[p.Key])
		}
	}
}

// A proposal fills in only a start that names nothing and finds nothing
// saved. The owner's request and the owner's saved settings always win.
func TestLaunchOptionsWithAProposal(t *testing.T) {
	const (
		million = 1048576
		req     = apitypes.SettingSourceRequest
		saved   = apitypes.SettingSourceSaved
		prop    = apitypes.SettingSourceProposal
		full    = apitypes.SettingSourceDefaultContext
	)
	proposed := []recipe.Proposal{{Key: "kv", Value: engine.String("int8"), Rule: "test-kv", Note: "FN-39"}}
	tests := []struct {
		name             string
		requested, saved engine.Options
		want             engine.Options
		sources          map[string]string
	}{
		{"nothing named and nothing saved: the proposal, and the full context", nil, nil,
			engine.Options{"kv": engine.String("int8"), "max-context": engine.Int(million)},
			map[string]string{"kv": prop, "max-context": full}},
		{"a request of the same key wins", engine.Options{"kv": engine.String("fp16")}, nil,
			engine.Options{"kv": engine.String("fp16"), "max-context": engine.Int(million)},
			map[string]string{"kv": req, "max-context": full}},
		{"a request of another key takes nothing of the proposal", engine.Options{"max-context": engine.Int(65536)}, nil,
			engine.Options{"max-context": engine.Int(65536)}, map[string]string{"max-context": req}},
		{"a saved value of the same key wins", nil, engine.Options{"kv": engine.String("fp16")},
			engine.Options{"kv": engine.String("fp16"), "max-context": engine.Int(million)},
			map[string]string{"kv": saved, "max-context": full}},
		{"saved settings of another key take nothing of the proposal", nil, engine.Options{"max-context": engine.Int(32768)},
			engine.Options{"max-context": engine.Int(32768)}, map[string]string{"max-context": saved}},
		{"saved settings that are all left out take nothing of the proposal", nil, engine.Options{"warp-drive": engine.Bool(true)},
			engine.Options{"max-context": engine.Int(million)}, map[string]string{"max-context": full}},
	}
	schema := ruleSchemas()["basalt"]
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := launchOptions(tt.requested, tt.saved, proposed, schema, million)
			if !reflect.DeepEqual(got.Options, tt.want) {
				t.Errorf("options = %v, want %v", got.Options, tt.want)
			}
			if !reflect.DeepEqual(got.Sources, tt.sources) {
				t.Errorf("sources = %v, want %v", got.Sources, tt.sources)
			}
		})
	}
}

// TestLaunchChoiceOrder checks the order of the settings of a start: the
// options of the request, then the recipe, then the saved settings, then the
// proposal. Each case drops the steps above the one it checks, and the others
// are all set, so a step that comes too early in the order changes the answer.
func TestLaunchChoiceOrder(t *testing.T) {
	schema := ruleSchemas()["basalt"]
	requested := engine.Options{"max-context": engine.Int(4096)}
	named := engine.Options{"max-context": engine.Int(2048), "kv": engine.String("fp16")}
	saved := engine.Options{"max-context": engine.Int(1024), "kv": engine.String("int8")}
	proposed := []recipe.Proposal{{Key: "kv", Value: engine.String("int8")}}
	const (
		req  = apitypes.SettingSourceRequest
		rec  = apitypes.SettingSourceRecipe
		sav  = apitypes.SettingSourceSaved
		prop = apitypes.SettingSourceProposal
	)
	tests := []struct {
		name        string
		requested   engine.Options
		named       engine.Options
		saved       engine.Options
		proposed    []recipe.Proposal
		want        map[string]engine.Value
		wantSources map[string]string
	}{
		{"the request beats the recipe", requested, named, saved, proposed,
			map[string]engine.Value{"max-context": engine.Int(4096)},
			map[string]string{"max-context": req}},
		{"the recipe beats the saved settings", nil, named, saved, proposed,
			map[string]engine.Value{"max-context": engine.Int(2048), "kv": engine.String("fp16")},
			map[string]string{"max-context": rec, "kv": rec}},
		{"the saved settings beat the proposal", nil, nil, saved, proposed,
			map[string]engine.Value{"max-context": engine.Int(1024), "kv": engine.String("int8")},
			map[string]string{"max-context": sav, "kv": sav}},
		{"the proposal comes last", nil, nil, nil, proposed,
			map[string]engine.Value{"kv": engine.String("int8")},
			map[string]string{"kv": prop}},
		{"nothing gives nothing", nil, nil, nil, nil, map[string]engine.Value{}, map[string]string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := launchChoice(tc.requested, tc.named, tc.saved, tc.proposed, schema, 0)
			want := engine.Options{}
			for k, v := range tc.want {
				want[k] = v
			}
			if !reflect.DeepEqual(got.Options, want) {
				t.Errorf("options = %v, want %v", got.Options, want)
			}
			if !reflect.DeepEqual(got.Sources, tc.wantSources) {
				t.Errorf("sources = %v, want %v", got.Sources, tc.wantSources)
			}
		})
	}
}

// TestARecipeGetsTheFullContext checks that a recipe without a context length
// gets the full context of the model, as a saved set does, and that the source
// of the context is the default, not the recipe.
func TestARecipeGetsTheFullContext(t *testing.T) {
	const million = 1048576
	got := recipeLaunch(engine.Options{"kv": engine.String("int8")}, ruleSchemas()["basalt"], million)
	want := engine.Options{"kv": engine.String("int8"), "max-context": engine.Int(million)}
	if !reflect.DeepEqual(got.Options, want) {
		t.Errorf("options = %v, want %v", got.Options, want)
	}
	wantSources := map[string]string{"kv": apitypes.SettingSourceRecipe, "max-context": apitypes.SettingSourceDefaultContext}
	if !reflect.DeepEqual(got.Sources, wantSources) {
		t.Errorf("sources = %v, want %v", got.Sources, wantSources)
	}
}
