package fleet

import "testing"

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
