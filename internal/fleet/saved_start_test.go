package fleet

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// growingFake is the fake engine with the mark of an engine whose cache
// grows with the conversation, so a test sees the default of the full
// context.
type growingFake struct{ *fake.Adapter }

// Schema returns the schema of the fake engine with the mark.
func (g growingFake) Schema(caps engine.Capabilities) engine.Schema {
	schema := g.Adapter.Schema(caps)
	schema.ContextGrows = true
	return schema
}

// growingContext replaces the fake engine of the harness with growingFake.
func growingContext(t *testing.T) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake engine: %v", err)
		}
		d.Engines = mustRegistry(t, growingFake{inner.(*fake.Adapter)})
	}
}

// argValue returns the value after the flag in the arguments of the last
// process that the fleet started, and false when the flag is not there.
func (h *harness) argValue(flag string) (string, bool) {
	h.t.Helper()
	specs := h.procs.specs()
	if len(specs) == 0 {
		h.t.Fatal("no process was started")
	}
	args := specs[len(specs)-1].Args
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return "", false
	}
	return args[i+1], true
}

// writeSavedFor writes the file of the saved settings with one model.
func writeSavedFor(t *testing.T, layout config.Layout, model string, options map[string]any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"version": savedSettingsVersion, "models": map[string]any{
		model: map[string]any{"options": options, "changed": "2031-03-04T05:06:07Z"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layout.StateDir(), savedSettingsFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) save(options map[string]any) {
	h.t.Helper()
	if _, err := h.m.SaveSettings(h.t.Context(), demoModel, options); err != nil {
		h.t.Fatalf("SaveSettings: %v", err)
	}
}

func TestStartWithoutOptionsUsesTheSavedSettings(t *testing.T) {
	h := newHarness(t)
	h.save(map[string]any{"load-time": 0.5})
	started := h.start(nil)
	if v, ok := h.argValue("--load-time"); !ok || v != "0.5" {
		t.Errorf("--load-time = %q, %v; want 0.5", v, ok)
	}
	if want := map[string]string{"load-time": apitypes.SettingSourceSaved}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
	if len(started.LeftOut) != 0 {
		t.Errorf("left out = %v, want none", started.LeftOut)
	}
}

func TestStartWithOptionsTakesNothingFromTheSavedSettings(t *testing.T) {
	h := newHarness(t)
	h.save(map[string]any{"load-time": 0.5})
	started := h.start(map[string]any{"speed": 50.0})
	if _, ok := h.argValue("--load-time"); ok {
		t.Error("the start sent the saved load time beside its own options")
	}
	if want := map[string]string{"speed": apitypes.SettingSourceRequest}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
}

func TestStartWithoutASavedContextGetsTheFullContext(t *testing.T) {
	h := newHarness(t, growingContext(t))
	started := h.start(nil)
	if v, ok := h.argValue("--context"); !ok || v != "32768" {
		t.Errorf("--context = %q, %v; want the context of the model, 32768", v, ok)
	}
	if want := map[string]string{"context": apitypes.SettingSourceDefaultContext}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
	if got := started.Settings["context"]; got != int64(32768) {
		t.Errorf("Settings[context] = %v, want 32768", got)
	}
}

func TestStartWithOptionsAlsoGetsTheFullContext(t *testing.T) {
	h := newHarness(t, growingContext(t))
	started := h.start(map[string]any{"load-time": 0.5})
	if v, ok := h.argValue("--context"); !ok || v != "32768" {
		t.Errorf("--context = %q, %v; want 32768", v, ok)
	}
	want := map[string]string{"load-time": apitypes.SettingSourceRequest, "context": apitypes.SettingSourceDefaultContext}
	if !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
}

// The fake engine sets its own context from the model in its plan, so the
// argument list holds --context in every case. The test checks what the
// rule of the fleet adds: no source of the default and no setting.
func TestStartLeavesTheContextToAnEngineWhoseCacheDoesNotGrow(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	if len(started.SettingSources) != 0 {
		t.Errorf("sources = %v, want none", started.SettingSources)
	}
	if _, ok := started.Settings["context"]; ok {
		t.Errorf("Settings = %v, want no context: the rule of the fleet set none", started.Settings)
	}
}

func TestStartLeavesOutASavedValueTheEngineNoLongerTakes(t *testing.T) {
	layout := newLayout(t)
	writeSavedFor(t, layout, demoModel, map[string]any{"context": 1, "load-time": 0.5, "warp-drive": true})
	h := newHarnessIn(t, layout)

	settings, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Saved) != 3 {
		t.Errorf("saved = %v, want the three values of the file", settings.Saved)
	}
	if keys := problemKeys(settings.Effective.LeftOut); !slices.Equal(keys, []string{"context", "warp-drive"}) {
		t.Errorf("reported = %v, want context and warp-drive", keys)
	}

	started := h.start(nil)
	if v, ok := h.argValue("--load-time"); !ok || v != "0.5" {
		t.Errorf("--load-time = %q, %v; want 0.5", v, ok)
	}
	// The fake engine sets --context from the model itself, so the saved
	// value 1 is the thing to check: it must not reach the engine.
	if v, ok := h.argValue("--context"); ok && v != "32768" {
		t.Errorf("--context = %q, want the context of the model or none: the saved value must not be sent", v)
	}
	args := h.procs.specs()[0].Args
	if slices.Contains(args, "--warp-drive") {
		t.Errorf("args = %v, want no value that the engine does not take", args)
	}
	if keys := problemKeys(started.LeftOut); !slices.Equal(keys, []string{"context", "warp-drive"}) {
		t.Errorf("left out = %v, want context and warp-drive", keys)
	}
	if !strings.Contains(h.logs.String(), "leaves out saved launch settings") {
		t.Errorf("log = %q, want the left-out values", h.logs.String())
	}
	data, err := os.ReadFile(filepath.Join(layout.StateDir(), savedSettingsFile))
	if err != nil || !strings.Contains(string(data), "warp-drive") {
		t.Errorf("the file lost the value that the engine does not take: %v %s", err, data)
	}
}

func TestSwapUsesTheSavedSettings(t *testing.T) {
	h := newHarness(t, growingContext(t))
	h.save(map[string]any{"load-time": 0.5})
	in, err := h.m.Swap(t.Context(), Want{Model: demoModel}, "")
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if v, ok := h.argValue("--load-time"); !ok || v != "0.5" {
		t.Errorf("--load-time = %q, %v; want 0.5", v, ok)
	}
	if v, ok := h.argValue("--context"); !ok || v != "32768" {
		t.Errorf("--context = %q, %v; want 32768", v, ok)
	}
	want := map[string]string{"load-time": apitypes.SettingSourceSaved, "context": apitypes.SettingSourceDefaultContext}
	if !reflect.DeepEqual(in.SettingSources, want) {
		t.Errorf("sources = %v, want %v", in.SettingSources, want)
	}
}

func TestSavedSettingsSurviveARestartOfTheFleet(t *testing.T) {
	h := newHarness(t)
	h.save(map[string]any{"load-time": 0.5})
	again := h.restart()
	settings, err := again.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatal(err)
	}
	if want := (engine.Options{"load-time": engine.Float(0.5)}); !reflect.DeepEqual(settings.Saved, want) {
		t.Errorf("saved after the restart = %v, want %v", settings.Saved, want)
	}
	again.start(nil)
	if v, ok := again.argValue("--load-time"); !ok || v != "0.5" {
		t.Errorf("--load-time = %q, %v; want 0.5", v, ok)
	}
}

