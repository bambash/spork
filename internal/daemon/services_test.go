package daemon

import (
	"math"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestBenchTargetOfKeepsTheLoadTime checks that the target of a run copies
// the load time of the instance, so the saved run keeps it.
func TestBenchTargetOfKeepsTheLoadTime(t *testing.T) {
	load := 12.5
	in := apitypes.Instance{
		ID: "i-test0001", Model: "demo-chat", ModelName: "Demo Chat 1B", ServedName: "demo-chat",
		Engine: "fake", EngineName: "Fake engine", ContextLength: 8192,
		Settings: map[string]any{"context": 8192}, LoadSeconds: &load,
	}
	got := benchTargetOf(in, "0.0.1-test")
	if got.LoadSeconds == nil || *got.LoadSeconds != 12.5 {
		t.Fatalf("LoadSeconds = %v, want 12.5", got.LoadSeconds)
	}
	if got.LoadSeconds == in.LoadSeconds {
		t.Error("LoadSeconds shares the pointer of the instance, want a copy")
	}
	if got.InstanceID != "i-test0001" || got.EngineVersion != "0.0.1-test" || got.ContextLength != 8192 {
		t.Errorf("target = %+v, want the instance and the engine version", got)
	}
	if got.LaunchSettings["context"] != 8192 {
		t.Errorf("LaunchSettings = %v, want the context", got.LaunchSettings)
	}
}

// TestBenchTargetOfWithoutALoadTime checks that an instance without a load
// time gives a target without one.
func TestBenchTargetOfWithoutALoadTime(t *testing.T) {
	got := benchTargetOf(apitypes.Instance{ID: "i-test0001"}, "")
	if got.LoadSeconds != nil {
		t.Errorf("LoadSeconds = %v, want nil", *got.LoadSeconds)
	}
}

// TestBenchTargetOfDropsAnUnusableLoadTime checks that a load time that is not
// a real duration is not stored with the run. A zero load time is usable.
func TestBenchTargetOfDropsAnUnusableLoadTime(t *testing.T) {
	tests := []struct {
		name string
		v    float64
		want bool
	}{
		{name: "a negative value", v: -5, want: false},
		{name: "NaN", v: math.NaN(), want: false},
		{name: "positive infinity", v: math.Inf(1), want: false},
		{name: "negative infinity", v: math.Inf(-1), want: false},
		{name: "zero", v: 0, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.v
			got := benchTargetOf(apitypes.Instance{ID: "i-test0001", LoadSeconds: &v}, "")
			if kept := got.LoadSeconds != nil; kept != tt.want {
				t.Errorf("kept the load time = %v, want %v (value %v)", kept, tt.want, tt.v)
			}
		})
	}
}
