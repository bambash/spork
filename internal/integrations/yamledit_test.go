package integrations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

const exampleValue = `"example-model-7b"`

// unusualRunes are the characters that the editor refuses in a file and in a
// value: the line ends of other YAML parsers, the C1 controls, DEL, and the
// code points that YAML does not allow.
var unusualRunes = []rune{0x0085, 0x2028, 0x2029, 0x0080, 0x009f, 0x007f, 0xfffe, 0xffff}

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
		{
			name: "a list at column 0 before the block stays",
			path: []string{"model", "default"},
			in:   "toolsets:\n- hermes-cli\n- other\nmodel:\n  provider: x\n",
			want: "toolsets:\n- hermes-cli\n- other\nmodel:\n  provider: x\n  default: \"example-model-7b\"\n",
		},
		{
			name: "a list at column 0 after the block stays",
			path: []string{"model", "default"},
			in:   "model:\n  provider: x\ntoolsets:\n- hermes-cli\n",
			want: "model:\n  provider: x\n  default: \"example-model-7b\"\ntoolsets:\n- hermes-cli\n",
		},
		{
			name: "a list with no block gets the block after it",
			path: []string{"model", "default"},
			in:   "toolsets:\n- hermes-cli\n",
			want: "toolsets:\n- hermes-cli\nmodel:\n  default: \"example-model-7b\"\n",
		},
		{
			name: "a flow item of a list outside the block stays",
			path: []string{"model", "default"},
			in:   "toolsets:\n- [a, b]\n",
			want: "toolsets:\n- [a, b]\nmodel:\n  default: \"example-model-7b\"\n",
		},
		{
			name: "a block scalar outside the block stays when the file ends with a newline",
			path: []string{"model", "default"},
			in:   "notes: |\n  text\n",
			want: "notes: |\n  text\nmodel:\n  default: \"example-model-7b\"\n",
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

// yamlRefusalCases are the forms that the editor refuses. Each is a file, and
// the unit tests and the service tests share the list. The path is the key
// that the unit test sets.
func yamlRefusalCases() []struct {
	name string
	path []string
	in   string
} {
	block := []string{"model", "default"}
	type refusal = struct {
		name string
		path []string
		in   string
	}
	cases := []refusal{
		{"block with a scalar on its line", block, "model: \"example/remote\"\n"},
		{"block in flow style", block, "model: {provider: x}\n"},
		{"block in flow style with a list", block, "model: [x]\n"},
		{"block with an anchor", block, "model: &a\n  provider: x\n"},
		{"alias as a value", block, "model:\n  default: *x\n"},
		{"tab before an alias", block, "model:\n  default:\t*x\n"},
		{"merge key in the block", block, "model:\n  <<: *x\n"},
		{"nested child where a scalar is set", []string{"model", "provider"}, "model:\n  provider:\n    x: 1\n"},
		{"tab indent", block, "model:\n\tprovider: x\n"},
		{"two block keys", block, "model:\n  default: a\nmodel:\n  default: b\n"},
		{"two keys to set", block, "model:\n  default: a\n  default: b\n"},
		{"second document", block, "a: 1\n---\nb: 2\n"},
		{"document end", block, "a: 1\n...\n"},
		{"directive", block, "%YAML 1.2\n---\nmodel: x\n"},
		{"block scalar at the key", block, "model:\n  default: |\n    x\n"},
		{"block scalar in the block", block, "model:\n  provider: |-\n    x\n  default: \"a\"\n"},
		{"block scalar with an indicator in the block", block, "model:\n  provider: >+2\n    x\n  default: \"a\"\n"},
		{"multi-line double-quoted value", block, "model:\n  default: \"a\n    b\"\n"},
		{"multi-line single-quoted value", block, "model:\n  default: 'a\n    b'\n"},
		{"quote that does not close, outside the block", block, "nested:\n    a: \"x\n  default: y\"\nmodel:\n  provider: x\n"},
		{"flow collection that does not close, outside the block", block, "other:\n  k: [a, b\nmodel:\n  provider: x\n"},
		{"key that needs quotes", block, "model:\n  \"default\": x\n"},
		{"indent that does not match", block, "model:\n    provider: x\n  default: y\n"},
		{"scalar that goes on another line", block, "model:\n  default: a\n    b\n"},
		{"empty value at the key", block, "model:\n  default:\n"},
		{"invalid UTF-8", block, "model:\n  default: \xff\n"},
		{"control character", block, "model:\x01\n"},
		{"top-level line that is a list before the block", block, "- x\nmodel:\n"},
		{"list under the block key", block, "model:\n- hermes\n"},
		{"list after the block", block, "model:\n  provider: x\n- y\n"},
		{"list with an anchor", block, "toolsets:\n- &a x\n"},
		{"list item with a quote that does not close", block, "toolsets:\n- \"x\n"},
		{"list line in the block at its indent", block, "model:\n  - x\n  provider: y\n"},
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
		{"append after a block scalar with no final newline", block, "notes: |\n  text"},
		{"single-quoted top-level key", block, "'model':\n  default: a\n"},
		{"escaped top-level key", block, "\"mod\\u0065l\":\n  default: a\n"},
		{"complex key marker at the top level", block, "? model\n:\n  default: a\n"},
		{"tag on a top-level key", block, "!!str model:\n  default: a\n"},
		{"anchor on a top-level key", block, "&a model:\n  default: a\n"},
		{"single-quoted key in the block", block, "model:\n  'default': a\n"},
		{"tag on a key in the block", block, "model:\n  !!str default: a\n"},
		{"anchor on a key in the block", block, "model:\n  &a default: a\n"},
		{"byte-order mark before a quoted key", block, "\xef\xbb\xbf\"model\":\n  default: a\n"},
		{"tag on a value", block, "model:\n  default: !!str a\n"},
	}
	// The same characters in a comment, in a value of another block, in a
	// key, and in the block.
	for _, r := range unusualRunes {
		c := string(r)
		name := fmt.Sprintf("U+%04X", r)
		cases = append(cases,
			refusal{name + " in a comment", block, "model:\n  provider: x\n# note" + c + "model: \"x\"\n"},
			refusal{name + " in a value of another block", block, "other:\n  k: \"a" + c + "b\"\nmodel:\n  provider: x\n"},
			refusal{name + " in a key", block, "oth" + c + "er: 1\nmodel:\n  provider: x\n"},
			refusal{name + " in the block", block, "model:\n  provider: x" + c + "\n"},
		)
	}
	// A byte-order mark is read only at the start of the file.
	cases = append(cases, refusal{"byte-order mark in the middle", block, "model:\n  provider: x\n# \uFEFF\n"})
	return cases
}

// TestSetYAMLRefusesAndChangesNothing checks that each refused form returns
// an error, and that the input stays as it was.
func TestSetYAMLRefusesAndChangesNothing(t *testing.T) {
	for _, tc := range yamlRefusalCases() {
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
			// Two refusals name no line: the bytes are not UTF-8, and the
			// block scalar at the end has no line to name.
			noLine := tc.name == "invalid UTF-8" || tc.name == "append after a block scalar with no final newline"
			if !noLine && !strings.Contains(err.Error(), "line ") {
				t.Errorf("the error does not name a line: %q", err)
			}
		})
	}
}

