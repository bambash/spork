package fleet

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

func TestSettingsGivesTheSchemaOfTheCopy(t *testing.T) {
	h := newHarness(t)
	got, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if got.Model != demoModel || got.Engine != engine.Fake || got.EngineName != "Fake engine" || got.ContextLength != 32768 {
		t.Errorf("settings = %+v, want the demo model and the fake engine", got)
	}
	want := []string{"context", "load-time", "speed", "fail", "crash-after", "max-lifetime", "thinking"}
	if keys := got.Schema.Keys(); !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
	if n := len(h.procs.specs()); n != 0 {
		t.Errorf("Settings started %d processes, want none", n)
	}
	if _, err := os.Stat(h.statePath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the state file exists after Settings: %v", err)
	}
}

func TestSettingsOfAModelThatIsNotThere(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.Settings(t.Context(), "demo-not-here")
	wantCode(t, err, apitypes.CodeModelNotFound)
}

func TestSettingsOfAModelWhoseEngineSporkCannotStart(t *testing.T) {
	model := ModelEntry{
		Engine: "basalt",
		Ref:    engine.ModelRef{ID: "pretend-granite-4b", Name: "granite-4b", Format: engine.FormatFake},
		Title:  "Granite 4B",
	}
	models, err := NewStaticModels([]ModelEntry{model})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("no adapter", func(t *testing.T) {
		h := newHarness(t, func(d *Deps) { d.Models = models })
		_, err := h.m.Settings(t.Context(), "pretend-granite-4b")
		coded := wantCode(t, err, apitypes.CodeEngineUnknown)
		if coded.Detail["engine"] != "basalt" {
			t.Errorf("detail = %v, want the engine", coded.Detail)
		}
	})

	t.Run("no copy of the engine", func(t *testing.T) {
		none, err := NewStaticInstalls()
		if err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, func(d *Deps) { d.Installs = none })
		_, err = h.m.Settings(t.Context(), demoModel)
		coded := wantCode(t, err, apitypes.CodeEngineUnknown)
		if coded.Detail["engine"] != "fake" {
			t.Errorf("detail = %v, want the engine", coded.Detail)
		}
		if !errors.Is(err, ErrNotInstalled) {
			t.Errorf("error = %v, want it to wrap ErrNotInstalled", err)
		}
	})
}

func TestStartReportsTheChangedSettingsAndTheCommandLine(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"load-time": 0.5, "speed": fake.DefaultSpeed, "fail": "none"})

	want := map[string]any{"load-time": 0.5}
	if !reflect.DeepEqual(started.Settings, want) {
		t.Errorf("Settings of the start = %v, want %v", started.Settings, want)
	}
	if got := h.get(started.ID).Settings; !reflect.DeepEqual(got, want) {
		t.Errorf("Settings of Get = %v, want %v", got, want)
	}

	specs := h.procs.specs()
	if len(specs) != 1 {
		t.Fatalf("started %d processes, want 1", len(specs))
	}
	spec := specs[0]
	if i := slices.Index(spec.Args, "--load-time"); i < 0 || i+1 >= len(spec.Args) || spec.Args[i+1] != "0.5" {
		t.Errorf("args = %v, want --load-time 0.5", spec.Args)
	}
	wantLine := engine.CommandLine(engine.LaunchPlan{Executable: spec.Program, Args: spec.Args})
	if started.CommandLine != wantLine {
		t.Errorf("CommandLine = %q, want %q", started.CommandLine, wantLine)
	}
	if !strings.Contains(started.CommandLine, "--load-time 0.5") {
		t.Errorf("CommandLine = %q, want --load-time 0.5", started.CommandLine)
	}
}

func TestTheCommandLineHoldsNoKey(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	key := h.keyOf(started.ID)

	if started.CommandLine == "" {
		t.Fatal("CommandLine is empty, want the command of the engine")
	}
	if strings.Contains(started.CommandLine, key) {
		t.Error("CommandLine holds the engine key")
	}
	listed, err := json.Marshal(h.m.List())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"the list":   string(listed),
		"the state":  h.stateText(),
		"the events": h.events.text(t),
	} {
		if strings.Contains(text, key) {
			t.Errorf("%s holds the engine key", name)
		}
	}
}

func TestShownCommandMasksTheKey(t *testing.T) {
	key := engine.NewSecret("pretend-engine-key-0123456789")
	args := []string{"--api-key", key.Reveal(), "--port", "40100"}

	cases := map[string]engine.LaunchPlan{
		"with the secret of the plan":    {Executable: "fake-engine", Args: args, Secrets: []engine.Secret{key}},
		"without the secret of the plan": {Executable: "fake-engine", Args: args},
	}
	for name, plan := range cases {
		t.Run(name, func(t *testing.T) {
			text := shownCommand(plan, key)
			if !strings.Contains(text, "--api-key "+engine.Mask) {
				t.Errorf("command = %q, want the key masked", text)
			}
			if strings.Contains(text, key.Reveal()) {
				t.Errorf("command = %q, holds the key", text)
			}
		})
	}
}

func TestChangedSettings(t *testing.T) {
	schema := engine.Schema{Settings: []engine.Setting{
		{Key: "size", Type: engine.TypeInt, Default: engine.Int(8)},
		{Key: "warm", Type: engine.TypeBool},
		{Key: "mmap", Type: engine.TypeBool, Default: engine.Bool(true), Off: "no-mmap"},
		{Key: "mode", Type: engine.TypeChoice, Choices: []string{"a", "b"}, Default: engine.String("a")},
		{Key: "name", Type: engine.TypeString},
	}}
	cases := []struct {
		name    string
		options map[string]any
		want    map[string]any
	}{
		{"no options", nil, map[string]any{}},
		{"all defaults", map[string]any{"size": 8, "warm": false, "mmap": true, "mode": "a"}, map[string]any{}},
		{
			"changed values and an unknown option",
			map[string]any{"size": 16, "warm": true, "mmap": false, "mode": "b", "name": "x", "extra": 1},
			map[string]any{"size": int64(16), "warm": true, "mmap": false, "mode": "b", "name": "x", "extra": int64(1)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			options, err := engine.OptionsFrom(c.options)
			if err != nil {
				t.Fatalf("OptionsFrom: %v", err)
			}
			got := changedSettings(schema, options)
			if got == nil {
				t.Fatal("changedSettings is nil, want an empty map")
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("changedSettings = %v, want %v", got, c.want)
			}
		})
	}
}

func TestARestoredInstanceWithoutSettingsShowsAnEmptySet(t *testing.T) {
	layout := newLayout(t)
	record := savedRecord(t, layout, "i-stopped22", apitypes.InstanceStopped, 51001)
	record.Instance.Settings = nil
	writeState(t, layout, record)

	h := newHarnessIn(t, layout, adopt(record))
	list := h.m.List()
	if len(list) != 1 {
		t.Fatalf("List has %d instances, want 1", len(list))
	}
	if list[0].Settings == nil || len(list[0].Settings) != 0 {
		t.Errorf("Settings = %v, want an empty set", list[0].Settings)
	}
}
