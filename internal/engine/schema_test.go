package engine

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func testSchema() Schema {
	return Schema{Settings: []Setting{
		{Key: "ctx-size", Type: TypeInt, Group: GroupSimple, Help: "How much text the model reads at once.", Default: Int(8192), Min: Known(256.0), Max: Known(1048576.0), Unit: "tokens"},
		{Key: "temp", Type: TypeFloat, Group: GroupAdvanced, Min: Known(0.0), Max: Known(2.0)},
		{Key: "flash-attn", Type: TypeBool, Group: GroupAdvanced, Default: Bool(false)},
		{Key: "mmap", Type: TypeBool, Group: GroupAdvanced, Help: "Map the model file into memory.", Default: Bool(true), Off: "no-mmap"},
		{Key: "warmup", Type: TypeBool, Group: GroupAdvanced, Default: Bool(true)},
		{Key: "jinja", Type: TypeBool, Group: GroupAdvanced},
		{Key: "alias", Type: TypeString, Group: GroupAdvanced},
		{Key: "kv-dtype", Type: TypeChoice, Group: GroupAdvanced, Choices: []string{"int8", "bf16"}, Default: String("bf16")},
	}}
}

func TestSchemaLookupKeysDefaults(t *testing.T) {
	s := testSchema()
	if st, ok := s.Lookup("temp"); !ok || st.Type != TypeFloat {
		t.Errorf("Lookup(temp) = %+v, %v", st, ok)
	}
	if _, ok := s.Lookup("port"); ok {
		t.Error("Lookup found a key that is not in the schema")
	}
	if got := strings.Join(s.Keys(), ","); got != "ctx-size,temp,flash-attn,mmap,warmup,jinja,alias,kv-dtype" {
		t.Errorf("Keys() = %s, want the order of the schema", got)
	}
	defaults := s.Defaults()
	if len(defaults) != 5 || defaults["ctx-size"] != Int(8192) || defaults["flash-attn"] != Bool(false) ||
		defaults["mmap"] != Bool(true) || defaults["warmup"] != Bool(true) || defaults["kv-dtype"] != String("bf16") {
		t.Errorf("Defaults() = %v, want the five settings with a default", defaults)
	}
}

func TestSettingCheck(t *testing.T) {
	s := testSchema()
	tests := []struct {
		name string
		key  string
		v    Value
		want string // part of the message, or empty when the value fits
	}{
		{"int in range", "ctx-size", Int(4096), ""},
		{"int at the low end", "ctx-size", Int(256), ""},
		{"int at the high end", "ctx-size", Int(1048576), ""},
		{"int below the range", "ctx-size", Int(255), "must be at least 256 tokens"},
		{"int above the range", "ctx-size", Int(1048577), "must be at most 1048576 tokens"},
		{"fraction for an int", "ctx-size", Float(4096.5), "must be a whole number"},
		{"text for an int", "ctx-size", String("4096"), "must be a whole number"},
		{"float in range", "temp", Float(0.7), ""},
		{"whole number for a float", "temp", Int(1), ""},
		{"float above the range", "temp", Float(2.5), "must be at most 2"},
		{"float below the range", "temp", Float(-0.1), "must be at least 0"},
		{"float that is not a number", "temp", Float(math.NaN()), "must be a finite number"},
		{"float without end", "temp", Float(math.Inf(1)), "must be a finite number"},
		{"text for a float", "temp", String("hot"), "must be a number"},
		{"switch", "flash-attn", Bool(true), ""},
		{"number for a switch", "flash-attn", Int(1), "must be true or false"},
		{"text for a switch", "flash-attn", String("false"), "must be true or false"},
		{"switch that is off by default, off", "flash-attn", Bool(false), ""},
		{"switch with no default, off", "jinja", Bool(false), ""},
		{"switch with an option that turns it off, off", "mmap", Bool(false), ""},
		{"switch with an option that turns it off, on", "mmap", Bool(true), ""},
		{"switch that is on by default, on", "warmup", Bool(true), ""},
		{"switch that is on by default and cannot be turned off, off", "warmup", Bool(false), "cannot be false"},
		{"text", "alias", String("mirepoix"), ""},
		{"number for a text", "alias", Int(9), "must be text"},
		{"choice", "kv-dtype", String("int8"), ""},
		{"text that is no choice", "kv-dtype", String("fp8"), "must be one of: int8, bf16"},
		{"number for a choice", "kv-dtype", Int(8), "must be one of: int8, bf16"},
		{"unset value", "ctx-size", Value{}, "must be a whole number"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, _ := s.Lookup(tt.key)
			err := st.Check(tt.v)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Check(%v) = %v, want no error", tt.v, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Check(%v) accepted the value", tt.v)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("message = %q, want it to hold %q", err.Error(), tt.want)
			}
			if all := Errors(err); len(all) != 1 || all[0].Code != CodeOptionValueInvalid || all[0].Key != tt.key {
				t.Errorf("error = %+v, want the code %q for %q", all, CodeOptionValueInvalid, tt.key)
			}
		})
	}
}

