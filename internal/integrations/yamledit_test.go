package integrations

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

const exampleValue = `"example-model-7b"`

// TestSetYAMLEdits checks the exact bytes of each edit, and that the editor
// reads back the value it wrote.
func TestSetYAMLEdits(t *testing.T) {
	cases := []struct {
		name string
		path []string
		in   string
		want string
	}{
		{
			name: "replace keeps the comment on the line",
			path: []string{"model", "default"},
			in:   "# my settings\nmodel:\n  default: \"example/remote-model\"  # mine\n  provider: \"auto\"\nterminal:\n  cwd: \".\"\n",
			want: "# my settings\nmodel:\n  default: \"example-model-7b\"  # mine\n  provider: \"auto\"\nterminal:\n  cwd: \".\"\n",
		},
		{
			name: "plain value is replaced and the comment kept",
			path: []string{"model", "default"},
			in:   "model:\n  default: old-model   # c\n",
			want: "model:\n  default: \"example-model-7b\"   # c\n",
		},
		{
			name: "a comment between the lines stays",
			path: []string{"model", "default"},
			in:   "model:\n  # between\n  provider: x\n  default: \"a\"\n",
			want: "model:\n  # between\n  provider: x\n  default: \"example-model-7b\"\n",
		},
		{
			name: "a missing key is inserted with the indent of the block",
			path: []string{"model", "default"},
			in:   "model:\n    provider: \"auto\"\n",
			want: "model:\n    provider: \"auto\"\n    default: \"example-model-7b\"\n",
		},
		{
			name: "a block without keys gets the key after its line",
			path: []string{"model", "default"},
			in:   "model:\n  # none\n",
			want: "model:\n  default: \"example-model-7b\"\n  # none\n",
		},
		{
			name: "a missing block is appended",
			path: []string{"model", "default"},
			in:   "terminal:\n  cwd: \".\"\n",
			want: "terminal:\n  cwd: \".\"\nmodel:\n  default: \"example-model-7b\"\n",
		},
		{
			name: "an empty file gets the block",
			path: []string{"model", "default"},
			in:   "",
			want: "model:\n  default: \"example-model-7b\"\n",
		},
		{
			name: "a leading marker is accepted",
			path: []string{"model", "default"},
			in:   "---\nmodel:\n  provider: x\n",
			want: "---\nmodel:\n  provider: x\n  default: \"example-model-7b\"\n",
		},
		{
			name: "Windows line ends are kept",
			path: []string{"model", "default"},
			in:   "model:\r\n  provider: \"auto\"\r\n",
			want: "model:\r\n  provider: \"auto\"\r\n  default: \"example-model-7b\"\r\n",
		},
		{
			name: "no final newline is kept by an insert",
			path: []string{"model", "default"},
			in:   "model:\n  provider: \"auto\"",
			want: "model:\n  provider: \"auto\"\n  default: \"example-model-7b\"",
		},
		{
			name: "no final newline is kept by a replace",
			path: []string{"model", "default"},
			in:   "model:\n  default: \"a\"",
			want: "model:\n  default: \"example-model-7b\"",
		},
		{
			name: "a byte-order mark is kept",
			path: []string{"model", "default"},
			in:   "\xef\xbb\xbfmodel:\n  provider: x\n",
			want: "\xef\xbb\xbfmodel:\n  provider: x\n  default: \"example-model-7b\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := setYAML([]byte(tc.in), tc.path, exampleValue)
			if err != nil {
				t.Fatalf("setYAML: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, tc.want)
			}
			if v, ok := getYAML(got, tc.path); !ok || v != "example-model-7b" {
				t.Errorf("getYAML = %q, %t, want the value that was written", v, ok)
			}
		})
	}
}

