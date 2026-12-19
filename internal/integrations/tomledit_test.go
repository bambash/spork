package integrations

import "testing"

func TestSetTOML(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		table string
		key   string
		value string
		want  string
	}{
		{"empty file", "", "", "model", `"m"`, "model = \"m\"\n"},
		{"replace keeps the comment", "model = \"old\" # mine\n", "", "model", `"new"`, "model = \"new\" # mine\n"},
		{
			"insert before the blank line and the first table",
			"model = \"m\"\napproval = \"on\"\n\n[model_providers.x]\nname = \"X\"\n",
			"", "model_provider", `"spork"`,
			"model = \"m\"\napproval = \"on\"\nmodel_provider = \"spork\"\n\n[model_providers.x]\nname = \"X\"\n",
		},
		{
			"append a missing table with one blank line",
			"model = \"m\"\n",
			"model_providers.spork", "name", `"Spork"`,
			"model = \"m\"\n\n[model_providers.spork]\nname = \"Spork\"\n",
		},
		{
			"insert into an existing table after its last key",
			"[model_providers.spork]\nname = \"Spork\"\n\n[other]\nx = 1\n",
			"model_providers.spork", "wire_api", `"responses"`,
			"[model_providers.spork]\nname = \"Spork\"\nwire_api = \"responses\"\n\n[other]\nx = 1\n",
		},
		{
			"CRLF keeps CRLF",
			"model = \"m\"\r\n",
			"", "approval", `"on"`,
			"model = \"m\"\r\napproval = \"on\"\r\n",
		},
		{
			"header with spaces counts as the table",
			"[ model_providers . spork ]\nname = \"X\"\n",
			"model_providers.spork", "name", `"Y"`,
			"[ model_providers . spork ]\nname = \"Y\"\n",
		},
		{
			"literal string is replaced",
			"key = 'x'\n",
			"", "key", `"y"`,
			"key = \"y\"\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setTOML([]byte(tt.doc), tt.table, tt.key, tt.value)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Fatalf("got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestSetTOMLRefuses(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		key  string
	}{
		{"a multi-line string", "a = \"\"\"\nx\n\"\"\"\n", "model"},
		{"an array value to replace", "key = [1, 2]\n", "key"},
		{"a line that is no table header", "[1, 2],\n", "model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := setTOML([]byte(tt.doc), "", tt.key, `"v"`); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestGetTOML(t *testing.T) {
	doc := []byte("s = \"str\"\nl = 'lit'\nn = 42\n")
	if v, ok := getTOML(doc, "", "s"); !ok || v != "str" {
		t.Errorf("string = %q, %v", v, ok)
	}
	if v, ok := getTOML(doc, "", "l"); !ok || v != "lit" {
		t.Errorf("literal string = %q, %v", v, ok)
	}
	if v, ok := getTOML(doc, "", "n"); !ok || v != "42" {
		t.Errorf("number = %q, %v", v, ok)
	}
	if _, ok := getTOML(doc, "", "missing"); ok {
		t.Error("a missing key was found")
	}
	inTable := []byte("[model_providers.spork]\nbase_url = \"http://127.0.0.1:7775/v1\"\n\n[other]\nbase_url = \"x\"\n")
	if v, ok := getTOML(inTable, "model_providers.spork", "base_url"); !ok || v != "http://127.0.0.1:7775/v1" {
		t.Errorf("key in a table = %q, %v", v, ok)
	}
}

func TestTOMLString(t *testing.T) {
	got := TOMLString("a\"b\\c\nd\x01")
	want := `"a\"b\\c\nd\u0001"`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
