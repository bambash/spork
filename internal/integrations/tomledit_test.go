package integrations

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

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

// TestSetTOMLFindsEveryFormOfAKey checks that a key written in another form
// is replaced in place, and never written a second time. Each want is the
// whole expected file.
func TestSetTOMLFindsEveryFormOfAKey(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	tests := []struct {
		name, doc, table, key, value, want string
	}{
		{"single-quoted key", "'model' = \"old\" # mine\n", "", "model", `"new"`, "'model' = \"new\" # mine\n"},
		{"escaped key", "\"mod\\u0065l\" = \"old\"\n", "", "model", `"new"`, "\"mod\\u0065l\" = \"new\"\n"},
		{"byte-order mark before a key", bom + "model = \"old\"\n", "", "model", `"new"`, bom + "model = \"new\"\n"},
		{
			"byte-order mark before a table, name set in it",
			bom + "[model_providers.spork]\nname = \"Spork\"\n",
			"model_providers.spork", "name", `"X"`,
			bom + "[model_providers.spork]\nname = \"X\"\n",
		},
		{
			"byte-order mark before a table, top key written after the mark",
			bom + "[model_providers.spork]\nname = \"Spork\"\n",
			"", "model", `"new"`,
			bom + "model = \"new\"\n[model_providers.spork]\nname = \"Spork\"\n",
		},
		{
			"quoted parts of a table header",
			"[\"model_providers\".\"sp\\u006frk\"]\nname = \"Spork\"\n",
			"model_providers.spork", "name", `"X"`,
			"[\"model_providers\".\"sp\\u006frk\"]\nname = \"X\"\n",
		},
		{
			"a header with one part that has a dot is another table",
			"[\"model_providers.spork\"]\nname = \"Spork\"\n",
			"model_providers.spork", "name", `"X"`,
			"[\"model_providers.spork\"]\nname = \"Spork\"\n\n[model_providers.spork]\nname = \"X\"\n",
		},
		{
			"a quoted table header with a path is read and left alone",
			"model = \"old\"\n[projects.\"/example/a\"]\ntrust = true\n",
			"", "model", `"new"`,
			"model = \"new\"\n[projects.\"/example/a\"]\ntrust = true\n",
		},
		{
			"a quoted table header with a path, and no key yet",
			"[projects.\"/example/a\"]\ntrust = true\n",
			"", "model", `"new"`,
			"model = \"new\"\n[projects.\"/example/a\"]\ntrust = true\n",
		},
		{
			"a bracket at the start of an array line is not a header",
			"x = [\n  [\"a\"]\n]\nmodel = \"old\"\n",
			"", "model", `"new"`,
			"x = [\n  [\"a\"]\n]\nmodel = \"new\"\n",
		},
		{
			"a comment with a bracket inside an array",
			"x = [\n  \"a\", # ]\n]\n",
			"", "model", `"new"`,
			"x = [\n  \"a\", # ]\n]\nmodel = \"new\"\n",
		},
		{
			"triple quotes in a comment",
			"# \"\"\"\nmodel = \"old\"\n",
			"", "model", `"new"`,
			"# \"\"\"\nmodel = \"new\"\n",
		},
		{
			"a value is replaced in a CRLF file, and the line ends stay",
			"model = \"old\"\r\nx = 1\r\n",
			"", "model", `"new"`,
			"model = \"new\"\r\nx = 1\r\n",
		},
		{
			"a key in an array of tables is not the top key",
			"[[other]]\nmodel = \"x\"\n",
			"", "model", `"new"`,
			"model = \"new\"\n[[other]]\nmodel = \"x\"\n",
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
			checkOnceWithValue(t, got, tt.table, tt.key, strings.Trim(tt.value, `"`))
			checkOneSpan(t, []byte(tt.doc), got, tt.value)
		})
	}
}

// checkOnceWithValue checks that the key is in the table once, in the reader's
// view, and that getTOML reads the value.
func checkOnceWithValue(t *testing.T, doc []byte, table, key, value string) {
	t.Helper()
	want := slices.Concat(splitTable(table), []string{key})
	n := 0
	entries, err := readTOML(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.header && slices.Equal(e.full, want) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the key is in the file %d times:\n%s", n, doc)
	}
	if v, ok := getTOML(doc, table, key); !ok || v != value {
		t.Errorf("getTOML = %q, %v; want %q", v, ok, value)
	}
}

// splitTable returns the parts of a table name, or none for the top level.
func splitTable(table string) []string {
	if table == "" {
		return nil
	}
	return strings.Split(table, ".")
}

// TestGetTOMLReadsPastALongString checks that a string over several lines
// elsewhere in the file does not hide the key that spork launch reads.
func TestGetTOMLReadsPastALongString(t *testing.T) {
	doc := []byte("note = \"\"\"\n[model]\n\"\"\"\nmodel = \"x\"\n")
	if v, ok := getTOML(doc, "", "model"); !ok || v != "x" {
		t.Fatalf("getTOML = %q, %v; want x, true", v, ok)
	}
}