func TestSaveSettingsRefusesWhatTheEngineDoesNotTake(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]any
		key     string
		problem string
	}{
		{"a value out of range", map[string]any{"context": 1}, "context", string(engine.CodeOptionValueInvalid)},
		{"a key the engine does not take", map[string]any{"warp-drive": true}, "warp-drive", string(engine.CodeOptionUnknown)},
		{"a list", map[string]any{"load-time": []any{1}}, "load-time", string(engine.CodeOptionValueInvalid)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.m.SaveSettings(t.Context(), demoModel, tt.options)
			coded := wantCode(t, err, apitypes.CodeOptionValueInvalid)
			if coded.Detail["key"] != tt.key {
				t.Errorf("detail key = %v, want %q", coded.Detail["key"], tt.key)
			}
			problems, _ := coded.Detail["problems"].([]apitypes.LaunchProblem)
			if len(problems) == 0 || problems[0].Code != tt.problem {
				t.Errorf("problems = %+v, want the code %q", problems, tt.problem)
			}
			if _, err := os.Stat(filepath.Join(h.layout.StateDir(), savedSettingsFile)); !os.IsNotExist(err) {
				t.Errorf("a refused save wrote the file: %v", err)
			}
		})
	}
}

func TestSaveSettingsOverTheLimits(t *testing.T) {
	h := newHarness(t)
	many := map[string]any{}
	for i := range apitypes.StartOptionsMax + 1 {
		many[fmt.Sprintf("key-%02d", i)] = 1
	}
	_, err := h.m.SaveSettings(t.Context(), demoModel, many)
	wantCode(t, err, apitypes.CodeInvalidRequest)
}

