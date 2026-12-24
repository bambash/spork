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
		{"gguf deepseek41 at 0.11.0", Source{Kind: SourceGGUF, Architecture: "deepseek41"}, "0.11.0", []string{"gguf-deepseek41"}},
		{"gguf glm5-next at 0.11.0", Source{Kind: SourceGGUF, Architecture: "glm5-next"}, "0.11.0", []string{"gguf-glm5next"}},
		{"checkpoint deepseek_v41 at 0.11.0", Source{Kind: SourceCheckpoint, Architecture: "deepseek_v41"}, "0.11.0", []string{"checkpoint-deepseek41"}},
		{"checkpoint qwen4_moe at 0.11.0", Source{Kind: SourceCheckpoint, Architecture: "qwen4_moe"}, "0.11.0", []string{"checkpoint-qwen4moe"}},
		{"checkpoint qwen3_5 at 0.11.0", Source{Kind: SourceCheckpoint, Architecture: "qwen3_5"}, "0.11.0", []string{"checkpoint-qwen35"}},
		{"gguf qwen35 at 0.11.0", Source{Kind: SourceGGUF, Architecture: "qwen35"}, "0.11.0", []string{"checkpoint-qwen35"}},
		{"checkpoint muse_glimmer at 0.11.0", Source{Kind: SourceCheckpoint, Architecture: "muse_glimmer"}, "0.11.0", []string{"checkpoint-museglimmer"}},
		{"gguf deepseek41 at 99.0.0", Source{Kind: SourceGGUF, Architecture: "deepseek41"}, "99.0.0", nil},
		{"checkpoint qwen3_5 at 99.0.0", Source{Kind: SourceCheckpoint, Architecture: "qwen3_5"}, "99.0.0", nil},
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
	first.Pinned.Versions[0] = "changed"
	first.Pinned.WithVision[0] = "changed"
	first.Pinned.Vision.ModelTypes[0] = "changed"
	first.Pinned.Vision.Counts[0] = "changed"
	first.Pinned.Vision.NumberLists[0] = "changed"
	first.Pinned.Vision.BlockTensors[0] = "changed"
	first.Pinned.Vision.Tensors[0] = "changed"
	first.Pinned.Vision.Types[0] = "changed"
	second := mustRecipe(t, "checkpoint-qwen35")
	if second.Config.TextInts["linear_num_value_heads"] != 48 || second.Config.TextAbsent[0] != "num_experts" || second.GGUFArchitectures[0] != "qwen35" {
		t.Errorf("a change to the result changed the table: %+v", second.Config)
	}
	if second.Pinned.Versions[0] != "0.10.0" || second.Pinned.WithVision[0] != "preprocessor_config.json" {
		t.Errorf("a change to the result changed the pinned rule: %+v", second.Pinned)
	}
	if v := second.Pinned.Vision; v.ModelTypes[0] != "qwen3_5_vision" || v.Counts[0] != "out_hidden_size" || v.NumberLists[0] != "image_mean" ||
		v.BlockTensors[0] != "attn.qkv.weight" || v.Tensors[0] != "merger.norm.weight" || v.Types[0] != "BF16" {
		t.Errorf("a change to the result changed the vision rule: %+v", v)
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

// TestPinnedRulesFollowThePins checks that every pinned rule was read for the converter of
// each Basalt version that the recipe lists. The table holds the SHA-256 of each converter
// file that the rule was read from, as DefaultConverterPins holds it. A new version, or a
// changed file, must be read again before the table and the rule change.
func TestPinnedRulesFollowThePins(t *testing.T) {
	reviewed := map[string]map[string]string{
		"0.10.0": {
			"tools/convert/checkpoint_file.py":   "aa4366e5af4483ac25945a3a8895229cff508c32c4e485f0a89e442ae0898fa7",
			"tools/convert/checkpoint_qwen35.py": "f3f0b7c14e714af9c8609b5728118c4a7aba02cdcfc2ff890b04d5810c424313",
			"tools/convert/convert.py":           "cc5a16506a3157f37af871528be970f3c0bef326d2cfae78f872d1e73650b557",
			"tools/convert/model_sections.py":    "a908cbfff970a5fa015fbdb26aaddf5d4d4daef145bdf167d1f6e08c2ebd9e02",
			"tools/gguf_writer.py":               "de725e401836f37f56702c3e0583185532045081f5602f00d853c882ce0e55dc",
		},
		"0.11.0": {
			"tools/convert/checkpoint_file.py":   "aa4366e5af4483ac25945a3a8895229cff508c32c4e485f0a89e442ae0898fa7",
			"tools/convert/checkpoint_qwen35.py": "f3f0b7c14e714af9c8609b5728118c4a7aba02cdcfc2ff890b04d5810c424313",
			"tools/convert/convert.py":           "8ee870631f1a2050059a84b3e221dce153fe770d5f108ecba054a9adc435a2c6",
			"tools/convert/model_sections.py":    "20c8ac733d5642cd23e20c935579b9df9a7e26a149e0b522697f289472ba5628",
			"tools/gguf_writer.py":               "de725e401836f37f56702c3e0583185532045081f5602f00d853c882ce0e55dc",
		},
	}
	const again = "Read Checkpoint, _check_complete, build, mmproj and the options of this converter again. Then update the pinned rule of the recipe and this table."
	pins := DefaultConverterPins()
	for _, r := range Recipes() {
		if len(r.Pinned.Versions) == 0 {
			continue
		}
		// preflight skips the source check when the file rule is zero, so a pinned rule
		// without one would never run.
		if r.Files.isZero() {
			t.Errorf("recipe %s has a pinned rule but no file rule, so preflight would never run the rule", r.ID)
		}
		for _, v := range r.EngineVersions {
			if _, ok := reviewed[v]; !ok {
				t.Errorf("recipe %s lists the Basalt version %s, and its converter code was not read for the pinned rule. The rule applies only to the versions it was read for. %s", r.ID, v, again)
			}
		}
		for _, v := range r.Pinned.Versions {
			if !slices.Contains(r.EngineVersions, v) {
				t.Errorf("recipe %s pins a rule for %s, which is not in its engine versions. %s", r.ID, v, again)
			}
			// The draft head is read from the file that lists the shards and from the file that
			// checks the draft head, so both files must be in the table.
			if r.Pinned.DraftHead != "" {
				for _, path := range []string{"tools/convert/checkpoint_file.py", "tools/convert/checkpoint_qwen35.py"} {
					if _, ok := reviewed[v][path]; !ok {
						t.Errorf("recipe %s has a draft-head rule, and the converter file %s of %s was not read for it. %s", r.ID, path, v, again)
					}
				}
			}
			// The vision rule is read from mmproj, which build calls for every checkpoint, and
			// from the options that the converter takes, and the vision tensors are read by the
			// header reader of model_sections.py, so these files must be in the table.
			if !r.Pinned.Vision.isZero() {
				for _, path := range []string{"tools/convert/convert.py", "tools/gguf_writer.py", "tools/convert/checkpoint_qwen35.py", "tools/convert/model_sections.py"} {
					if _, ok := reviewed[v][path]; !ok {
						t.Errorf("recipe %s has a vision rule, and the converter file %s of %s was not read for it. %s", r.ID, path, v, again)
					}
				}
			}
			pin, ok := pins[v]
			if !ok {
				t.Errorf("recipe %s pins a rule for %s, which has no converter pin. %s", r.ID, v, again)
				continue
			}
			for path, sum := range reviewed[v] {
				got, ok := pinnedSum(pin, path)
				if !ok || got != sum {
					t.Errorf("the converter file %s of %s has the pin %q (found %t), and the rule was read from %q. %s", path, v, got, ok, sum, again)
				}
			}
		}
	}
}

// TestEveryRecipeVersionHasAPin checks that the Basalt versions that the recipes list are
// the versions that have converter pins, in both directions. A recipe without a pin has no
// converter to check, and a pin without a recipe is never used.
func TestEveryRecipeVersionHasAPin(t *testing.T) {
	pins := DefaultConverterPins()
	listed := map[string]bool{}
	for _, r := range Recipes() {
		for _, v := range r.EngineVersions {
			listed[v] = true
		}
	}
	for v := range listed {
		if _, ok := pins[v]; !ok {
			t.Errorf("a recipe lists the Basalt version %s, which has no converter pin", v)
		}
	}
	for v := range pins {
		if !listed[v] {
			t.Errorf("the converter pin of %s belongs to no recipe", v)
		}
	}
}

// pinnedSum returns the SHA-256 that the pin holds for the repository path.
func pinnedSum(pin ConverterPin, path string) (string, bool) {
	for _, f := range pin.Files {
		if f.Path == path {
			return f.SHA256, true
		}
	}
	return "", false
}
