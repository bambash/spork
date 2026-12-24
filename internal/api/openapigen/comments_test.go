package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeSource writes the given files to a new folder and reads its comments.
func writeSource(t *testing.T, files map[string]string) (comments, error) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return readComments(dir)
}

// TestAConstantThatCannotGoIntoTheEnumIsAnError shows that the generator stops
// on each form of a constant of a named string type that it cannot read.
func TestAConstantThatCannotGoIntoTheEnumIsAnError(t *testing.T) {
	const base = "package api\n\ntype State string\n\nconst StateA State = \"a\"\n\n"
	tests := []struct {
		name     string
		files    map[string]string
		constant string
	}{
		{
			name:     "a joined text",
			files:    map[string]string{"api.go": base + "const StateB State = \"b\" + \"c\"\n"},
			constant: "StateB",
		},
		{
			name:     "a conversion",
			files:    map[string]string{"api.go": base + "const StateB = State(\"b\")\n"},
			constant: "StateB",
		},
		{
			name:     "a copy of another constant",
			files:    map[string]string{"api.go": base + "const StateB = StateA\n"},
			constant: "StateB",
		},
		{
			name:     "a typed copy",
			files:    map[string]string{"api.go": base + "const StateB State = StateA\n"},
			constant: "StateB",
		},
		{
			name:     "a repeated value",
			files:    map[string]string{"api.go": base + "const (\n\tStateB State = \"b\"\n\tStateC\n)\n"},
			constant: "StateC",
		},
		{
			name: "a type on an imported type with a constant of another form",
			files: map[string]string{"api.go": "package api\n\nimport o \"example.com/other\"\n\n" +
				"type Role o.Role\n\nconst RoleA Role = \"a\"\nconst RoleB = RoleA\n"},
			constant: "RoleB",
		},
		{
			name: "a constant in another file",
			files: map[string]string{
				"a.go": "package api\n\nconst StateB = StateA\n",
				"b.go": "package api\n\ntype State string\n\nconst StateA State = \"a\"\n",
			},
			constant: "StateB",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := writeSource(t, tt.files)
			if err == nil {
				t.Fatal("no error: the constant would be missing from the enum")
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.constant) {
				t.Errorf("the error does not name the constant %s: %v", tt.constant, msg)
			}
			if !strings.Contains(msg, "of the type ") {
				t.Errorf("the error does not name the type: %v", msg)
			}
		})
	}
}

// TestConstantsOfTheEnum shows which constants go into an enum, and in which
// order their values come.
func TestConstantsOfTheEnum(t *testing.T) {
	const head = "import o \"example.com/other\"\n\n"
	tests := []struct {
		name string
		src  string
		want map[string][]string
	}{
		{
			name: "literals, a raw string, two names, a skipped name and plain constants",
			src: "type State string\n\n" +
				"const (\n" +
				"\tStateA State = \"a\"\n" +
				"\tStateRaw State = `raw`\n" +
				"\tStateX, StateY State = \"x\", \"y\"\n" +
				"\t_ State = \"skipped\"\n" +
				"\tMax = 5\n" +
				"\tCode = \"x\"\n" +
				"\tPlain = string(StateA)\n" +
				")\n",
			want: map[string][]string{"State": {"a", "raw", "x", "y"}},
		},
		{
			name: "a type on an imported type",
			src: head + "type Role o.Role\n\n" +
				"const RoleA Role = \"a\"\nconst RoleB Role = \"b\"\n",
			want: map[string][]string{"Role": {"a", "b"}},
		},
		{
			name: "an alias of an imported type",
			src: head + "type Code = o.Code\n\n" +
				"const CodeA Code = \"a\"\n",
			want: map[string][]string{"Code": {"a"}},
		},
		{
			name: "a parenthesized type",
			src: "type P (string)\n\n" +
				"const PA P = \"a\"\n",
			want: map[string][]string{"P": {"a"}},
		},
		{
			name: "comparisons, selectors and calls of another package are not the local type",
			src: head + "type State string\n\n" +
				"const StateA State = \"a\"\n" +
				"const Same = StateA == \"a\"\n" +
				"const Other = StateA != \"b\"\n" +
				"const Size = unsafe.Sizeof(StateA)\n" +
				"const X = o.State(\"x\")\n" +
				"const Y = o.State\n" +
				"const Plain string = \"p\"\n",
			want: map[string][]string{"State": {"a"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := writeSource(t, map[string]string{"api.go": "package api\n\n" + tt.src})
			if err != nil {
				t.Fatalf("readComments: %v", err)
			}
			if !reflect.DeepEqual(got.values, tt.want) {
				t.Errorf("values = %v, want %v", got.values, tt.want)
			}
		})
	}
}
