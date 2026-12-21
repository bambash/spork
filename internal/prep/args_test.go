package prep

import (
	"path/filepath"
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
