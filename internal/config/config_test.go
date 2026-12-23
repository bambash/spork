package config

import (
	"reflect"
	"regexp"
	"testing"
)

// documented holds every setting with its default, as the design gives them.
// A list is written as Get writes it: one entry on each line.
func documented() [][2]string {
	return [][2]string{
		{"control.host", "127.0.0.1"},
		{"control.port", "8765"},
		{"control.lan", "false"},
		{"gateway.host", "127.0.0.1"},
		{"gateway.port", "7775"},
		{"gateway.lan", "false"},
		{"gateway.load_on_demand", "true"},
		{"gateway.on_demand_engines", "basalt"},
		{"network.addresses", ""},
		{"models.dir", ""},
		{"models.extra_dirs", ""},
		{"engines.port_min", "7781"},
		{"engines.port_max", "7799"},
		{"engines.dirs", ""},
		{"engines.cublas_dir", ""},
		{"engines.repos.basalt.repo", ""},
		{"engines.repos.basalt.accepted", ""},
		{"engines.repos.llamacpp.repo", ""},
		{"engines.repos.llamacpp.accepted", ""},
		{"engines.repos.vllm.repo", ""},
		{"engines.repos.vllm.accepted", ""},
		{"updates.check", "true"},
		{"power.sleep_guard", "true"},
		{"power.throttle_guard", "true"},
		{"power.lid_policy", "warn"},
		{"ui.theme", "system"},
		{"ui.plain_speech", "false"},
		{"logs.max_size_mb", "10"},
		{"logs.max_files", "5"},
		{"history.enabled", "true"},
		{"history.retention_days", "400"},
		{"chat.keep_history", "true"},
	}
}

func TestDefaultsAreTheDocumentedOnes(t *testing.T) {
	want := documented()
	keys := Keys()
	if len(keys) != len(want) {
		t.Fatalf("Keys() has %d keys, want %d: %q", len(keys), len(want), keys)
	}
	def := Default()
	for i, kv := range want {
		if keys[i] != kv[0] {
			t.Errorf("key %d = %q, want %q", i, keys[i], kv[0])
			continue
		}
		got, err := Get(def, kv[0])
		if err != nil {
			t.Errorf("Get(%s): %v", kv[0], err)
			continue
		}
		if got != kv[1] {
			t.Errorf("default of %s = %q, want %q", kv[0], got, kv[1])
		}
	}
}

func TestDefaultIsValidOnEverySystem(t *testing.T) {
	for _, goos := range []string{"windows", "linux", "darwin"} {
		if problems := Default().validate(goos); len(problems) != 0 {
			t.Errorf("the defaults have problems on %s: %+v", goos, problems)
		}
	}
	if problems := Default().Validate(); problems != nil {
		t.Errorf("Validate() of the defaults = %+v, want nil", problems)
	}
}

// Nothing in the defaults may belong to one machine: no folder, no drive.
func TestDefaultNamesNoFolder(t *testing.T) {
	def := Default()
	if def.Models.Dir != "" {
		t.Errorf("default models.dir = %q, want it empty until the user chooses", def.Models.Dir)
	}
	if def.Models.ExtraDirs == nil || len(def.Models.ExtraDirs) != 0 {
		t.Errorf("default models.extra_dirs = %#v, want an empty list that is not nil", def.Models.ExtraDirs)
	}
	if def.Engines.Dirs == nil || len(def.Engines.Dirs) != 0 {
		t.Errorf("default engines.dirs = %#v, want an empty list that is not nil", def.Engines.Dirs)
	}
}

func TestDefaultReturnsItsOwnLists(t *testing.T) {
	first := Default()
	first.Models.ExtraDirs = append(first.Models.ExtraDirs, "changed")
	first.Engines.Dirs = append(first.Engines.Dirs, "changed")
	if second := Default(); len(second.Models.ExtraDirs) != 0 {
		t.Errorf("a change to one Default() shows in the next: %q", second.Models.ExtraDirs)
	}
	if second := Default(); len(second.Engines.Dirs) != 0 {
		t.Errorf("a change to one Default() shows in the next: engines.dirs %q", second.Engines.Dirs)
	}
}

// The file writer puts the tags in the file without quotes, and the JSON
// form must use the names of the file.
func TestTagsAreBareKeysAndTheSameInJSON(t *testing.T) {
	bare := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	root := reflect.TypeFor[Config]()
	for i := range root.NumField() {
		section := root.Field(i)
		check := func(f reflect.StructField) {
			name := f.Tag.Get("toml")
			if !bare.MatchString(name) {
				t.Errorf("the field %s has the toml tag %q, want a bare lower-case key", f.Name, name)
			}
			if jsonName := f.Tag.Get("json"); jsonName != name {
				t.Errorf("the field %s has the json tag %q and the toml tag %q, want them equal", f.Name, jsonName, name)
			}
		}
		check(section)
		if section.Type.Kind() != reflect.Struct {
			t.Errorf("%s is a %s, want a section struct", section.Name, section.Type.Kind())
			continue
		}
		for j := range section.Type.NumField() {
			check(section.Type.Field(j))
		}
	}
}

// Every field has a type that Get, Set and the file writer handle. A field
// of another type makes them panic, and this test is where that shows.
func TestEverySettingHasASupportedType(t *testing.T) {
	cfg := Default()
	for _, s := range settings(&cfg) {
		_ = s.text()
		_ = s.toml()
		_ = s.wants()
		if err := s.parse(s.text()); err != nil {
			t.Errorf("%s does not take its own default: %v", s.key, err)
		}
	}
}