// TestSetTOMLRefusalNamesTheLine checks the exact text of each refusal. The
// text names a line, and holds no text of the file: every value, comment and
// key of the documents holds the word canary.
func TestSetTOMLRefusalNamesTheLine(t *testing.T) {
	tests := []struct {
		name, doc, table, key, want string
	}{
		{"key twice", "model = \"canary-1\"\nmodel = \"canary-2\"\n", "", "model", "line 2 sets model a second time"},
		{"dotted key under the key", "model.x = \"canary\"\n", "", "model", "line 1 defines model as a table"},
		{"table with the key's name", "[model]\nx = \"canary\"\n", "", "model", "line 1 defines model as a table"},
		{"array of tables with the key's name", "[[model]]\nx = \"canary\"\n", "", "model", "line 1 defines model as a table"},
		{
			"dotted key in another table",
			"model_providers.spork.base_url = \"canary\"\n",
			"model_providers.spork", "base_url",
			"line 1 defines the table model_providers.spork in a form that Spork does not change",
		},
		{
			"inline table for the parent",
			"model_providers = { spork = { name = \"canary\" } }\n",
			"model_providers.spork", "base_url",
			"line 1 defines the table model_providers.spork in a form that Spork does not change",
		},
		{
			"array of tables for the parent",
			"[[model_providers]]\nname = \"canary\"\n",
			"model_providers.spork", "base_url",
			"line 1 defines the table model_providers.spork in a form that Spork does not change",
		},
		{
			"table twice",
			"[model_providers.spork]\nname = \"canary\"\n\n[model_providers.spork]\nname = \"canary\"\n",
			"model_providers.spork", "base_url",
			"line 4 defines the table model_providers.spork a second time",
		},
		{
			"table with the name of a key",
			"[model_providers.spork.name]\nx = \"canary\"\n",
			"model_providers.spork", "name",
			"line 1 defines name as a table",
		},
		{"triple quotes", "note = \"\"\"\ncanary\n\"\"\"\n", "", "model", "line 1 has a string of more than one line, which Spork does not change"},
		{"a key that cannot be read", "mod\\el = \"canary\"\n", "", "model", "line 1 holds a key that Spork cannot read"},
		{"a string without an end", "model = \"canary\n", "", "model", "line 1 holds a value that Spork cannot read"},
		{"an array without an end", "x = [1, \"canary\"\n", "", "model", "line 1 holds a value that Spork cannot read"},
		{"text after a value", "model = 1 \"canary\"\n", "", "model", "line 1 holds a value that Spork cannot read"},
		{"not UTF-8", "x = 1\ny = \"\xff canary\"\n", "", "model", "line 2 is not valid UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setTOML([]byte(tt.doc), tt.table, tt.key, `"v"`)
			if err == nil {
				t.Fatalf("no error; file:\n%s", got)
			}
			if got != nil {
				t.Fatalf("bytes with an error: %q", got)
			}
			if err.Error() != tt.want {
				t.Fatalf("error = %q\nwant  %q", err.Error(), tt.want)
			}
			if strings.Contains(err.Error(), "canary") {
				t.Fatalf("error holds text of the file: %q", err.Error())
			}
		})
	}
}

// FuzzSetTOML sets the top-level model and the name in the provider table
// of each input. A refused input returns no bytes. An accepted one holds the
// key once with the new value, keeps the other key lines in their order, and
// does not change when it is set again.
func FuzzSetTOML(f *testing.F) {
	seeds := []string{
		"model = \"old\"\n",
		"[model_providers.spork]\nname = \"Spork\"\n",
		"'model' = \"old\" # mine\n",
		"\"mod\\u0065l\" = \"old\"\n",
		"\xef\xbb\xbf[model_providers.spork]\nname = \"Spork\"\n",
		"note = \"\"\"\n[model]\n\"\"\"\nmodel = \"x\"\n",
		"x = [\n  [\"a\"]\n]\nmodel = \"old\"\n",
		"[[model_providers]]\nname = \"x\"\n",
	}
	for _, s := range seeds {
		f.Add(s, "new")
	}
	f.Fuzz(func(t *testing.T, doc, value string) {
		if !utf8.ValidString(value) {
			t.Skip()
		}
		fuzzSetOne(t, []byte(doc), "", "model", value)
		fuzzSetOne(t, []byte(doc), "model_providers.spork", "name", value)
	})
}

