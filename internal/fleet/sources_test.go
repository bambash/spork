package fleet

import (
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestModelKindZeroValueIsAModel(t *testing.T) {
	var e ModelEntry
	if e.Kind.IsDraft() {
		t.Errorf("the zero ModelEntry has kind %q, which is a draft", e.Kind)
	}
	if e.Kind != "" {
		t.Errorf("the zero ModelEntry has kind %q, want the zero value", e.Kind)
	}
}

func TestModelKindIsDraft(t *testing.T) {
	tests := []struct {
		name string
		kind ModelKind
		want bool
	}{
		{"zero value", "", false},
		{"model", KindModel, false},
		{"draft", KindDraft, true},
		{"other text", "Draft", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kind.IsDraft(); got != tt.want {
				t.Errorf("ModelKind(%q).IsDraft() = %v, want %v", tt.kind, got, tt.want)
			}
		})
	}
}

func TestModelKindIsOther(t *testing.T) {
	tests := []struct {
		name string
		kind ModelKind
		want bool
	}{
		{"zero value", "", false},
		{"model", KindModel, false},
		{"draft", KindDraft, false},
		{"other", KindOther, true},
		{"other text", "Other", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kind.IsOther(); got != tt.want {
				t.Errorf("ModelKind(%q).IsOther() = %v, want %v", tt.kind, got, tt.want)
			}
		})
	}
}

func TestNewStaticModelsTakesNoEngineOnlyForTheKindOther(t *testing.T) {
	if _, err := NewStaticModels([]ModelEntry{{Ref: engine.ModelRef{ID: "gguf-a-1"}, Kind: KindOther}}); err != nil {
		t.Errorf("a file of the kind other with no engine: %v", err)
	}
	if _, err := NewStaticModels([]ModelEntry{{Ref: engine.ModelRef{ID: "gguf-a-1"}, Kind: KindModel}}); err == nil {
		t.Error("a model with no engine was accepted")
	}
	if _, err := NewStaticModels([]ModelEntry{{Ref: engine.ModelRef{ID: "gguf-a-1"}}}); err == nil {
		t.Error("a zero-kind model with no engine was accepted")
	}
}
