package config

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSetParsesByTheTypeOfTheKey(t *testing.T) {
	tests := []struct {
		key   string
		value string
		// want is what Get gives afterwards.
		want string
	}{
		{"gateway.port", "9000", "9000"},
		{"gateway.port", " 9000 ", "9000"},
		{"gateway.port", "-1", "-1"},
		{"gateway.port", "0", "0"},
		{"gateway.lan", "true", "true"},
		{"gateway.lan", "false", "false"},
		{"gateway.lan", "True", "true"},
		{"gateway.lan", "FALSE", "false"},
		{"gateway.lan", "1", "true"},
		{"gateway.lan", "0", "false"},
		{"gateway.host", "0.0.0.0", "0.0.0.0"},
		{"gateway.host", "", ""},
		{"gateway.host", " not trimmed ", " not trimmed "},
		{"ui.theme", "true", "true"},
		{"models.dir", `D:\Pantry\My Models`, `D:\Pantry\My Models`},
		{"models.dir", "", ""},
		{"models.extra_dirs", "/srv/one", "/srv/one"},
		{"models.extra_dirs", "/srv/one\n/srv/two", "/srv/one\n/srv/two"},
		{"models.extra_dirs", "/srv/one\r\n/srv/two\r\n", "/srv/one\n/srv/two"},
		{"models.extra_dirs", "\n/srv/one\n\n/srv/two\n", "/srv/one\n/srv/two"},
		{"models.extra_dirs", "", ""},
		{"models.extra_dirs", "\n\r\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			cfg := Default()
			if err := Set(&cfg, tt.key, tt.value); err != nil {
				t.Fatalf("Set: %v", err)
			}
			got, err := Get(cfg, tt.key)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got != tt.want {
				t.Errorf("Get after Set(%q) = %q, want %q", tt.value, got, tt.want)
			}
			if cfg.Models.ExtraDirs == nil {
				t.Error("Set left a nil list")
			}
		})
	}
}

func TestSetStoresTypedValues(t *testing.T) {
	cfg := Default()
	for key, value := range map[string]string{
		"gateway.port":      "9000",
		"gateway.lan":       "true",
		"ui.theme":          "linen",
		"models.extra_dirs": "/srv/one\n/srv/two",
	} {
		if err := Set(&cfg, key, value); err != nil {
			t.Fatalf("Set(%s): %v", key, err)
		}
	}
	want := Default()
	want.Gateway.Port = 9000
	want.Gateway.LAN = true
	want.UI.Theme = ThemeLinen
	want.Models.ExtraDirs = []string{"/srv/one", "/srv/two"}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("config = %+v\nwant     %+v", cfg, want)
	}
}

func TestSetRefusesTextOfTheWrongType(t *testing.T) {
	tests := []struct {
		key   string
		value string
		// want is a part of the message.
		want string
	}{
		{"gateway.port", "abc", "whole number"},
		{"gateway.port", "", "whole number"},
		{"gateway.port", "9000.5", "whole number"},
		{"gateway.port", "9e3", "whole number"},
		{"gateway.port", "0x2328", "whole number"},
		{"gateway.port", "9000\n9001", "whole number"},
		{"gateway.port", "99999999999999999999999", "whole number"},
		{"gateway.lan", "yes", "true or false"},
		{"gateway.lan", "", "true or false"},
		{"gateway.lan", "2", "true or false"},
		{"gateway.host", "bad \xff byte", "UTF-8"},
		{"models.extra_dirs", "/srv/one\n/srv/\xc3\x28", "UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			cfg := everySettingChanged(t)
			before := everySettingChanged(t)
			err := Set(&cfg, tt.key, tt.value)
			var p Problem
			if !errors.As(err, &p) || p.Code != CodeInvalidValue {
				t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeInvalidValue)
			}
			if p.Key != tt.key {
				t.Errorf("Key = %q, want %q", p.Key, tt.key)
			}
			if !strings.Contains(p.Message, tt.key) || !strings.Contains(p.Message, tt.want) {
				t.Errorf("message %q does not name the key and say %q", p.Message, tt.want)
			}
			if !reflect.DeepEqual(cfg, before) {
				t.Errorf("the failed Set changed the config:\n%+v", cfg)
			}
		})
	}
}

// What Get gives, Set takes, for every key and with every value changed.
func TestSetTakesWhatGetGives(t *testing.T) {
	for _, source := range []Config{Default(), everySettingChanged(t)} {
		for _, key := range Keys() {
			value, err := Get(source, key)
			if err != nil {
				t.Fatalf("Get(%s): %v", key, err)
			}
			for _, start := range []Config{Default(), everySettingChanged(t)} {
				cfg := start
				if err := Set(&cfg, key, value); err != nil {
					t.Fatalf("Set(%s, %q): %v", key, value, err)
				}
				got, err := Get(cfg, key)
				if err != nil {
					t.Fatalf("Get(%s) after Set: %v", key, err)
				}
				if got != value {
					t.Errorf("%s: Set(%q) then Get = %q", key, value, got)
				}
				// No other key may change.
				for _, other := range Keys() {
					if other == key {
						continue
					}
					was, _ := Get(start, other)
					is, _ := Get(cfg, other)
					if was != is {
						t.Errorf("Set(%s) changed %s from %q to %q", key, other, was, is)
					}
				}
			}
		}
	}
}