// TestSetYAMLRefusesAndChangesNothing gives forms that the editor does not
// read in full. Each returns an error, and the input stays as it was.
func TestSetYAMLRefusesAndChangesNothing(t *testing.T) {
	block := []string{"model", "default"}
	cases := []struct {
		name string
		path []string
		in   string
	}{
		{"block with a scalar on its line", block, "model: \"example/remote\"\n"},
		{"block in flow style", block, "model: {provider: x}\n"},
		{"block in flow style with a list", block, "model: [x]\n"},
		{"block with an anchor", block, "model: &a\n  provider: x\n"},
		{"alias as a value", block, "model:\n  default: *x\n"},
		{"merge key in the block", block, "model:\n  <<: *x\n"},
		{"nested child where a scalar is set", []string{"model", "provider"}, "model:\n  provider:\n    x: 1\n"},
		{"tab indent", block, "model:\n\tprovider: x\n"},
		{"two block keys", block, "model:\n  default: a\nmodel:\n  default: b\n"},
		{"two keys to set", block, "model:\n  default: a\n  default: b\n"},
		{"second document", block, "a: 1\n---\nb: 2\n"},
		{"document end", block, "a: 1\n...\n"},
		{"directive", block, "%YAML 1.2\n---\nmodel: x\n"},
		{"block scalar at the key", block, "model:\n  default: |\n    x\n"},
		{"multi-line double-quoted value", block, "model:\n  default: \"a\n    b\"\n"},
		{"multi-line single-quoted value", block, "model:\n  default: 'a\n    b'\n"},
		{"key that needs quotes", block, "model:\n  \"default\": x\n"},
		{"indent that does not match", block, "model:\n    provider: x\n  default: y\n"},
		{"scalar that goes on another line", block, "model:\n  default: a\n    b\n"},
		{"empty value at the key", block, "model:\n  default:\n"},
		{"invalid UTF-8", block, "model:\n  default: \xff\n"},
		{"control character", block, "model:\x01\n"},
		{"top-level line that is a list", block, "- x\nmodel:\n"},
		{"indented top-level key", block, "  model:\n    default: x\n"},
		{"top-level key with a quoted key", block, "\"model\": x\n"},
		{"top-level line that is not a key", block, "model: x\nthis is text\n"},
		{"top-level value that is not a block", block, "model: |\n  x\n"},
		{"value that is a mapping", block, "model:\n  default: {a: b}\n"},
		{"value that is an alias list", block, "model:\n  default: [*a]\n"},
		{"value with a colon and space", block, "model:\n  default: a: b\n"},
		{"quoted value with text after it", block, "model:\n  default: \"a\" b\n"},
		{"a dash value", block, "model:\n  default: - x\n"},
		{"a marker that is not first", block, "x: 1\n--- x\nmodel:\n"},
		{"a line ending in a carriage return", block, "model:\r\n  default: a\rx\n"},
		{"a tab indent in a comment line", block, "model:\n\t# note\n  default: a\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := []byte(tc.in)
			before := append([]byte(nil), doc...)
			got, err := setYAML(doc, tc.path, exampleValue)
			if err == nil {
				t.Fatalf("setYAML accepted the document:\n%q", got)
			}
			if got != nil {
				t.Errorf("setYAML returned bytes with the error: %q", got)
			}
			if !bytes.Equal(doc, before) {
				t.Errorf("the input changed: %q", doc)
			}
		})
	}
}

