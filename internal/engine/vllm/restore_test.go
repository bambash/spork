package vllm

import (
	"slices"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// freshRead reads the recorded help text of the port once, as a start does.
func freshRead(t *testing.T) engine.Capabilities {
	t.Helper()
	a := New(Options{Runner: recordedRunner(t)})
	caps, err := a.Capabilities(t.Context(), testInstallation(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

func TestRestoreCapabilitiesGivesWhatAFreshReadGives(t *testing.T) {
	fresh := freshRead(t)
	// The saved lists are in another order, with a repeat, and with wrong
	// features and APIs. The restore must give the fresh read anyway.
	saved := engine.Capabilities{
		Options:  append(slices.Clone(fresh.Options), fresh.Options[0]),
		Features: []string{"not-a-feature"},
		APIs:     []engine.API{"not.an.api"},
	}
	slices.Reverse(saved.Options)

	a := New(Options{})
	got, ok := a.RestoreCapabilities(saved)
	if !ok {
		t.Fatal("RestoreCapabilities refused the options of a read")
	}
	if !slices.Equal(got.Options, fresh.Options) || !slices.Equal(got.Features, fresh.Features) || !slices.Equal(got.APIs, fresh.APIs) {
		t.Errorf("restored = %+v, want the fresh read %+v", got, fresh)
	}
}

func TestRestoreCapabilitiesRefusesAClosedName(t *testing.T) {
	a := New(Options{})
	if cl, known := a.classes.classOf(HelpOption{Long: []string{"enable-lora"}}); !known || cl == classSchema || cl == classFree {
		t.Fatalf("enable-lora is offered (class %q, known %v): the test needs a closed option", cl, known)
	}
	saved := engine.NewCapabilities([]string{"max-model-len", "enable-lora"}, nil, nil)
	if _, ok := a.RestoreCapabilities(saved); ok {
		t.Error("a closed option name was restored")
	}
}

func TestRestoreCapabilitiesRefusesAShortenedRefusedName(t *testing.T) {
	a := New(Options{})
	saved := engine.NewCapabilities([]string{"max-model-len", "trust-remote-cod"}, nil, nil)
	if _, ok := a.RestoreCapabilities(saved); ok {
		t.Error("a shortened name was restored")
	}
}

func TestRestoreCapabilitiesRefusesAnEmptyList(t *testing.T) {
	a := New(Options{})
	if _, ok := a.RestoreCapabilities(engine.Capabilities{}); ok {
		t.Error("an empty list was restored")
	}
}

func TestRestoreCapabilitiesKeepsTheNegatedSpellingOfAFreeOption(t *testing.T) {
	a := New(Options{})
	saved := engine.NewCapabilities([]string{"max-model-len", "no-enable-prefix-caching"}, nil, nil)
	if _, ok := a.RestoreCapabilities(saved); !ok {
		t.Error("the negated spelling of a setting was refused")
	}
}
