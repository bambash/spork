package prep

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/engine/basalt"
)

var recipeIDRule = regexp.MustCompile(`^[a-z0-9-]+$`)

func TestRecipesAreValid(t *testing.T) {
	seen := map[string]bool{}
	dir := t.TempDir()
	for _, r := range Recipes() {
		if !recipeIDRule.MatchString(r.ID) {
			t.Errorf("recipe ID %q does not match %s", r.ID, recipeIDRule)
		}
		if seen[r.ID] {
			t.Errorf("recipe ID %q is not unique", r.ID)
		}
		seen[r.ID] = true
		if r.Source != SourceGGUF && r.Source != SourceCheckpoint {
			t.Errorf("recipe %s has the source %q", r.ID, r.Source)
		}
		if len(r.Architectures) == 0 || len(r.EngineVersions) == 0 {
			t.Errorf("recipe %s has no architecture or no engine version", r.ID)
		}
		for _, v := range r.EngineVersions {
			if !basalt.ValidVersion(v) {
				t.Errorf("recipe %s has the engine version %q, which is not valid", r.ID, v)
			}
		}
		for _, note := range []string{"FN-40", "FN-41", "FN-72"} {
			if !slices.Contains(r.FieldNotes, note) {
				t.Errorf("recipe %s does not name %s", r.ID, note)
			}
		}
		if r.MinFreeRAM <= 0 || r.SizeFactor <= 0 {
			t.Errorf("recipe %s has no RAM floor or no size factor", r.ID)
		}
		if r.Measured {
			t.Errorf("recipe %s is marked measured, but no run has proven it", r.ID)
		}
		src := Source{Kind: r.Source, Path: filepath.Join(dir, "model"), Architecture: r.Architectures[0]}
		if r.Source == SourceGGUF {
			src.Path = filepath.Join(dir, "Example-7B.gguf")
		}
		if _, err := BuildArgs(r, Inputs{Source: src, Out: filepath.Join(dir, "out.basalt"), Name: "example"}); err != nil {
			t.Errorf("recipe %s builds refused arguments: %v", r.ID, err)
		}
	}
}

func TestForSource(t *testing.T) {
	tests := []struct {
		name    string
		src     Source
		version string
		want    []string
	}{
		{"gguf deepseek41 at 0.10.0", Source{Kind: SourceGGUF, Architecture: "deepseek41"}, "0.10.0", []string{"gguf-deepseek41"}},
		{"gguf llama", Source{Kind: SourceGGUF, Architecture: "llama"}, "0.10.0", nil},
		{"checkpoint deepseek_v41", Source{Kind: SourceCheckpoint, Architecture: "deepseek_v41"}, "0.10.0", []string{"checkpoint-deepseek41"}},
		{"checkpoint qwen4_moe", Source{Kind: SourceCheckpoint, Architecture: "qwen4_moe"}, "0.10.0", []string{"checkpoint-qwen4moe"}},
		{"gguf deepseek41 at 0.9.0", Source{Kind: SourceGGUF, Architecture: "deepseek41"}, "0.9.0", nil},
		{"checkpoint with a GGUF architecture", Source{Kind: SourceCheckpoint, Architecture: "deepseek41"}, "0.10.0", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, r := range ForSource(tt.src, tt.version) {
				got = append(got, r.ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("ForSource = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRecipesReturnsACopy(t *testing.T) {
	first := Recipes()
	first[0].ID = "changed"
	first[0].Architectures[0] = "changed"
	first[0].FieldNotes[0] = "changed"
	second := Recipes()
	if second[0].ID != "gguf-deepseek41" || second[0].Architectures[0] != "deepseek41" || second[0].FieldNotes[0] != "FN-40" {
		t.Errorf("a change to the result changed the table: %+v", second[0])
	}
	r, ok := RecipeByID("gguf-deepseek41")
	if !ok {
		t.Fatal("RecipeByID did not find the recipe")
	}
	r.Architectures[0] = "changed"
	if again, _ := RecipeByID("gguf-deepseek41"); again.Architectures[0] != "deepseek41" {
		t.Errorf("a change to a RecipeByID result changed the table")
	}
}