// TestSetYAMLRefusesUnusualValues checks that a value with an unusual or a
// control character is refused, in its raw form and in the JSON form that
// JSONString gives.
func TestSetYAMLRefusesUnusualValues(t *testing.T) {
	const doc = "model:\n  provider: x\n"
	values := []string{"\x01", "\t", "a\nb", "a\rb"}
	for _, r := range unusualRunes {
		values = append(values, "a"+string(r)+"b")
	}
	values = append(values, "\uFEFF")
	for _, v := range values {
		for _, raw := range []string{v, JSONString(v)} {
			got, err := setYAML([]byte(doc), []string{"model", "default"}, raw)
			if err == nil {
				t.Errorf("value %q was written as %q", raw, got)
			}
		}
	}
	// The escaped form of a line separator is text in the file, but the
	// name it stands for is refused too.
	if _, err := setYAML([]byte(doc), []string{"model", "default"}, `"a\u2028b"`); err == nil {
		t.Error("an escaped line separator was written")
	}
}

// TestAnchorAfterTab checks that a tab counts as a space before an anchor
// or an alias.
func TestAnchorAfterTab(t *testing.T) {
	for _, line := range []string{"a:\t&x", "a:\t*x", "- \t&x", "a: &x"} {
		if !yamlAnchorRe.MatchString(line) {
			t.Errorf("yamlAnchorRe does not match %q", line)
		}
	}
	if yamlAnchorRe.MatchString("a:x&y") {
		t.Error("yamlAnchorRe matches an ampersand inside a word")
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

// TestSetYAMLModelNamesReadBackExactly writes names that YAML could read as
// something else if they were not quoted, and checks that each reads back
// exactly. The empty name is kept: a quoted empty string is a valid value and
// reads back as empty. The launch refuses a model that is not served.
func TestSetYAMLModelNamesReadBackExactly(t *testing.T) {
	names := []string{
		`"`, `\`, `'`, ":", "#", "-x", "*x", "&x", "!x", "%x", "@x", "`x",
		" lead", "trail ", "caf\u00e9", "\u6771\u4eac", "yes", "no", "null", "~", "1e3", "0x10", "1.0",
		"true", "42", "a: b", "a #b", `a "b"`, "", "a b",
	}
	const doc = "# mine\nmodel:\n  provider: \"custom\"  # keep\nterminal:\n  cwd: \".\"\n"
	for _, name := range names {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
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
			if !strings.HasPrefix(string(got), "# mine\nmodel:\n  provider: \"custom\"  # keep\n") ||
				!strings.HasSuffix(string(got), "terminal:\n  cwd: \".\"\n") {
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
// or gives a document that reads back the value, with every line outside the
// block that was set unchanged.
func FuzzSetYAML(f *testing.F) {
	for _, seed := range []string{
		"",
		"model:\n  default: \"a\"  # x\n",
		"# c\nmodel:\n    provider: x\nterminal:\n  cwd: .\n",
		"model:\r\n  default: a\r\n",
		"---\nmodel: x\n",
		"model:\n  default: 'it''s'",
		"model: {}\n",
		"toolsets:\n- hermes-cli\nmodel:\n  provider: x\n",
	} {
		f.Add(seed, "example-model-7b")
	}
	path := []string{"model", "default"}
	f.Fuzz(func(t *testing.T, doc, name string) {
		if !utf8.ValidString(name) {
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
		checkLinesOutsideBlock(t, doc, got, path)
	})
}

// checkLinesOutsideBlock fails when a line before the block, the key line of
// the block, or a line after the block changed. The text of a line is compared,
// not its line end.
func checkLinesOutsideBlock(t *testing.T, in string, out []byte, path []string) {
	t.Helper()
	d, err := parseYAMLDoc([]byte(in))
	if err != nil {
		t.Fatalf("the input does not parse: %v", err)
	}
	f, err := findYAML(d.lines, path)
	if err != nil {
		t.Fatalf("the input does not parse as a block: %v", err)
	}
	o, err := parseYAMLDoc(out)
	if err != nil {
		t.Fatalf("the output does not parse: %v\n%q", err, out)
	}
	texts := func(ls []yamlLine) []string {
		var s []string
		for _, l := range ls {
			s = append(s, l.text)
		}
		return s
	}
	inT, outT := texts(d.lines), texts(o.lines)
	head := len(inT)
	if f.key >= 0 {
		head = f.key + 1
	}
	if len(outT) < head || !sameTexts(inT[:head], outT[:head]) {
		t.Fatalf("a line before the block changed:\nin:\n%q\nout:\n%q", in, out)
	}
	if f.key < 0 {
		return
	}
	tail := inT[f.last+1:]
	if len(outT) < len(tail) || !sameTexts(tail, outT[len(outT)-len(tail):]) {
		t.Fatalf("a line after the block changed:\nin:\n%q\nout:\n%q", in, out)
	}
}

// TestJSONStringOfModelNames keeps the JSON form of the names in step with
// what the editor reads, so a test of a name cannot pass on a different value.
func TestJSONStringOfModelNames(t *testing.T) {
	for _, name := range []string{"a \"b\"", "tab\there"} {
		var back string
		if err := json.Unmarshal([]byte(JSONString(name)), &back); err != nil || back != name {
			t.Errorf("JSONString(%q) does not decode back: %v", name, err)
		}
	}
}

// sameTexts reports whether two lists of line texts are equal.
func sameTexts(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
