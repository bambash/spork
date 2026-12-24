package integrations

import (
	"strings"
	"testing"
)

func TestSetJSON(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		path  []string
		value string
		want  string
	}{
		{
			name:  "add a variable to an existing env",
			doc:   "{\n  \"env\": {\n    \"FOO\": \"1\"\n  }\n}\n",
			path:  []string{"env", "BAR"},
			value: `"2"`,
			want:  "{\n  \"env\": {\n    \"FOO\": \"1\",\n    \"BAR\": \"2\"\n  }\n}\n",
		},
		{
			name:  "add a missing env at the end of the top object",
			doc:   "{\n  \"theme\": \"dark\"\n}\n",
			path:  []string{"env", "X"},
			value: `"v"`,
			want:  "{\n  \"theme\": \"dark\",\n  \"env\": {\n    \"X\": \"v\"\n  }\n}\n",
		},
		{
			name:  "replace the value of an existing key",
			doc:   "{\n  \"a\": \"old\",\n  \"b\": 2\n}\n",
			path:  []string{"a"},
			value: `"new"`,
			want:  "{\n  \"a\": \"new\",\n  \"b\": 2\n}\n",
		},
		{
			name:  "blank document",
			doc:   "",
			path:  []string{"env", "BAR"},
			value: `"2"`,
			want:  "{\n  \"env\": {\n    \"BAR\": \"2\"\n  }\n}\n",
		},
		{
			name:  "comments are kept and no second comma is added",
			doc:   "{\n  // my theme\n  \"theme\": \"dark\", /* keep */\n  \"env\": {\n    \"A\": \"1\",\n  },\n}\n",
			path:  []string{"env", "B"},
			value: `"2"`,
			want:  "{\n  // my theme\n  \"theme\": \"dark\", /* keep */\n  \"env\": {\n    \"A\": \"1\",\n    \"B\": \"2\"\n  },\n}\n",
		},
		{
			name:  "one-line object",
			doc:   `{"a":1}`,
			path:  []string{"b"},
			value: "2",
			want:  `{"a":1, "b": 2}`,
		},
		{
			name:  "empty object",
			doc:   "{}",
			path:  []string{"env", "X"},
			value: `"v"`,
			want:  "{\n  \"env\": {\n    \"X\": \"v\"\n  }\n}",
		},
		{
			name:  "tab indents",
			doc:   "{\n\t\"a\": 1\n}\n",
			path:  []string{"env", "X"},
			value: `"v"`,
			want:  "{\n\t\"a\": 1,\n\t\"env\": {\n\t\t\"X\": \"v\"\n\t}\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setJSON([]byte(tt.doc), tt.path, tt.value)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tt.want)
			}
			if _, err := parseJSONDoc(got); err != nil {
				t.Fatalf("the result does not parse: %v", err)
			}
		})
	}
}

func TestSetJSONEscapesHTMLOnce(t *testing.T) {
	key := "a<&\"b"
	got, err := setJSON(nil, []string{"env", key}, JSONString("x<&"))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"env\": {\n    \"a<&\\\"b\": \"x<&\"\n  }\n}\n"
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if v, ok := getJSON(got, []string{"env", key}); !ok || v != "x<&" {
		t.Fatalf("read back %q, %v", v, ok)
	}
}

func TestSetJSONRefuses(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		path []string
	}{
		{"top-level array", `[1]`, []string{"a"}},
		{"env is a string", `{"env": "x"}`, []string{"env", "A"}},
		{"unfinished string", `{"a": "x`, []string{"b"}},
		{"unfinished comment", `{ /* x`, []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := setJSON([]byte(tt.doc), tt.path, "1"); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestGetJSON(t *testing.T) {
	doc := []byte(`{"env":{"X":"v"},"n":2}`)
	if v, ok := getJSON(doc, []string{"env", "X"}); !ok || v != "v" {
		t.Errorf("nested string = %q, %v", v, ok)
	}
	if _, ok := getJSON(doc, []string{"env", "Missing"}); ok {
		t.Error("a missing path was found")
	}
	if _, ok := getJSON(doc, []string{"n"}); ok {
		t.Error("a number was read as a string")
	}
}

// TestSetJSONReplacesEscapedAndDoubleKeys checks that a key with an escape is
// found, and that a key that is there twice gets its last value replaced, as
// the readers of the files do.
func TestSetJSONReplacesEscapedAndDoubleKeys(t *testing.T) {
	tests := []struct {
		name, doc, want string
		path            []string
	}{
		{"escaped key", `{"mod\u0065l": "old", "x": 1}`, `{"mod\u0065l": "new", "x": 1}`, []string{"model"}},
		{"key twice", `{"model":"a","model":"b"}`, `{"model":"a","model":"new"}`, []string{"model"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setJSON([]byte(tt.doc), tt.path, `"new"`)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Fatalf("got %s\nwant %s", got, tt.want)
			}
			if v, ok := rawJSON(got, tt.path); !ok || v != `"new"` {
				t.Fatalf("rawJSON = %q, %v; want the new value", v, ok)
			}
		})
	}
}

// TestSetJSONRefusalNamesTheLine checks the text of each refusal. The text
// names a line, and holds no text of the file.
func TestSetJSONRefusalNamesTheLine(t *testing.T) {
	tests := []struct {
		name, doc, want string
	}{
		{"byte-order mark", "\xef\xbb\xbf{\"a\": 1}", "line 1 starts with a byte-order mark, which JSON does not allow"},
		{"string without an end", "{\n  \"a\": 1,\n  \"b\": \"canary\n}\n", "line 3: a string does not end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setJSON([]byte(tt.doc), []string{"model"}, `"new"`)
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