// Set replaces a list; it must not write into the list of a config that the
// caller copied before.
func TestSetDoesNotShareAListWithACopy(t *testing.T) {
	cfg := Default()
	if err := Set(&cfg, "models.extra_dirs", "/srv/one\n/srv/two"); err != nil {
		t.Fatal(err)
	}
	snapshot := cfg
	if err := Set(&cfg, "models.extra_dirs", "/srv/three"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(snapshot.Models.ExtraDirs, []string{"/srv/one", "/srv/two"}) {
		t.Errorf("the copy changed to %q", snapshot.Models.ExtraDirs)
	}
}

func TestIsList(t *testing.T) {
	for _, key := range Keys() {
		if got, want := IsList(key), key == "models.extra_dirs" || key == "engines.dirs" || key == "gateway.on_demand_engines" || key == "network.addresses"; got != want {
			t.Errorf("IsList(%s) = %v, want %v", key, got, want)
		}
	}
	for _, key := range []string{"", "models", "models.extra", "nothing.here"} {
		if IsList(key) {
			t.Errorf("IsList(%q) = true for a key that is not a setting", key)
		}
	}
}

func TestNearKeys(t *testing.T) {
	tests := []struct {
		key  string
		want []string
	}{
		// A typing slip in the whole key.
		{"gatway.port", []string{"gateway.port"}},
		{"gateway.prot", []string{"gateway.port"}},
		{"Gateway.Port", []string{"gateway.port"}},
		{"gatewayport", []string{"gateway.port"}},
		{"engine.port_min", []string{"engines.port_min"}},
		{"power.lid-policy", []string{"power.lid_policy"}},
		{"ui.plainspeech", []string{"ui.plain_speech"}},
		// The section is right and the name starts the same way.
		{"gateway.lan_mode", []string{"gateway.lan"}},
		{"logs.max_size", []string{"logs.max_size_mb"}},
		{"power.lid", []string{"power.lid_policy"}},
		{"gateway.", []string{"gateway.host", "gateway.port", "gateway.lan", "gateway.load_on_demand", "gateway.on_demand_engines"}},
		// One key is one slip away and another is two away: only the first.
		{"engines.port_mim", []string{"engines.port_min"}},
		// Two keys are one slip away.
		{"engines.port_mix", []string{"engines.port_min", "engines.port_max"}},
		// The name is right and the section does not exist: every key with the name.
		{"listen.host", []string{"control.host", "gateway.host"}},
		{"ui.lid_policy", []string{"power.lid_policy"}},
		{".port", []string{"control.port", "gateway.port"}},
		// A name or a section without the other half.
		{"port", []string{"control.port", "gateway.port"}},
		{"theme", []string{"ui.theme"}},
		{"gateway", []string{"gateway.host", "gateway.port", "gateway.lan", "gateway.load_on_demand", "gateway.on_demand_engines"}},
		{"gatway", []string{"gateway.host", "gateway.port", "gateway.lan", "gateway.load_on_demand", "gateway.on_demand_engines"}},
		{"ui", []string{"ui.theme", "ui.plain_speech"}},
		{"log", []string{"logs.max_size_mb", "logs.max_files"}},
		// Only the section exists.
		{"ui.colour", []string{"ui.theme", "ui.plain_speech"}},
		{"history.size", []string{"history.enabled", "history.retention_days"}},
		// Nothing is close.
		{"", nil},
		{"x", nil},
		{"a.b", nil},
		{"secrets.token", nil},
		{"nothing", nil},
	}
	for _, tt := range tests {
		if got := nearKeys(tt.key); !slices.Equal(got, tt.want) {
			t.Errorf("nearKeys(%q) = %q, want %q", tt.key, got, tt.want)
		}
	}
	// A key that exists is its own and only neighbour.
	for _, key := range Keys() {
		if got := nearKeys(key); !slices.Equal(got, []string{key}) {
			t.Errorf("nearKeys(%q) = %q, want only the key", key, got)
		}
	}
}

func TestUnknownKey(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{"gatway.port", `There is no setting named "gatway.port". Did you mean gateway.port?`},
		{"port", `There is no setting named "port". Did you mean one of these: control.port, gateway.port?`},
		{"nothing", `There is no setting named "nothing". The settings are: ` + strings.Join(Keys(), ", ") + "."},
	}
	for _, tt := range tests {
		cfg := Default()
		_, getErr := Get(cfg, tt.key)
		setErr := Set(&cfg, tt.key, "1")
		for name, err := range map[string]error{"Get": getErr, "Set": setErr} {
			var p Problem
			if !errors.As(err, &p) || p.Code != CodeUnknownKey {
				t.Fatalf("%s(%q): error = %#v, want a Problem with the code %s", name, tt.key, err, CodeUnknownKey)
			}
			if p.Key != tt.key {
				t.Errorf("%s(%q): Key = %q, want the key that was asked for", name, tt.key, p.Key)
			}
			if p.Message != tt.want || err.Error() != tt.want {
				t.Errorf("%s(%q): message = %q\nwant %q", name, tt.key, p.Message, tt.want)
			}
		}
		if !reflect.DeepEqual(cfg, Default()) {
			t.Errorf("Set(%q) changed the config", tt.key)
		}
	}
}

func TestEditDistance(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"", "abc", 3},
		{"abc", "", 3},
		{"port", "port", 0},
		{"port", "prot", 1},
		{"port", "part", 1},
		{"port", "ports", 1},
		{"port", "ort", 1},
		{"gatway", "gateway", 1},
		{"kitten", "sitting", 3},
		{"ab", "ba", 1},
		{"abcd", "badc", 2},
		{"ca", "abc", 3},
	}
	for _, tt := range tests {
		if got := editDistance(tt.a, tt.b); got != tt.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
		if got := editDistance(tt.b, tt.a); got != tt.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", tt.b, tt.a, got, tt.want)
		}
	}
}
