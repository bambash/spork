package engine

import (
	"encoding/json"
	"testing"
)

func TestOptZeroIsUnknown(t *testing.T) {
	var o Opt[int64]
	if o.IsKnown() {
		t.Error("the zero Opt must be unknown")
	}
	if v, ok := o.Get(); ok || v != 0 {
		t.Errorf("Get() = %d, %v, want unknown", v, ok)
	}
	if o.Or(7) != 7 {
		t.Error("Or must give the fallback for an unknown value")
	}
	if o.String() != "unknown" {
		t.Errorf("String() = %q, want unknown", o.String())
	}
}

func TestOptKnownZeroIsNotUnknown(t *testing.T) {
	o := Known(int64(0))
	if !o.IsKnown() {
		t.Fatal("a known zero must be known")
	}
	if v, ok := o.Get(); !ok || v != 0 {
		t.Errorf("Get() = %d, %v, want a known 0", v, ok)
	}
	if o.Or(7) != 0 {
		t.Error("Or must give the value when it is known")
	}
	if o.String() != "0" {
		t.Errorf("String() = %q, want 0", o.String())
	}
}

func TestOptJSON(t *testing.T) {
	type page struct {
		Running Opt[int64]   `json:"running,omitzero"`
		Speed   Opt[float64] `json:"speed,omitzero"`
		Always  Opt[int64]   `json:"always"`
	}
	data, err := json.Marshal(page{Running: Known(int64(0))})
	if err != nil {
		t.Fatal(err)
	}
	// A known zero is written. An unknown value is left out with omitzero and
	// is null without it.
	const want = `{"running":0,"always":null}`
	if string(data) != want {
		t.Errorf("JSON = %s, want %s", data, want)
	}

	var back page
	if err := json.Unmarshal([]byte(`{"running":3,"speed":41.5,"always":null}`), &back); err != nil {
		t.Fatal(err)
	}
	if v, ok := back.Running.Get(); !ok || v != 3 {
		t.Errorf("running = %d, %v, want 3", v, ok)
	}
	if v, ok := back.Speed.Get(); !ok || v != 41.5 {
		t.Errorf("speed = %v, %v, want 41.5", v, ok)
	}
	if back.Always.IsKnown() {
		t.Error("a JSON null must read as unknown")
	}

	back.Running = Known(int64(9))
	if err := json.Unmarshal([]byte(`{"running":null}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.Running.IsKnown() {
		t.Error("a JSON null must replace a known value with unknown")
	}
	if err := json.Unmarshal([]byte(`{"running":"many"}`), &back); err == nil {
		t.Error("a value of the wrong type must be an error")
	}
}
