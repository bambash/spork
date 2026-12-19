package llamacpp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCandidates(t *testing.T) {
	base := t.TempDir()
	withProgram := func(name string) string {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ExecutableName), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	a, c := withProgram("a"), withProgram("c")
	without := filepath.Join(base, "without")
	asFolder := filepath.Join(base, "folder")
	if err := os.MkdirAll(without, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(asFolder, ExecutableName), 0o755); err != nil {
		t.Fatal(err)
	}
	join := func(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }
	envOf := func(name, value string) func(string) string {
		return func(key string) string {
			if key == name {
				return value
			}
			return ""
		}
	}
	adapter := New(Deps{})
	tests := []struct {
		name string
		env  func(string) string
		want []string
	}{
		{"the folders of PATH that hold the program, in order", envOf("PATH", join(c, without, a)), []string{c, a}},
		{"the name that Windows uses", envOf("Path", join(a)), []string{a}},
		{"a folder twice", envOf("PATH", join(a, c, a+string(os.PathSeparator), filepath.Join(a, "..", "a"))), []string{a, c}},
		{"a relative folder and an empty entry are left out", envOf("PATH", join("", ".", "a", "bin", a)), []string{a}},
		{"a folder that is named like the program", envOf("PATH", join(asFolder, without)), nil},
		{"a folder that does not exist", envOf("PATH", join(filepath.Join(base, "missing"))), nil},
		{"no PATH", envOf("OTHER", "x"), nil},
		{"an empty PATH", envOf("PATH", ""), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := adapter.Candidates(tt.env); !slices.Equal(got, tt.want) {
				t.Errorf("Candidates = %q, want %q", got, tt.want)
			}
		})
	}
}

// With a fake disk the answer follows the disk and nothing else: no fixed
// folder is looked at.
func TestCandidatesLooksOnlyAtPATH(t *testing.T) {
	var looked []string
	a := New(Deps{Files: lookingFiles{looked: &looked}})
	dir := filepath.Join(t.TempDir(), "only")
	if got := a.Candidates(func(string) string { return dir }); len(got) != 0 {
		t.Errorf("Candidates = %q", got)
	}
	if want := []string{filepath.Join(dir, ExecutableName)}; !slices.Equal(looked, want) {
		t.Errorf("looked at %q, want %q", looked, want)
	}
}
