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
		if len(r.GGUFArchitectures) > 0 && (r.Source != SourceCheckpoint || r.Config.Quant == QuantAny) {
			t.Errorf("recipe %s names GGUF architectures, but it is not a checkpoint recipe with a quantization", r.ID)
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
		{"checkpoint qwen3_5", Source{Kind: SourceCheckpoint, Architecture: "qwen3_5"}, "0.10.0", []string{"checkpoint-qwen35"}},
		{"checkpoint qwen3_5_text", Source{Kind: SourceCheckpoint, Architecture: "qwen3_5_text"}, "0.10.0", []string{"checkpoint-qwen35"}},
		{"checkpoint qwen3_5_moe", Source{Kind: SourceCheckpoint, Architecture: "qwen3_5_moe"}, "0.10.0", nil},
		{"gguf qwen35 at 0.10.0", Source{Kind: SourceGGUF, Architecture: "qwen35"}, "0.10.0", []string{"checkpoint-qwen35"}},
		{"gguf qwen35 at 0.9.0", Source{Kind: SourceGGUF, Architecture: "qwen35"}, "0.9.0", nil},
		{"checkpoint muse_glimmer", Source{Kind: SourceCheckpoint, Architecture: "muse_glimmer"}, "0.10.0", []string{"checkpoint-museglimmer"}},
		{"checkpoint muse_glimmer_text", Source{Kind: SourceCheckpoint, Architecture: "muse_glimmer_text"}, "0.10.0", nil},
		{"gguf muse_glimmer", Source{Kind: SourceGGUF, Architecture: "muse_glimmer"}, "0.10.0", nil},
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

// TestRecipeSizeFactors pins the measured factor of the Qwen3.5 recipe. The other
// recipes keep the estimate.
func TestRecipeSizeFactors(t *testing.T) {
	if got := mustRecipe(t, "checkpoint-qwen35").SizeFactor; got != 0.985 {
		t.Errorf("checkpoint-qwen35 SizeFactor = %v, want 0.985", got)
	}
	for _, r := range Recipes() {
		if r.ID != "checkpoint-qwen35" && r.SizeFactor != sizeFactor {
			t.Errorf("recipe %s SizeFactor = %v, want the estimate %v", r.ID, r.SizeFactor, sizeFactor)
		}
	}
}

// TestRecipeFamilyRowsReturnACopy checks that a change to the rows of the families
// does not change the table: the maps and the slices of the rules are copies.
func TestRecipeFamilyRowsReturnACopy(t *testing.T) {
	first := mustRecipe(t, "checkpoint-qwen35")
	first.Config.TextInts["linear_num_value_heads"] = 32
	first.Config.TextAbsent[0] = "changed"
	first.GGUFArchitectures[0] = "changed"
	second := mustRecipe(t, "checkpoint-qwen35")
	if second.Config.TextInts["linear_num_value_heads"] != 48 || second.Config.TextAbsent[0] != "num_experts" || second.GGUFArchitectures[0] != "qwen35" {
		t.Errorf("a change to the result changed the table: %+v", second.Config)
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

	// The Qwen3.5 row holds a map and two slices that a caller may change.
	q, ok := RecipeByID("checkpoint-qwen35")
	if !ok {
		t.Fatal("RecipeByID did not find checkpoint-qwen35")
	}
	q.Config.TextInts["linear_num_value_heads"] = 32
	q.Config.TextAbsent[0] = "changed"
	q.GGUFArchitectures[0] = "changed"
	if again, _ := RecipeByID("checkpoint-qwen35"); again.Config.TextInts["linear_num_value_heads"] != 48 ||
		again.Config.TextAbsent[0] != "num_experts" || again.GGUFArchitectures[0] != "qwen35" {
		t.Errorf("a change to a RecipeByID result changed the table: %+v", again)
	}
	for _, r := range Recipes() {
		if r.ID == "checkpoint-qwen35" {
			r.Config.TextInts["linear_num_value_heads"] = 32
			r.GGUFArchitectures[0] = "changed"
		}
	}
	for _, r := range Recipes() {
		if r.ID == "checkpoint-qwen35" && (r.Config.TextInts["linear_num_value_heads"] != 48 || r.GGUFArchitectures[0] != "qwen35") {
			t.Errorf("a change to a Recipes result changed the table")
		}
	}
}
