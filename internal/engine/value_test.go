package engine

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestValueOf(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want Value
		ok   bool
	}{
		{"bool", true, Bool(true), true},
		{"text", "int8", String("int8"), true},
		{"int", 7, Int(7), true},
		{"negative int64", int64(-7), Int(-7), true},
		{"uint32", uint32(7), Int(7), true},
		{"uint64 that fits", uint64(7), Int(7), true},
		{"uint64 that does not fit", uint64(math.MaxUint64), Value{}, false},
		{"number with a fraction", 0.5, Float(0.5), true},
		{"whole float becomes an int", float64(8), Int(8), true},
		{"float32", float32(0.5), Float(0.5), true},
		{"JSON whole number", json.Number("1048576"), Int(1048576), true},
		{"JSON fraction", json.Number("0.25"), Float(0.25), true},
		{"JSON exponent", json.Number("1e3"), Int(1000), true},
		{"JSON number that is not one", json.Number("12x"), Value{}, false},
		{"a value", Int(3), Int(3), true},
		{"an unset value", Value{}, Value{}, false},
		{"list", []any{1, 2}, Value{}, false},
		{"table", map[string]any{"a": 1}, Value{}, false},
		{"nothing", nil, Value{}, false},
		{"date", time.Time{}, Value{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValueOf(tt.in)
			if (err == nil) != tt.ok {
				t.Fatalf("ValueOf(%v) error = %v, want ok = %v", tt.in, err, tt.ok)
			}
			if got != tt.want {
				t.Errorf("ValueOf(%v) = %#v, want %#v", tt.in, got, tt.want)
			}
			if err != nil && CodeOf(err) != CodeOptionValueInvalid {
				t.Errorf("code = %q, want %q", CodeOf(err), CodeOptionValueInvalid)
			}
		})
	}
}

func TestValueKindsAndAccessors(t *testing.T) {
	if k := (Value{}).Kind(); k != "" {
		t.Errorf("kind of an unset value = %q, want empty", k)
	}
	if !(Value{}).IsZero() || Int(0).IsZero() || Bool(false).IsZero() || String("").IsZero() {
		t.Error("IsZero must be true for the unset value only")
	}
	if b, ok := Bool(true).AsBool(); !ok || !b {
		t.Error("AsBool lost a true")
	}
	if _, ok := Int(1).AsBool(); ok {
		t.Error("AsBool accepted a number")
	}
	if i, ok := Int(42).AsInt(); !ok || i != 42 {
		t.Error("AsInt lost a whole number")
	}
	if _, ok := Float(0.5).AsInt(); ok {
		t.Error("AsInt accepted a fraction")
	}
	if f, ok := Int(42).AsFloat(); !ok || f != 42 {
		t.Error("AsFloat must accept a whole number")
	}
	if f, ok := Float(0.5).AsFloat(); !ok || f != 0.5 {
		t.Error("AsFloat lost a fraction")
	}
	if s, ok := String("x").AsString(); !ok || s != "x" {
		t.Error("AsString lost a text")
	}
	if Float(2).Kind() != KindInt || Float(2.5).Kind() != KindFloat {
		t.Error("a float with no fraction must be stored as a whole number")
	}
	if Float(math.Inf(1)).Kind() != KindFloat || Float(math.NaN()).Kind() != KindFloat {
		t.Error("a float that is not finite must stay a float, so the checks can refuse it")
	}
	if Int(3).Any() != int64(3) || (Value{}).Any() != nil {
		t.Error("Any returned the wrong Go value")
	}
}

func TestValueString(t *testing.T) {
	tests := []struct {
		v    Value
		want string
	}{
		{Bool(true), "true"},
		{Bool(false), "false"},
		{Int(-1), "-1"},
		{Int(1048576), "1048576"},
		{Float(0.1), "0.1"},
		{Float(1e21), "1000000000000000000000"},
		{Float(1e-7), "0.0000001"},
		{String("TRITON_ATTN"), "TRITON_ATTN"},
		{Value{}, ""},
	}
	for _, tt := range tests {
		if got := tt.v.String(); got != tt.want {
			t.Errorf("String() of %#v = %q, want %q", tt.v, got, tt.want)
		}
	}
}

func TestOptionsJSON(t *testing.T) {
	in := Options{"cpu-moe": Bool(true), "ctx-size": Int(4096), "temp": Float(0.5), "kv": String("int8")}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"cpu-moe":true,"ctx-size":4096,"kv":"int8","temp":0.5}`
	if string(data) != want {
		t.Errorf("JSON = %s, want %s", data, want)
	}
	var out Options
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	for key, v := range in {
		if out[key] != v {
			t.Errorf("after a round trip %q = %#v, want %#v", key, out[key], v)
		}
	}

	for _, nested := range []string{`{"a":[1,2]}`, `{"a":{"b":1}}`} {
		if err := json.Unmarshal([]byte(nested), &out); err == nil {
			t.Errorf("Unmarshal(%s) accepted a nested value", nested)
		}
	}
	var withNull Options
	if err := json.Unmarshal([]byte(`{"a":null}`), &withNull); err != nil {
		t.Fatal(err)
	}
	if !withNull["a"].IsZero() {
		t.Error("a JSON null must leave the value unset")
	}
	if _, err := json.Marshal(Float(math.NaN())); err == nil {
		t.Error("a number that is not finite has no JSON form")
	}
}

func TestOptionsFromRefusesNestedValues(t *testing.T) {
	_, err := OptionsFrom(map[string]any{
		"ctx-size": 4096,
		"table":    map[string]any{"port": 1},
		"list":     []any{"--port", "1"},
	})
	if err == nil {
		t.Fatal("OptionsFrom accepted nested values")
	}
	all := Errors(err)
	if len(all) != 2 {
		t.Fatalf("got %d errors, want one for each nested value: %v", len(all), err)
	}
	if all[0].Key != "list" || all[1].Key != "table" {
		t.Errorf("errors name %q and %q, want list and table in key order", all[0].Key, all[1].Key)
	}
	for _, e := range all {
		if e.Code != CodeOptionValueInvalid {
			t.Errorf("code = %q, want %q", e.Code, CodeOptionValueInvalid)
		}
	}
}

func TestOptionsFromKeepsScalars(t *testing.T) {
	got, err := OptionsFrom(map[string]any{"a": true, "b": int64(2), "c": 2.5, "d": "x", "e": json.Number("7")})
	if err != nil {
		t.Fatal(err)
	}
	want := Options{"a": Bool(true), "b": Int(2), "c": Float(2.5), "d": String("x"), "e": Int(7)}
	if len(got) != len(want) {
		t.Fatalf("got %d options, want %d", len(got), len(want))
	}
	for key, v := range want {
		if got[key] != v {
			t.Errorf("%q = %#v, want %#v", key, got[key], v)
		}
	}
	if keys := got.Keys(); len(keys) != 5 || keys[0] != "a" || keys[4] != "e" {
		t.Errorf("Keys() = %v, want the names in order", keys)
	}
}

func TestOptionsClone(t *testing.T) {
	var none Options
	clone := none.Clone()
	clone["a"] = Int(1)
	if len(none) != 0 {
		t.Error("the clone of nil options must be a new map")
	}
	orig := Options{"a": Int(1)}
	c := orig.Clone()
	c["a"] = Int(2)
	if orig["a"] != Int(1) {
		t.Error("a change to the clone reached the original")
	}
}
