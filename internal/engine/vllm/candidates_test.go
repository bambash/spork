package vllm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCandidates(t *testing.T) {
	tmp := t.TempDir()
	good := buildCopy(t, filepath.Join(tmp, "one"), copyShape{})
	second := buildCopy(t, filepath.Join(tmp, "two"), copyShape{})
	noConfig := buildCopy(t, filepath.Join(tmp, "three"), copyShape{noConfig: true})
	// A Scripts folder that is not inside a .venv folder.
	elsewhere := filepath.Join(tmp, "four", "Scripts")
	write(t, filepath.Join(elsewhere, "vllm.exe"), []byte("x"))
	// A folder that holds no program.
	empty := filepath.Join(tmp, "five", ".venv", "Scripts")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	scripts := func(root string) string { return filepath.Join(root, ".venv", "Scripts") }

	list := strings.Join([]string{
		scripts(good), "relative\\path", "", `"` + scripts(second) + `"`, scripts(good), scripts(noConfig), elsewhere, empty,
		filepath.Join(tmp, "missing"), filepath.Join(good, ".venv"),
	}, string(os.PathListSeparator))
	a := New(Options{Runner: failRunner(t)})
	env := func(name string) string {
		if name == "PATH" {
			return list
		}
		return ""
	}
	got := a.Candidates(env)
	want := []string{good, second}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := a.Candidates(func(string) string { return "" }); len(got) != 0 {
		t.Errorf("empty PATH: %q", got)
	}
	if got := a.Candidates(nil); got != nil {
		t.Errorf("no env function: %q", got)
	}
	// Windows names the variable "Path".
	alt := func(name string) string {
		if name == "Path" {
			return scripts(good)
		}
		return ""
	}
	if got := a.Candidates(alt); !slices.Equal(got, []string{good}) {
		t.Errorf("Path: %q", got)
	}
}
