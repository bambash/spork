package basalt

import (
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// Every option that a recorded help text prints has a place in the
// allow-list. An option that has none stays closed, so this test does not
// find a hole: it finds an option that a release of Spork has not looked at.
// Add the option to the schema, the managed options, the refused options or
// the left-out options.
func TestEveryPrintedOptionIsSorted(t *testing.T) {
	for _, goos := range systems {
		t.Run(goos, func(t *testing.T) {
			index := sortingIndex(goos)
			for _, text := range []struct{ name, text string }{{"engine help", mainHelp(t)}, {"server help", serveHelp(t)}} {
				for _, name := range ParseHelp(text.text).Options {
					if _, ok := index[name]; !ok {
						t.Errorf("the option %q of the %s is in no class: sort it in sorting.go or schema.go", name, text.name)
					}
				}
			}
		})
	}
}

// systems are the values of runtime.GOOS that the sorting tells apart.
var systems = []string{"windows", "linux"}

func TestSortingsAreConsistent(t *testing.T) {
	for _, goos := range systems {
		t.Run(goos, func(t *testing.T) {
			seen := map[string]Class{}
			for _, s := range Sortings(goos) {
				if err := engine.CheckKey(s.Name); err != nil {
					t.Errorf("%q is not a plain option name", s.Name)
				}
				if other, dup := seen[s.Name]; dup {
					t.Errorf("%q is sorted twice: %s and %s", s.Name, other, s.Class)
				}
				seen[s.Name] = s.Class
				switch s.Class {
				case ClassRefused, ClassLeftOut:
					if strings.TrimSpace(s.Why) == "" {
						t.Errorf("%q is %s and has no reason", s.Name, s.Class)
					}
				case ClassSchema, ClassOff, ClassManaged:
					if s.Why != "" {
						t.Errorf("%q is %s and has a reason", s.Name, s.Class)
					}
				default:
					t.Errorf("%q has the class %q", s.Name, s.Class)
				}
			}
		})
	}
}

// TestIdleSleepIsForLinuxOnly checks that idle-sleep is a setting of the
// schema on Linux, and closed with its reason on every other system.
func TestIdleSleepIsForLinuxOnly(t *testing.T) {
	if got := sortingIndex("linux")["idle-sleep"]; got.Class != ClassSchema || got.Why != "" {
		t.Errorf("idle-sleep on linux = %+v, want a setting of the schema", got)
	}
	for _, goos := range []string{"windows", "darwin", ""} {
		got := sortingIndex(goos)["idle-sleep"]
		if got.Class != ClassLeftOut || strings.TrimSpace(got.Why) == "" {
			t.Errorf("idle-sleep on %q = %+v, want left out with a reason", goos, got)
		}
	}
}

// TestNoReasonNamesALaptop checks that no reason calls the system a laptop.
// Spork runs on a desktop too, so a reason that names a laptop is false there.
func TestNoReasonNamesALaptop(t *testing.T) {
	for _, goos := range systems {
		for _, s := range Sortings(goos) {
			if strings.Contains(strings.ToLower(s.Why), "laptop") {
				t.Errorf("%s on %s: the reason %q names a laptop", s.Name, goos, s.Why)
			}
		}
	}
}

// The options that the brief names are closed or managed in every spelling
// that the build prints, and that a later build is likely to print.
func TestDangerousOptionsAreNeverOpen(t *testing.T) {
	refused := []string{
		"config", "api-key", "web-host", "web-port", "mock-engine", "script", "tokenizer", "python", "engine-bin",
		"vision-exe", "image-dir", "image-url-host", "allowed-host", "cors-origin", "open", "totals-file",
		"help", "version", "list-flags",
	}
	managed := []string{"model", "alias", "host", "port", "api-key-file", "image-remote-only", "health-loading"}
	a := New(Options{})
	for _, name := range refused {
		if !slices.Contains(a.RefusedKeys(), name) {
			t.Errorf("RefusedKeys lacks %q", name)
		}
	}
	for _, name := range managed {
		if !slices.Contains(a.ManagedKeys(), name) {
			t.Errorf("ManagedKeys lacks %q", name)
		}
	}
	for _, st := range allSettings() {
		if slices.Contains(refused, st.Key) || slices.Contains(managed, st.Key) {
			t.Errorf("the schema offers %q", st.Key)
		}
		// A setting never takes a path.
		switch st.Key {
		case "model", "config", "totals-file":
			t.Errorf("the schema offers %q", st.Key)
		}
	}
	for _, goos := range systems {
		index := sortingIndex(goos)
		for name, s := range index {
			if s.Class.open() && slices.Contains(refused, name) {
				t.Errorf("%s: %q is open", goos, name)
			}
		}
		// The settings that park a model or take a path, and the on-demand
		// options, are left out on every system.
		for _, name := range []string{"model-cache-mib", "shared-expert-arena", "lazy", "idle-unload"} {
			if index[name].Class != ClassLeftOut {
				t.Errorf("%s: %q is %q, want left out", goos, name, index[name].Class)
			}
		}
	}
}

func TestManagedAndRefusedKeysAreFreshAndPlain(t *testing.T) {
	a := New(Options{})
	for _, list := range [][]string{a.ManagedKeys(), a.RefusedKeys()} {
		for _, key := range list {
			if err := engine.CheckKey(key); err != nil {
				t.Errorf("%q: %v", key, err)
			}
		}
		if len(list) > 0 {
			list[0] = "changed"
		}
	}
	if slices.Contains(a.ManagedKeys(), "changed") || slices.Contains(a.RefusedKeys(), "changed") {
		t.Error("a list is shared between callers")
	}
	for _, key := range a.ManagedKeys() {
		if slices.Contains(a.RefusedKeys(), key) {
			t.Errorf("%q is managed and refused", key)
		}
	}
}

func TestSchemaFollowsCapabilities(t *testing.T) {
	a := New(Options{})
	if got := a.Schema(engine.Capabilities{}); len(got.Settings) != 0 {
		t.Errorf("a build with no option has %d settings", len(got.Settings))
	}
	caps := capsOf(t)
	schema := a.Schema(caps)
	if len(schema.Settings) < 50 {
		t.Errorf("the schema holds %d settings for the recorded build", len(schema.Settings))
	}
	for _, st := range schema.Settings {
		if !caps.HasOption(st.Key) {
			t.Errorf("the schema offers %q, which the capabilities lack", st.Key)
		}
	}
	// A switch that is on by default is offered only with the option that
	// turns it off.
	without := engine.NewCapabilities(removeOne(caps.Options, "no-grammar"), nil, caps.APIs)
	if _, ok := a.Schema(without).Lookup("grammar"); ok {
		t.Error("the schema offers grammar although the build has no option that turns it off")
	}
	if st, ok := schema.Lookup("grammar"); !ok || st.Off != "no-grammar" {
		t.Errorf("grammar = %+v, want the switch with the off option no-grammar", st)
	}
	// The schema offers no Linux-only option and no path.
	for _, key := range []string{"idle-sleep", "model-cache-mib", "lazy", "idle-unload", "expert-profile", "shared-expert-arena"} {
		if _, ok := schema.Lookup(key); ok {
			t.Errorf("the schema offers %q", key)
		}
	}
	groups := map[engine.Group]int{}
	for _, st := range schema.Settings {
		groups[st.Group]++
	}
	if groups[engine.GroupSimple] < 5 || groups[engine.GroupAdvanced] < 20 {
		t.Errorf("groups = %v", groups)
	}
}

func removeOne(list []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == name })
}