// TestGetYAMLReadsValues covers the three forms of a scalar and the misses.
func TestGetYAMLReadsValues(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"double-quoted with a comment", "model:\n  default: \"example/remote\" # c\n", "example/remote", true},
		{"single-quoted with a quote", "model:\n  default: 'it''s'\n", "it's", true},
		{"plain with a comment", "model:\n  default: plain-value  # c\n", "plain-value", true},
		{"escaped quote", "model:\n  default: \"a\\\"b\"\n", "a\"b", true},
		{"hash without a space stays", "model:\n  default: a#b\n", "a#b", true},
		{"missing key", "model:\n  provider: x\n", "", false},
		{"missing block", "terminal:\n  cwd: x\n", "", false},
		{"empty file", "", "", false},
		{"refused file", "model:\n\tdefault: x\n", "", false},
		{"not a scalar", "model:\n  default:\n    x: 1\n", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := getYAML([]byte(tc.in), []string{"model", "default"})
			if got != tc.want || ok != tc.ok {
				t.Errorf("getYAML = %q, %t, want %q, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestSetYAMLModelNamesStayStrings writes names that YAML would read as
// something other than a string, if they were not quoted. Each must read back
// unchanged, and no other line may change.
func TestSetYAMLModelNamesStayStrings(t *testing.T) {
	names := []string{
		"example:model",
		"example#model",
		`example"model`,
		"-example-model",
		"example model 7b",
		"yes",
		"null",
		"42",
		"3.5",
		"true",
		"~",
	}
	const doc = "# mine\nmodel:\n  provider: \"custom\"  # keep\nterminal:\n  cwd: \".\"\n"
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			value := JSONString(name)
			got, err := setYAML([]byte(doc), []string{"model", "default"}, value)
			if err != nil {
				t.Fatalf("setYAML: %v", err)
			}
			if v, ok := getYAML(got, []string{"model", "default"}); !ok || v != name {
				t.Errorf("getYAML = %q, %t, want %q", v, ok, name)
			}
			if !strings.Contains(string(got), "  default: "+value+"\n") {
				t.Errorf("the value is not quoted as written:\n%s", got)
			}
			if !strings.HasSuffix(string(got), "  cwd: \".\"\n") || !strings.HasPrefix(string(got), "# mine\nmodel:\n  provider: \"custom\"  # keep\n") {
				t.Errorf("a line outside the block changed:\n%s", got)
			}
		})
	}
}

// TestCheckYAMLFormat accepts an empty file and refuses a tab indent.
func TestCheckYAMLFormat(t *testing.T) {
	if err := checkFormat(FormatYAML, nil); err != nil {
		t.Errorf("an empty file: %v", err)
	}
	if err := checkFormat(FormatYAML, []byte("model:\n\tx: 1\n")); err == nil {
		t.Error("a tab indent was accepted")
	}
}

// FuzzSetYAML checks that an input either is refused with its bytes unchanged,
// or gives a document whose top-level lines are unchanged, and that reads back
// the value.
func FuzzSetYAML(f *testing.F) {
	for _, seed := range []string{
		"",
		"model:\n  default: \"a\"  # x\n",
		"# c\nmodel:\n    provider: x\nterminal:\n  cwd: .\n",
		"model:\r\n  default: a\r\n",
		"---\nmodel: x\n",
		"model:\n  default: 'it''s'",
		"model: {}\n",
	} {
		f.Add(seed, "example-model-7b")
	}
	// A quoted value may hold an ampersand after a space: the reader must
	// accept it, because the editor writes it.
	f.Add("a:\na:\na: ,0", " &0")
	path := []string{"model", "default"}
	f.Fuzz(func(t *testing.T, doc, name string) {
		if !utf8.ValidString(name) || strings.ContainsRune(name, 0x7f) {
			t.Skip()
		}
		value := JSONString(name)
		in := []byte(doc)
		before := append([]byte(nil), in...)
		got, err := setYAML(in, path, value)
		if !bytes.Equal(in, before) {
			t.Fatalf("the input changed: %q", in)
		}
		if err != nil {
			if got != nil {
				t.Fatalf("bytes came back with the error: %q", got)
			}
			return
		}
		if v, ok := getYAML(got, path); !ok || v != name {
			t.Fatalf("getYAML = %q, %t, want %q, in:\n%q\nout:\n%q", v, ok, name, doc, got)
		}
		if a, b := topLevelLines(doc), topLevelLines(string(got)); !strings.HasPrefix(b, a) {
			t.Fatalf("a top-level line changed:\nin:\n%q\nout:\n%q", doc, got)
		}
	})
}

// topLevelLines joins the top-level lines of a document, without line ends,
// so the fuzz target can compare them. Each line keeps its line end out of
// the join, as the editor leaves line ends alone at the top level.
func topLevelLines(doc string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(doc, "\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '\n' || line[0] == '\r' {
			continue
		}
		b.WriteString(strings.TrimRight(line, "\r\n"))
		b.WriteString("\n")
	}
	return b.String()
}
