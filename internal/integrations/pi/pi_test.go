package pi

import (
	"reflect"
	"testing"
)

func TestArgs(t *testing.T) {
	want := []string{"--provider", "spork", "--model", "example-model-7b"}
	if got := Args("example-model-7b"); !reflect.DeepEqual(got, want) {
		t.Errorf("Args = %q, want %q", got, want)
	}
}

func TestManual(t *testing.T) {
	none := func(string) string { return "" }
	if got := Manual("", none); got != "" {
		t.Errorf("Manual without %s = %q, want empty", DirVar, got)
	}
	set := func(name string) func(string) string {
		return func(k string) string {
			if k == name {
				return "example-dir"
			}
			return ""
		}
	}
	if got := Manual("", set(DirVar)); got == "" {
		t.Errorf("Manual with %s = empty, want the reason", DirVar)
	}
}

func TestKeyRef(t *testing.T) {
	if KeyRef != "$SPORK_API_KEY" {
		t.Errorf("KeyRef = %q, want $SPORK_API_KEY", KeyRef)
	}
}
