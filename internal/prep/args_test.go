package prep

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// absIn returns an absolute path inside the test folder.
func absIn(t *testing.T, name string) string {
	return filepath.Join(t.TempDir(), name)
}

func TestBuildArgsGGUF(t *testing.T) {
	gguf := absIn(t, "Example-7B-Q4_K_M.gguf")
	projector := absIn(t, "mmproj.gguf")
	out := absIn(t, "Example-7B.basalt")
	base := []string{"--gguf", gguf, "--out", out, "--name", "Example-7B"}
	tests := []struct {
		name      string
		vision    Vision
		projector string
		want      []string
	}{
		{"projector if present, linked", VisionProjectorIfPresent, projector, append(slices.Clone(base), "--mmproj", projector)},
		{"projector if present, none", VisionProjectorIfPresent, "", base},
		{"projector or off, linked", VisionProjectorOrOff, projector, append(slices.Clone(base), "--mmproj", projector)},
		{"projector or off, none", VisionProjectorOrOff, "", append(slices.Clone(base), "--no-vision")},
		{"none", VisionNone, projector, base},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Recipe{ID: "test", Source: SourceGGUF, Vision: tt.vision}
			src := Source{Kind: SourceGGUF, Path: gguf, Projector: tt.projector}
			got, err := BuildArgs(r, Inputs{Source: src, Out: out, Name: "Example-7B"})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("BuildArgs = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildArgsCheckpoint(t *testing.T) {
	dir := absIn(t, "Example-35B-A3B")
	out := absIn(t, "Example-35B-A3B.basalt")
	r, ok := RecipeByID("checkpoint-qwen4moe")
	if !ok {
		t.Fatal("no recipe")
	}
	got, err := BuildArgs(r, Inputs{Source: Source{Kind: SourceCheckpoint, Path: dir}, Out: out, Name: "N"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--checkpoint", dir, "--out", out, "--name", "N", "--workers", "4"}
	if !slices.Equal(got, want) {
		t.Errorf("BuildArgs = %q, want %q", got, want)
	}
}

func TestBuildArgsRefusesUnsafeInputs(t *testing.T) {
	gguf := absIn(t, "model.gguf")
	out := absIn(t, "model.basalt")
	good := Inputs{Source: Source{Kind: SourceGGUF, Path: gguf}, Out: out, Name: "model"}
	r := Recipe{ID: "test", Source: SourceGGUF, Vision: VisionProjectorIfPresent}
	tests := []struct {
		name string
		edit func(in *Inputs)
		rec  func(r *Recipe)
	}{
		{name: "relative source path", edit: func(in *Inputs) { in.Source.Path = "model.gguf" }},
		{name: "relative out", edit: func(in *Inputs) { in.Out = "model.basalt" }},
		{name: "out without basalt", edit: func(in *Inputs) { in.Out = absIn(t, "model.bin") }},
		{name: "name with a dash first", edit: func(in *Inputs) { in.Name = "-x" }},
		{name: "name with a space", edit: func(in *Inputs) { in.Name = "a b" }},
		{name: "name of 101 characters", edit: func(in *Inputs) { in.Name = strings.Repeat("a", 101) }},
		{name: "value that starts with a dash", edit: func(in *Inputs) { in.Source.Projector = "-x" }},
		{name: "recipe kind differs from the source", rec: func(r *Recipe) { r.Source = SourceCheckpoint }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			rec := r
			if tt.edit != nil {
				tt.edit(&in)
			}
			if tt.rec != nil {
				tt.rec(&rec)
			}
			if _, err := BuildArgs(rec, in); err == nil {
				t.Errorf("BuildArgs accepted the input")
			}
		})
	}
}

func TestCheckArgsRefusesForbiddenFlags(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		token string
	}{
		{"force", []string{"--force"}, "--force"},
		{"force with a value", []string{"--force", "yes"}, "--force"},
		{"force with equals", []string{"--force=yes"}, "--force=yes"},
		{"abbreviation of force", []string{"--forc"}, "--forc"},
		{"stream-shards", []string{"--stream-shards"}, "--stream-shards"},
		{"abbreviation of stream-shards", []string{"--stream"}, "--stream"},
		{"into", []string{"--into"}, "--into"},
		{"undo-dir", []string{"--undo-dir"}, "--undo-dir"},
		{"roll-back", []string{"--roll-back"}, "--roll-back"},
		{"splice", []string{"--splice"}, "--splice"},
		{"expert-device", []string{"--expert-device"}, "--expert-device"},
		{"expert-stats", []string{"--expert-stats"}, "--expert-stats"},
		{"dry-run is not allowed", []string{"--dry-run"}, "--dry-run"},
		{"short help", []string{"-h"}, "-h"},
		{"gguf with equals", []string{"--gguf=x"}, "--gguf=x"},
		{"out with no value", []string{"--out"}, "--out"},
		{"out followed by name", []string{"--out", "--name", "x"}, "--out"},
		{"stray value", []string{"x"}, "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckArgs(tt.args)
			if err == nil {
				t.Fatalf("CheckArgs(%q) accepted the arguments", tt.args)
			}
			if !strings.Contains(err.Error(), tt.token) {
				t.Errorf("the error %q does not name %q", err, tt.token)
			}
		})
	}
}

func TestCheckArgsAcceptsBuiltArgs(t *testing.T) {
	dir := absIn(t, "model")
	for _, r := range Recipes() {
		src := Source{Kind: r.Source, Path: dir, Architecture: r.Architectures[0], Projector: absIn(t, "mmproj.gguf")}
		if r.Source == SourceGGUF {
			src.Path = absIn(t, "model.gguf")
		}
		got, err := BuildArgs(r, Inputs{Source: src, Out: absIn(t, "model.basalt"), Name: "model"})
		if err != nil {
			t.Fatalf("recipe %s: %v", r.ID, err)
		}
		if err := CheckArgs(got); err != nil {
			t.Errorf("recipe %s: CheckArgs refuses its own arguments: %v", r.ID, err)
		}
	}
}

func TestRefusedFlagsNamesTheSourceFlags(t *testing.T) {
	flags := RefusedFlags()
	for _, name := range []string{"--force", "--stream-shards"} {
		reason, ok := flags[name]
		if !ok {
			t.Errorf("RefusedFlags does not hold %s", name)
			continue
		}
		if !strings.Contains(reason, "FN-41") {
			t.Errorf("the reason of %s = %q, want FN-41", name, reason)
		}
	}
	flags["--force"] = "changed"
	if RefusedFlags()["--force"] == "changed" {
		t.Errorf("a change to the result changed the table")
	}
}

func TestBuildArgsQwen35(t *testing.T) {
	dir := absIn(t, "Example-27B")
	out := absIn(t, "Example-27B.basalt")
	r := mustRecipe(t, "checkpoint-qwen35")
	got, err := BuildArgs(r, Inputs{Source: Source{Kind: SourceCheckpoint, Path: dir, Architecture: "qwen3_5"}, Out: out, Name: "Example-27B"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--checkpoint", dir, "--out", out, "--name", "Example-27B", "--workers", "4"}
	if !slices.Equal(got, want) {
		t.Errorf("BuildArgs = %q, want %q", got, want)
	}
}

// TestBuildArgsMuseGlimmer checks the exact arguments of the Muse Glimmer recipe. The
// converter's Muse Glimmer build reads no --workers, and the recipe never passes a
// drafter.
func TestBuildArgsMuseGlimmer(t *testing.T) {
	dir := absIn(t, "Example-30B")
	out := absIn(t, "Example-30B.basalt")
	r := mustRecipe(t, "checkpoint-museglimmer")
	got, err := BuildArgs(r, Inputs{Source: Source{Kind: SourceCheckpoint, Path: dir, Architecture: "muse_glimmer"}, Out: out, Name: "Example-30B"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--checkpoint", dir, "--out", out, "--name", "Example-30B"}
	if !slices.Equal(got, want) {
		t.Errorf("BuildArgs = %q, want %q", got, want)
	}
}

// TestRecipeFlagsAreInTheConverterUsage checks each recipe against the recorded usage of
// the converter of each Basalt version that the recipe lists. Every flag that a recipe
// passes must be named there, and the section of each family must be there.
func TestRecipeFlagsAreInTheConverterUsage(t *testing.T) {
	// A text that the section of each family has, in the recording. The section of the
	// Muse Glimmer family is named by its converter file, so no model name is in the test.
	headings := map[string]string{
		"checkpoint-qwen35":      "From a dense qwen35 NVFP4 checkpoint",
		"checkpoint-museglimmer": "tools/convert/checkpoint_museglimmer.py",
	}
	for _, r := range Recipes() {
		src := Source{Kind: r.Source, Path: absIn(t, "model"), Architecture: r.Architectures[0]}
		if r.Source == SourceGGUF {
			src.Path = absIn(t, "Example-7B.gguf")
		}
		args, err := BuildArgs(r, Inputs{Source: src, Out: absIn(t, "out.basalt"), Name: "example"})
		if err != nil {
			t.Fatalf("recipe %s: %v", r.ID, err)
		}
		for _, version := range r.EngineVersions {
			raw, err := os.ReadFile(filepath.Join("testdata", "convert-usage-"+version+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			usage := string(raw)
			for _, a := range args {
				if !strings.HasPrefix(a, "--") {
					continue
				}
				if !flagRE(a).MatchString(usage) {
					t.Errorf("recipe %s passes %s, which the recorded usage of %s does not name", r.ID, a, version)
				}
			}
			if h, ok := headings[r.ID]; ok && !strings.Contains(usage, h) {
				t.Errorf("recipe %s has no section %q in the recorded usage of %s", r.ID, h, version)
			}
		}
	}
}

// flagRE matches a flag as a word of the usage: at a line start, after a space or a
// bracket, and before a space, a bracket or the end of the line.
func flagRE(flag string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)(^|[\s\[])` + regexp.QuoteMeta(flag) + `([\s\]]|$)`)
}
