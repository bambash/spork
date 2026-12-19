package integrations

import "testing"

// TestSetTOMLRefusesAnotherDefinitionOfTheTable checks each form in which a
// file defines the target table in a way that an added table would break.
func TestSetTOMLRefusesAnotherDefinitionOfTheTable(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{"dotted key at the top level", "model_providers.spork.base_url = \"x\"\n"},
		{"dotted key under the parent table", "[model_providers]\nspork.base_url = \"x\"\n"},
		{"inline table for the parent at the top level", "model_providers = { spork = {} }\n"},
		{"inline table for the table under the parent", "[model_providers]\nspork = { name = \"x\" }\n"},
		{"the table header twice", "[model_providers.spork]\nname = \"a\"\n\n[model_providers.spork]\nname = \"b\"\n"},
		{"an array of tables with the same name", "[[model_providers.spork]]\nname = \"a\"\n"},
		{"a value for the table itself", "[model_providers]\nspork = \"x\"\n"},
		{"a string over several lines, which hides headers", "note = \"\"\"\n[model_providers.spork]\n\"\"\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setTOML([]byte(tt.doc), "model_providers.spork", "base_url", `"http://127.0.0.1:7775/v1"`)
			if err == nil {
				t.Fatalf("setTOML wrote a file that defines the table in another form:\n%s", got)
			}
		})
	}
}

// TestSetTOMLStillEditsPlainDefinitions checks that the refusal does not
// stop the normal forms: a plain header, and a dotted key inside the table's
// own header.
func TestSetTOMLStillEditsPlainDefinitions(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{"a plain header", "[model_providers.spork]\nname = \"x\"\n"},
		{"a parent header and a plain header", "[model_providers]\nother = 1\n\n[model_providers.spork]\nname = \"x\"\n"},
		{"a dotted key inside the table", "[model_providers.spork]\nname.x = 1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := setTOML([]byte(tt.doc), "model_providers.spork", "base_url", `"x"`); err != nil {
				t.Fatalf("setTOML refused a plain definition: %v", err)
			}
		})
	}
}
