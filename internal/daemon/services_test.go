package daemon

import (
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
