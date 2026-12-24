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
			if !strings.Contains(msg, "of the type State ") {
				t.Errorf("the error does not name the type State: %v", msg)
			}
		})
	}
}

// TestConstantsOfTheEnum shows which constants go into an enum, and in which
// order their values come.
func TestConstantsOfTheEnum(t *testing.T) {
	src := "package api\n\n" +
		"type State string\n\n" +
		"const (\n" +
		"\tStateA State = \"a\"\n" +
		"\tStateRaw State = `raw`\n" +
		"\tStateX, StateY State = \"x\", \"y\"\n" +
		"\t_ State = \"skipped\"\n" +
		"\tMax = 5\n" +
		"\tCode = \"x\"\n" +
		"\tPlain = string(StateA)\n" +
		")\n"
	got, err := writeSource(t, map[string]string{"api.go": src})
	if err != nil {
		t.Fatalf("readComments: %v", err)
	}
	want := map[string][]string{"State": {"a", "raw", "x", "y"}}
	if !reflect.DeepEqual(got.values, want) {
		t.Errorf("values = %v, want %v", got.values, want)
	}
}