// fuzzSetOne runs one set on doc and checks the result.
func fuzzSetOne(t *testing.T, doc []byte, table, key, value string) {
	t.Helper()
	before := bytes.Clone(doc)
	got, err := setTOML(doc, table, key, TOMLString(value))
	if !bytes.Equal(doc, before) {
		t.Fatal("the input changed")
	}
	if err != nil {
		if got != nil {
			t.Fatalf("bytes with an error: %q", got)
		}
		return
	}
	if !utf8.Valid(got) {
		t.Fatalf("the output is not UTF-8: %q", got)
	}
	checkOnceWithValue(t, got, table, key, value)
	checkOneSpan(t, doc, got, TOMLString(value))
	// The key lines that are not the target keep their paths and their order.
	src, err := readTOML(doc)
	if err != nil {
		t.Fatalf("setTOML read a document that readTOML refuses: %v", err)
	}
	target := slices.Concat(splitTable(table), []string{key})
	if !slices.Equal(keyPathsExcept(src, target), keyPathsExcept(mustReadTOML(t, got), target)) {
		t.Fatalf("other keys changed in:\n%q", got)
	}
	again, err := setTOML(got, table, key, TOMLString(value))
	if err != nil || !bytes.Equal(again, got) {
		t.Fatalf("a second set changed the file: %v\n%q\n%q", err, got, again)
	}
}

// keyPathsExcept returns the paths of the key lines, without the target key.
func keyPathsExcept(entries []tomlEntry, target []string) []string {
	var out []string
	for _, e := range entries {
		if !e.header && !slices.Equal(e.full, target) {
			out = append(out, strings.Join(e.full, "."))
		}
	}
	return out
}

// mustReadTOML reads doc, which setTOML has changed, and fails the test when
// the reader refuses it.
func mustReadTOML(t *testing.T, doc []byte) []tomlEntry {
	t.Helper()
	entries, err := readTOML(doc)
	if err != nil {
		t.Fatalf("the output does not read: %v\n%q", err, doc)
	}
	return entries
}

// TestPathLimitRefusesALongPath checks that a header or a key with more parts
// than maxKeyParts is refused with its line and no bytes. A path of exactly
// the limit is read.
func TestPathLimitRefusesALongPath(t *testing.T) {
	path := func(n int) string { return strings.TrimSuffix(strings.Repeat("a.", n), ".") }
	tests := []struct{ name, doc, want string }{
		{"header over the limit", "x = 1\n[" + path(maxKeyParts+1) + "]\nk = 1\n", "line 2 is not a table header that Spork can read"},
		{"key over the limit", path(maxKeyParts+1) + " = 1\n", "line 1 holds a key that Spork cannot read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setTOML([]byte(tt.doc), "", "model", `"v"`)
			if err == nil {
				t.Fatalf("no error; file:\n%s", got)
			}
			if got != nil {
				t.Fatalf("bytes with an error: %q", got)
			}
			if err.Error() != tt.want {
				t.Fatalf("error = %q\nwant  %q", err.Error(), tt.want)
			}
		})
	}
	atLimit := "[" + path(maxKeyParts) + "]\nk = 1\n" + path(maxKeyParts) + " = 2\n"
	if _, err := readTOML([]byte(atLimit)); err != nil {
		t.Fatalf("a path of the limit is refused: %v", err)
	}
}

// TestReadTOMLShapeOfAFileIsCheap checks the shape of a small file that once
// used a great deal of memory: a long header and many key lines under it.
// The bound is generous, so it holds on a loaded machine.
func TestReadTOMLShapeOfAFileIsCheap(t *testing.T) {
	var b strings.Builder
	b.WriteString("[" + strings.TrimSuffix(strings.Repeat("a.", maxKeyParts), ".") + "]\n")
	for range 16384 {
		b.WriteString("a=1\n")
	}
	doc := []byte(b.String())
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	entries, err := readTOML(doc)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 16385 {
		t.Fatalf("entries = %d, want 16385", len(entries))
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64<<20 {
		t.Errorf("reading allocated %d bytes", allocated)
	}
	if elapsed > 10*time.Second {
		t.Errorf("reading took %v", elapsed)
	}
}

// checkOneSpan checks the byte rule of a set: the output is the input with one
// value replaced by value, or with one text inserted. The bytes outside that
// span, such as a comment, a line end or a byte-order mark, are the input's.
func checkOneSpan(t *testing.T, doc, got []byte, value string) {
	t.Helper()
	// One value replaced.
	if src, err := readTOML(doc); err == nil {
		for _, e := range src {
			if !e.header && bytes.Equal(got, splice(doc, e.start, e.end, value)) {
				return
			}
		}
	}
	// One text inserted.
	p := 0
	for p < len(doc) && p < len(got) && doc[p] == got[p] {
		p++
	}
	for n := len(got) - len(doc); n > 0 && p >= 0; p-- {
		if bytes.Equal(got[p+n:], doc[p:]) {
			return
		}
	}
	t.Fatalf("more than one span changed:\n%q\n%q", doc, got)
}
