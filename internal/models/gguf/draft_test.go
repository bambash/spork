package gguf

import (
	"strings"
	"testing"
)

func TestDraftArchitecturesArePinned(t *testing.T) {
	if len(draftArchitectures) != 2 {
		t.Fatalf("%d draft architectures, want 2", len(draftArchitectures))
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

func TestIsDraftArchitecture(t *testing.T) {
	tests := []struct {
		name string
		arch string
		want bool
	}{
		{"first draft head", "eagle3", true},
		{"second draft head", "dflash", true},
		{"a normal architecture", "tern", false},
		{"a name with a draft name as prefix", "eagle3x", false},
		{"a name with a draft name as suffix", "xdflash", false},
		{"a name with a draft name inside", "tern-eagle3-7b", false},
		{"another case", "EAGLE3", false},
		{"mixed case", "DFlash", false},
		{"a space after the name", "dflash ", false},
		{"a part of the name", "eagle", false},
		{"an empty name", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDraftArchitecture(tt.arch); got != tt.want {
				t.Errorf("IsDraftArchitecture(%q) = %v, want %v", tt.arch, got, tt.want)
			}
		})
	}
}

func TestParseMarksADraftHead(t *testing.T) {
	tests := []struct {
		name string
		typ  string // general.type; "-" leaves the key out
	}{
		{"a draft head with the type model", "model"},
		{"a draft head without a type", "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3).text("general.architecture", "eagle3").text("general.name", "Osprey Draft 0.5B")
			if tt.typ != "-" {
				f.text("general.type", tt.typ)
			}
			info, err := parseBytes(f.bytes(), "Osprey-Draft-0.5B-Q8_0.gguf")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !info.Draft {
				t.Errorf("Draft = false for the architecture %q", info.Architecture)
			}
			if info.Kind != KindModel {
				t.Errorf("Kind = %s, want model: the kind does not change in this slice", info.Kind)
			}
		})
	}
}

func TestParseKeepsAModelAModel(t *testing.T) {
	tests := []struct {
		name string
		arch string // "" leaves general.architecture out
		file string
	}{
		{"a normal architecture", "tern", "Tern-9B-Q4_K_M.gguf"},
		{"a name with a draft name in the file name", "tern", "Tern-9B-eagle3-Q8_0.gguf"},
		{"a name in another case", "Eagle3", "Tern-9B-Q8_0.gguf"},
		{"an empty architecture", "", "Tern-9B-Q8_0.gguf"},
		{"no architecture key", "", "Tern-9B-Q8_0.gguf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3)
			if tt.arch != "" {
				f.text("general.architecture", tt.arch)
			}
			info, err := parseBytes(f.bytes(), tt.file)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Draft {
				t.Errorf("Draft = true for the architecture %q", info.Architecture)
			}
		})
	}
}