func TestSaveSettingsOfAModelThatIsNotThere(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.SaveSettings(t.Context(), "demo-not-here", map[string]any{"load-time": 0.5})
	wantCode(t, err, apitypes.CodeModelNotFound)
}

func TestClearSettings(t *testing.T) {
	h := newHarness(t)
	h.save(map[string]any{"load-time": 0.5})
	got, err := h.m.ClearSettings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("ClearSettings: %v", err)
	}
	if got.Saved != nil || len(got.Effective.Options) != 0 {
		t.Errorf("settings after the clear = %+v, want nothing saved", got)
	}
	again := h.restart()
	settings, err := again.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Saved != nil {
		t.Errorf("saved after a restart = %v, want nil", settings.Saved)
	}
}

func TestSettingsGiveTheEffectiveSettings(t *testing.T) {
	h := newHarness(t, growingContext(t))
	h.save(map[string]any{"load-time": 0.5})
	got, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatal(err)
	}
	wantOptions := engine.Options{"load-time": engine.Float(0.5), "context": engine.Int(32768)}
	if !reflect.DeepEqual(got.Effective.Options, wantOptions) {
		t.Errorf("effective = %v, want %v", got.Effective.Options, wantOptions)
	}
	wantSources := map[string]string{"load-time": apitypes.SettingSourceSaved, "context": apitypes.SettingSourceDefaultContext}
	if !reflect.DeepEqual(got.Effective.Sources, wantSources) {
		t.Errorf("sources = %v, want %v", got.Effective.Sources, wantSources)
	}
	if want := (engine.Options{"load-time": engine.Float(0.5)}); !reflect.DeepEqual(got.Saved, want) {
		t.Errorf("saved = %v, want %v", got.Saved, want)
	}
}

func TestSettingsGiveTheContextDefault(t *testing.T) {
	const demoContext = 32768
	noContext := func(t *testing.T) func(*Deps) {
		return func(d *Deps) {
			var entries []ModelEntry
			for _, m := range fake.DemoModels() {
				m.Ref.ContextLength = 0
				entries = append(entries, ModelEntry{Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes, Demo: true})
			}
			models, err := NewStaticModels(entries)
			if err != nil {
				t.Fatalf("build the model source: %v", err)
			}
			d.Models = models
		}
	}
	tests := []struct {
		name    string
		changes []func(*Deps)
		saved   map[string]any
		want    int
	}{
		{"growing engine, no saved settings", []func(*Deps){growingContext(t)}, nil, demoContext},
		{"growing engine, saved context", []func(*Deps){growingContext(t)}, map[string]any{"context": 4096}, demoContext},
		{"growing engine, saved settings without context", []func(*Deps){growingContext(t)}, map[string]any{"load-time": 0.5}, demoContext},
		{"engine that does not grow", nil, nil, 0},
		{"growing engine, model states no context length", []func(*Deps){growingContext(t), noContext(t)}, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.changes...)
			if tt.saved != nil {
				h.save(tt.saved)
			}
			got, err := h.m.Settings(t.Context(), demoModel)
			if err != nil {
				t.Fatal(err)
			}
			if got.ContextDefault != tt.want {
				t.Errorf("context default = %d, want %d", got.ContextDefault, tt.want)
			}
		})
	}
}
