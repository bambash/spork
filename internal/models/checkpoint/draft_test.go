package checkpoint

import (
	"slices"
	"strings"
	"testing"
)

func TestDraftArchitecturesArePinned(t *testing.T) {
	if len(draftArchitectures) != 74 {
		t.Fatalf("%d draft architectures, want 74", len(draftArchitectures))
	}
	seen := map[string]bool{}
	for _, name := range draftArchitectures {
		if name == "" || strings.ContainsAny(name, " \t") {
			t.Errorf("draft architecture %q is empty or has a space", name)
		}
		if seen[name] {
			t.Errorf("draft architecture %q is listed twice", name)
		}
		seen[name] = true
	}
}

func TestIsDraft(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  bool
	}{
		{"one listed name", []string{"EagleLlamaForCausalLM"}, true},
		{"several listed names", []string{"EagleLlamaForCausalLM", "DFlashDraftModel"}, true},
		{"one listed and one not", []string{"EagleLlamaForCausalLM", "TernForCausalLM"}, false},
		{"a plain model", []string{"TernForCausalLM"}, false},
		{"an empty list", []string{}, false},
		{"a nil list", nil, false},
		{"another case", []string{"eaglellamaforcausallm"}, false},
		{"extra characters after the name", []string{"EagleLlamaForCausalLMX"}, false},
		{"extra characters before the name", []string{"XEagleLlamaForCausalLM"}, false},
		{"an empty name", []string{""}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDraft(tt.names); got != tt.want {
				t.Errorf("IsDraft(%q) = %v, want %v", tt.names, got, tt.want)
			}
		})
	}
}

// TestConfigMarksADraftList reads config.json text through the walk. The walk
// keeps only maxListLen names, so the mark must come from the elements it judges.
func TestConfigMarksADraftList(t *testing.T) {
	long := slices.Clone(draftArchitectures[:maxListLen+1])
	judged := slices.Clone(draftArchitectures[:maxListLen])
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"one listed name", `{"architectures": ["EagleLlamaForCausalLM"]}`, true},
		{"several listed names", `{"architectures": ["EagleLlamaForCausalLM", "DFlashDraftModel"]}`, true},
		{"one listed and one not", `{"architectures": ["EagleLlamaForCausalLM", "TernForCausalLM"]}`, false},
		{"a plain model", `{"architectures": ["TernForCausalLM"]}`, false},
		{"an empty list", `{"architectures": []}`, false},
		{"no list", `{"model_type": "eagle"}`, false},
		{"a null list", `{"architectures": null}`, false},
		{"a string, not a list", `{"architectures": "EagleLlamaForCausalLM"}`, false},
		{"a number in the list", `{"architectures": ["EagleLlamaForCausalLM", 7]}`, false},
		{"a null in the list", `{"architectures": ["EagleLlamaForCausalLM", null]}`, false},
		{"an object in the list", `{"architectures": ["EagleLlamaForCausalLM", {"name": "x"}]}`, false},
		{"another case", `{"architectures": ["eaglellamaforcausallm"]}`, false},
		{"extra characters", `{"architectures": ["EagleLlamaForCausalLMX"]}`, false},
		{"a name too long for the walk", `{"architectures": ["` + strings.Repeat("E", 300) + `"]}`, false},
		{"a draft name after the kept names", `{"architectures": ` + mustJSON(append(slices.Clone(draftArchitectures[:maxListLen]), "TernForCausalLM")) + `}`, false},
		{"the most names that the walk judges", `{"architectures": ` + mustJSON(judged) + `}`, true},
		{"more names than the walk judges", `{"architectures": ` + mustJSON(long) + `}`, false},
		{"the last of two members counts", `{"architectures": ["TernForCausalLM"], "architectures": ["EagleLlamaForCausalLM"]}`, true},
		{"a later member clears the list", `{"architectures": ["EagleLlamaForCausalLM"], "architectures": "EagleLlamaForCausalLM"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := readConfig(t, tt.text)
			if got := c.archElems > 0 && !c.archOther; got != tt.want {
				t.Errorf("draft = %v (elements %d, other %v), want %v", got, c.archElems, c.archOther, tt.want)
			}
		})
	}
}

func TestReadMarksADraftCheckpoint(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   bool
	}{
		{"a draft head", `{"architectures": ["EagleLlamaForCausalLM"], "model_type": "eagle"}`, true},
		{"a plain model", `{"architectures": ["TernForCausalLM"], "model_type": "tern"}`, false},
		{"a list with one name that is not a draft", `{"architectures": ["DFlashDraftModel", "TernForCausalLM"], "model_type": "tern"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := ternFolder()
			files["config.json"] = []byte(tt.config)
			info, err := Read(t.Context(), writeFolder(t, files))
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if info.Draft != tt.want {
				t.Errorf("Draft = %v with the architectures %q, want %v", info.Draft, info.Architectures, tt.want)
			}
		})
	}
}