func TestSettingCheckUnknownType(t *testing.T) {
	err := Setting{Key: "odd", Type: "list"}.Check(String("x"))
	if CodeOf(err) != CodeOptionValueInvalid {
		t.Errorf("a setting with an unknown type must refuse every value, got %v", err)
	}
}

func TestSchemaValidateReportsEveryProblem(t *testing.T) {
	err := testSchema().Validate(Options{
		"ctx-size": Int(16),
		"temp":     Float(0.5),
		"threads":  Int(8),
		"kv-dtype": String("fp8"),
	})
	all := Errors(err)
	if len(all) != 3 {
		t.Fatalf("got %d errors, want 3: %v", len(all), err)
	}
	want := []struct {
		key  string
		code Code
	}{
		{"ctx-size", CodeOptionValueInvalid},
		{"kv-dtype", CodeOptionValueInvalid},
		{"threads", CodeOptionUnknown},
	}
	for i, w := range want {
		if all[i].Key != w.key || all[i].Code != w.code {
			t.Errorf("error %d = %q %q, want %q %q", i, all[i].Key, all[i].Code, w.key, w.code)
		}
	}
	if err := testSchema().Validate(Options{"ctx-size": Int(4096)}); err != nil {
		t.Errorf("valid options gave %v", err)
	}
	if err := testSchema().Validate(nil); err != nil {
		t.Errorf("no options gave %v", err)
	}
}

func TestSettingJSON(t *testing.T) {
	st, _ := testSchema().Lookup("ctx-size")
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"key":"ctx-size","type":"int","group":"simple","help":"How much text the model reads at once.","default":8192,"min":256,"max":1048576,"unit":"tokens"}`
	if string(data) != want {
		t.Errorf("JSON = %s\nwant   %s", data, want)
	}

	// A setting with no default and no limits leaves them out.
	data, err = json.Marshal(Setting{Key: "alias", Type: TypeString, Group: GroupAdvanced, Help: "The served name."})
	if err != nil {
		t.Fatal(err)
	}
	const wantBare = `{"key":"alias","type":"string","group":"advanced","help":"The served name."}`
	if string(data) != wantBare {
		t.Errorf("JSON = %s\nwant   %s", data, wantBare)
	}

	// A switch names the option that turns it off.
	st, _ = testSchema().Lookup("mmap")
	data, err = json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	const wantSwitch = `{"key":"mmap","type":"bool","group":"advanced","help":"Map the model file into memory.","default":true,"off":"no-mmap"}`
	if string(data) != wantSwitch {
		t.Errorf("JSON = %s\nwant   %s", data, wantSwitch)
	}
	var backSwitch Setting
	if err := json.Unmarshal(data, &backSwitch); err != nil {
		t.Fatal(err)
	}
	if backSwitch.Off != "no-mmap" || backSwitch.Default != Bool(true) {
		t.Errorf("after a round trip the switch is %+v", backSwitch)
	}

	var back Setting
	if err := json.Unmarshal([]byte(want), &back); err != nil {
		t.Fatal(err)
	}
	if back.Default != Int(8192) || back.Min.Or(0) != 256 || back.Max.Or(0) != 1048576 || back.Unit != "tokens" {
		t.Errorf("after a round trip the setting is %+v", back)
	}
}
